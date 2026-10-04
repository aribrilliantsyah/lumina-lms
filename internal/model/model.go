// Package model is the permission-checked document service used by endpoints.
package model

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/schema"
	"lms/internal/store"
)

// Model wraps store with permissions and lifecycle hooks.
type Model struct {
	Pool  *pgxpool.Pool
	Store *store.Store
	Perm  *perm.Engine
	Hooks *hooks.Bus
	Reg   *schema.Registry
}

// New returns a model.
func New(pool *pgxpool.Pool, st *store.Store, pe *perm.Engine, bus *hooks.Bus, r *schema.Registry) *Model {
	return &Model{Pool: pool, Store: st, Perm: pe, Hooks: bus, Reg: r}
}

type txKey struct{}
type afterKey struct{}

type afterList struct{ fns []func() }

// WithTx attaches an open transaction to ctx.
func WithTx(ctx context.Context, tx pgx.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// TxFrom returns the tx in ctx, if any.
func TxFrom(ctx context.Context) (pgx.Tx, bool) {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	return tx, ok
}

// DB returns the tx in ctx or the pool.
func (m *Model) DB(ctx context.Context) store.DB {
	if tx, ok := TxFrom(ctx); ok {
		return tx
	}
	return m.Pool
}

// AfterCommit schedules fn to run after the outermost transaction commits.
func AfterCommit(ctx context.Context, fn func()) {
	if l, ok := ctx.Value(afterKey{}).(*afterList); ok {
		l.fns = append(l.fns, fn)
		return
	}
	fn()
}

// Tx runs fn in a transaction (joins an existing one).
func (m *Model) Tx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	if tx, ok := TxFrom(ctx); ok {
		return fn(ctx, tx)
	}
	tx, err := m.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	al := &afterList{}
	tctx := context.WithValue(WithTx(ctx, tx), afterKey{}, al)
	if err := fn(tctx, tx); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, f := range al.fns {
		func() {
			defer func() {
				if r := recover(); r != nil {
					slog.ErrorContext(ctx, "after commit panic", "panic", r, "stack", string(debug.Stack()))
				}
			}()
			f()
		}()
	}
	return nil
}

func denied(doctype string) error {
	return compat.Permission("No permission for %s", doctype)
}

type sudoKey struct{}

// Sudo marks ctx so model operations skip permission checks (hooks still run).
func Sudo(ctx context.Context) context.Context { return context.WithValue(ctx, sudoKey{}, true) }

func isSudo(ctx context.Context) bool { v, _ := ctx.Value(sudoKey{}).(bool); return v }

func (m *Model) actor(ctx context.Context) actor.Actor {
	if isSudo(ctx) {
		a := actor.From(ctx)
		return actor.Actor{User: a.User, Roles: a.Roles}
	}
	return actor.From(ctx)
}

func (m *Model) can(ctx context.Context, doctype string, pt perm.PType, doc document.Doc) bool {
	if isSudo(ctx) {
		return true
	}
	return m.Perm.Can(ctx, actor.From(ctx), doctype, pt, doc)
}

// Get loads a document the actor may read.
func (m *Model) Get(ctx context.Context, doctype, name string) (document.Doc, error) {
	dt, err := m.Store.Meta(doctype)
	if err != nil {
		return nil, err
	}
	a := actor.From(ctx)
	if !isSudo(ctx) && !m.Perm.CanDoctype(a, doctype, perm.Read) && !m.Perm.CanDoctype(a, doctype, perm.Select) {
		return nil, denied(doctype)
	}
	d, err := m.Store.Get(ctx, m.DB(ctx), doctype, name)
	if err != nil {
		return nil, err
	}
	if !m.can(ctx, doctype, perm.Read, d) {
		return nil, denied(doctype)
	}
	if isSudo(ctx) {
		return d, nil
	}
	return m.Perm.FilterFields(dt, a, d), nil
}

// List runs a permission-filtered list query.
func (m *Model) List(ctx context.Context, lq store.ListQuery) ([]document.Doc, error) {
	dt, err := m.Store.Meta(lq.Doctype)
	if err != nil {
		return nil, err
	}
	a := actor.From(ctx)
	if !isSudo(ctx) {
		if dt.IsTable && lq.Parent != "" {
			if !m.Perm.CanDoctype(a, lq.Parent, perm.Read) {
				return nil, denied(lq.Parent)
			}
		} else {
			w, err := m.Perm.ListWhere(ctx, a, lq.Doctype)
			if err != nil {
				return nil, err
			}
			if w != nil {
				lq.Where = andWhere(lq.Where, w)
			}
		}
	}
	rows, err := m.Store.List(ctx, m.DB(ctx), lq)
	if err != nil {
		return nil, err
	}
	if !isSudo(ctx) {
		for _, r := range rows {
			m.Perm.FilterFields(dt, a, r)
		}
	}
	return rows, nil
}

// Count counts permitted rows.
func (m *Model) Count(ctx context.Context, lq store.ListQuery) (int64, error) {
	a := actor.From(ctx)
	if !isSudo(ctx) {
		dt, err := m.Store.Meta(lq.Doctype)
		if err != nil {
			return 0, err
		}
		if dt.IsTable && lq.Parent != "" {
			if !m.Perm.CanDoctype(a, lq.Parent, perm.Read) {
				return 0, denied(lq.Parent)
			}
		} else {
			w, err := m.Perm.ListWhere(ctx, a, lq.Doctype)
			if err != nil {
				return 0, err
			}
			if w != nil {
				lq.Where = andWhere(lq.Where, w)
			}
		}
	}
	return m.Store.Count(ctx, m.DB(ctx), lq)
}

// Insert creates a document with hooks inside a transaction.
func (m *Model) Insert(ctx context.Context, d document.Doc) (document.Doc, error) {
	dt, err := m.Store.Meta(d.Doctype())
	if err != nil {
		return nil, err
	}
	a := actor.From(ctx)
	// child row appended to a parent
	if dt.IsTable && d.Str("parent") != "" && d.Str("parenttype") != "" {
		return m.insertChild(ctx, dt, d)
	}
	if !m.can(ctx, dt.Name, perm.Create, document.Doc{"owner": a.User}) {
		return nil, denied(dt.Name)
	}
	if !isSudo(ctx) {
		if err := m.Perm.CheckWritableFields(dt, a, d); err != nil {
			return nil, err
		}
	}
	var out document.Doc
	err = m.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		hc := &hooks.Ctx{Ctx: ctx, Tx: tx, Actor: a, Doc: d.Clone(), IsNew: true}
		for _, ev := range []hooks.Event{hooks.BeforeInsert, hooks.Validate, hooks.BeforeSave} {
			if err := m.Hooks.Fire(ev, dt.Name, hc); err != nil {
				return err
			}
		}
		m.applyFetchFrom(ctx, tx, dt, hc.Doc, nil)
		if err := validateFields(dt, hc.Doc); err != nil {
			return err
		}
		saved, err := m.Store.Insert(ctx, tx, a, hc.Doc)
		if err != nil {
			return err
		}
		hc.Doc = saved
		for _, ev := range []hooks.Event{hooks.AfterInsert, hooks.OnUpdate} {
			if err := m.Hooks.Fire(ev, dt.Name, hc); err != nil {
				return err
			}
		}
		out, err = m.Store.Get(ctx, tx, dt.Name, saved.Name())
		if err != nil {
			return err
		}
		AfterCommit(ctx, func() {
			hc2 := *hc
			hc2.Doc = out
			hc2.Tx = nil
			hc2.Ctx = context.WithoutCancel(ctx)
			if err := m.Hooks.Fire(hooks.AfterCommit, dt.Name, &hc2); err != nil {
				slog.ErrorContext(ctx, "after commit hook", "doctype", dt.Name, "err", err)
			}
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if isSudo(ctx) {
		return out, nil
	}
	return m.Perm.FilterFields(dt, a, out), nil
}

func (m *Model) insertChild(ctx context.Context, cdt *schema.DocType, d document.Doc) (document.Doc, error) {
	parentType, parent, field := d.Str("parenttype"), d.Str("parent"), d.Str("parentfield")
	pdt, err := m.Store.Meta(parentType)
	if err != nil {
		return nil, err
	}
	tf, ok := pdt.Field(field)
	if !ok || tf.Options != cdt.Name {
		return nil, compat.Validation("Invalid parentfield %s", field)
	}
	var newName string
	err = m.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		pd, err := m.Store.Get(ctx, tx, parentType, parent)
		if err != nil {
			return err
		}
		kids := pd.Children(field)
		row := d.Clone()
		for _, k := range []string{"parent", "parenttype", "parentfield", "doctype"} {
			delete(row, k)
		}
		if row.Str("name") == "" {
			row["name"] = store.RandomHash(10)
		}
		newName = row.Str("name")
		kids = append(kids, row)
		_, err = m.Update(ctx, parentType, parent, document.Doc{field: kids})
		return err
	})
	if err != nil {
		return nil, err
	}
	rows, err := m.Store.List(ctx, m.DB(ctx), store.ListQuery{Doctype: cdt.Name, Fields: []string{"*"}, Filters: store.Eq(map[string]any{"name": newName})})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	rows[0]["doctype"] = cdt.Name
	return rows[0], nil
}

// Update applies values to a document with hooks.
func (m *Model) Update(ctx context.Context, doctype, name string, values document.Doc) (document.Doc, error) {
	dt, err := m.Store.Meta(doctype)
	if err != nil {
		return nil, err
	}
	a := actor.From(ctx)
	if dt.IsSingle {
		name = doctype
	}
	if !isSudo(ctx) {
		if err := m.Perm.CheckWritableFields(dt, a, values); err != nil {
			return nil, err
		}
	}
	var out document.Doc
	err = m.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if !dt.IsSingle {
			if _, err := tx.Exec(ctx, "SELECT 1 FROM "+store.QI(dt.Table())+" WHERE name = $1 FOR UPDATE", name); err != nil {
				return err
			}
		}
		old, err := m.Store.Get(ctx, tx, doctype, name)
		if err != nil {
			return err
		}
		if !m.can(ctx, doctype, perm.Write, old) {
			return denied(doctype)
		}
		merged := old.Clone()
		for k, v := range values {
			if store.IgnoredKey(k) {
				continue
			}
			merged[k] = v
		}
		merged["name"] = name
		merged["doctype"] = doctype
		if !bool(dt.IsSingle) && !m.can(ctx, doctype, perm.Write, merged) {
			return denied(doctype)
		}
		hc := &hooks.Ctx{Ctx: ctx, Tx: tx, Actor: a, Doc: merged, Old: old}
		for _, ev := range []hooks.Event{hooks.Validate, hooks.BeforeSave} {
			if err := m.Hooks.Fire(ev, doctype, hc); err != nil {
				return err
			}
		}
		m.applyFetchFrom(ctx, tx, dt, hc.Doc, old)
		if err := validateFields(dt, hc.Doc); err != nil {
			return err
		}
		// persist every key that changed in hc.Doc vs old, plus requested keys
		changes := document.Doc{}
		for k, v := range hc.Doc {
			if store.IgnoredKey(k) || k == "name" || k == "owner" || k == "creation" || k == "modified" || k == "modified_by" {
				continue
			}
			if _, req := values[k]; req {
				changes[k] = v
				continue
			}
			if ov, ok := old[k]; !ok || !sameValue(ov, v) {
				changes[k] = v
			}
		}
		saved, err := m.Store.Update(ctx, tx, a, doctype, name, changes)
		if err != nil {
			return err
		}
		hc.Doc = saved
		if err := m.Hooks.Fire(hooks.OnUpdate, doctype, hc); err != nil {
			return err
		}
		out, err = m.Store.Get(ctx, tx, doctype, name)
		if err != nil {
			return err
		}
		AfterCommit(ctx, func() {
			hc2 := *hc
			hc2.Doc = out
			hc2.Tx = nil
			hc2.Ctx = context.WithoutCancel(ctx)
			if err := m.Hooks.Fire(hooks.AfterCommit, doctype, &hc2); err != nil {
				slog.ErrorContext(ctx, "after commit hook", "doctype", doctype, "err", err)
			}
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if isSudo(ctx) {
		return out, nil
	}
	return m.Perm.FilterFields(dt, a, out), nil
}

func sameValue(a, b any) bool {
	if _, ok := a.([]document.Doc); ok {
		return false
	}
	if _, ok := b.([]document.Doc); ok {
		return false
	}
	if _, ok := b.([]any); ok {
		return false
	}
	return document.ToString(a) == document.ToString(b)
}

// Delete removes a document with hooks.
func (m *Model) Delete(ctx context.Context, doctype, name string) error {
	if _, err := m.Store.Meta(doctype); err != nil {
		return err
	}
	a := actor.From(ctx)
	return m.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		d, err := m.Store.Get(ctx, tx, doctype, name)
		if err != nil {
			return err
		}
		if !m.can(ctx, doctype, perm.Delete, d) {
			return denied(doctype)
		}
		hc := &hooks.Ctx{Ctx: ctx, Tx: tx, Actor: a, Doc: d, Old: d}
		if err := m.Hooks.Fire(hooks.OnTrash, doctype, hc); err != nil {
			return err
		}
		if err := m.Store.Delete(ctx, tx, doctype, name); err != nil {
			return err
		}
		return m.Hooks.Fire(hooks.AfterDelete, doctype, hc)
	})
}

// Rename renames a document after a write check.
func (m *Model) Rename(ctx context.Context, doctype, oldName, newName string) error {
	dt, err := m.Store.Meta(doctype)
	if err != nil {
		return err
	}
	return m.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		d, err := m.Store.Get(ctx, tx, doctype, oldName)
		if err != nil {
			return err
		}
		if !m.can(ctx, doctype, perm.Write, d) {
			return denied(doctype)
		}
		if !bool(dt.AllowRename) && !isSudo(ctx) {
			return compat.Validation("%s cannot be renamed", doctype)
		}
		return m.Store.Rename(ctx, tx, doctype, oldName, newName)
	})
}

// GetValue returns one field (permission-checked through Get).
func (m *Model) GetValue(ctx context.Context, doctype, name, field string) (any, error) {
	d, err := m.Get(ctx, doctype, name)
	if err != nil {
		return nil, err
	}
	return d[field], nil
}

// Exists reports existence without permission checks.
func (m *Model) Exists(ctx context.Context, doctype, name string) bool {
	ok, _ := m.Store.Exists(ctx, m.DB(ctx), doctype, name)
	return ok
}

// IsNotFound reports a DoesNotExistError.
func IsNotFound(err error) bool { return compat.IsExc(err, "DoesNotExistError") }

// IsPermission reports a PermissionError.
func IsPermission(err error) bool { return compat.IsExc(err, "PermissionError") }

var _ = errors.New
