// Package perm evaluates Frappe-style document permissions.
package perm

import (
	"context"
	"sort"
	"sync"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/schema"
)

// PType is a permission type.
type PType string

const (
	Read   PType = "read"
	Write  PType = "write"
	Create PType = "create"
	Delete PType = "delete"
	Share  PType = "share"
	Report PType = "report"
	Export PType = "export"
	Select PType = "select"
	Print  PType = "print"
	Email  PType = "email"
	Submit PType = "submit"
	Cancel PType = "cancel"
	Amend  PType = "amend"
)

// AllPTypes are the types reported by DocPermissions.
var AllPTypes = []PType{Read, Write, Create, Delete, Share, Report, Export, Select, Print, Email, Submit, Cancel, Amend}

// HasPermissionFn is an extra per-document rule.
type HasPermissionFn func(ctx context.Context, a actor.Actor, doc document.Doc, pt PType) bool

// QueryConditionFn returns an extra WHERE predicate for list reads (nil = none).
type QueryConditionFn func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error)

// ShareFn grants pt on doc on top of docperms (Frappe DocShare equivalent).
type ShareFn func(ctx context.Context, a actor.Actor, doc document.Doc, pt PType) bool

// ShareQueryFn returns the predicate of rows shared with a for reading (nil = none).
type ShareQueryFn func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error)

type shareRule struct {
	can   ShareFn
	query ShareQueryFn
}

// Engine evaluates permissions.
type Engine struct {
	Reg   *schema.Registry
	mu    sync.RWMutex
	has   map[string]HasPermissionFn
	query map[string]QueryConditionFn
	share map[string]shareRule
}

// New returns an engine.
func New(r *schema.Registry) *Engine {
	return &Engine{Reg: r, has: map[string]HasPermissionFn{}, query: map[string]QueryConditionFn{}, share: map[string]shareRule{}}
}

// RegisterShare grants access to documents shared with a user (Frappe
// frappe.share.add_docshare): can is OR-ed with docperms in Can, query is OR-ed
// into list reads. Has-permission hooks and query conditions still apply.
func (e *Engine) RegisterShare(doctype string, can ShareFn, query ShareQueryFn) {
	e.mu.Lock()
	e.share[doctype] = shareRule{can: can, query: query}
	e.mu.Unlock()
}

func (e *Engine) shareFor(doctype string, a actor.Actor) (shareRule, bool) {
	if a.IsGuest() {
		return shareRule{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	r, ok := e.share[doctype]
	return r, ok
}

// RegisterHasPermission adds a per-document hook (AND-ed with docperms).
func (e *Engine) RegisterHasPermission(doctype string, fn HasPermissionFn) {
	e.mu.Lock()
	e.has[doctype] = fn
	e.mu.Unlock()
}

// RegisterQueryCondition adds a list-read predicate hook.
func (e *Engine) RegisterQueryCondition(doctype string, fn QueryConditionFn) {
	e.mu.Lock()
	e.query[doctype] = fn
	e.mu.Unlock()
}

// HookedDoctypes lists doctypes with each hook kind.
func (e *Engine) HookedDoctypes() (has, query []string) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for k := range e.has {
		has = append(has, k)
	}
	for k := range e.query {
		query = append(query, k)
	}
	sort.Strings(has)
	sort.Strings(query)
	return
}

func roleSet(a actor.Actor) map[string]bool {
	m := map[string]bool{}
	if a.IsGuest() {
		m["Guest"] = true
		return m
	}
	m["All"] = true
	m["Guest"] = true
	for _, r := range a.Roles {
		m[r] = true
	}
	return m
}

// Grant is the evaluated role permission at one level.
type Grant struct {
	Full    map[PType]bool // granted without if_owner
	IfOwner map[PType]bool // granted only via if_owner
}

// RoleGrant evaluates docperms of dt for a at permlevel.
func (e *Engine) RoleGrant(dt *schema.DocType, a actor.Actor, level int) Grant {
	g := Grant{Full: map[PType]bool{}, IfOwner: map[PType]bool{}}
	roles := roleSet(a)
	for _, p := range dt.Permissions {
		if p.Permlevel != level || !roles[p.Role] {
			continue
		}
		for _, pt := range AllPTypes {
			if p.Has(string(pt)) {
				if p.IfOwner {
					g.IfOwner[pt] = true
				} else {
					g.Full[pt] = true
				}
			}
		}
	}
	// select is implied by read
	if g.Full[Read] {
		g.Full[Select] = true
	}
	return g
}

// parentOf returns the doctype a child doctype belongs to, if known.
func (e *Engine) parentDoctype(child string) string {
	for _, dt := range e.Reg.All() {
		for _, f := range dt.TableFields() {
			if f.Options == child {
				return dt.Name
			}
		}
	}
	return ""
}

// CanDoctype reports doctype-level permission (if_owner grants count).
func (e *Engine) CanDoctype(a actor.Actor, doctype string, pt PType) bool {
	if a.IsAdmin() {
		return true
	}
	dt, ok := e.Reg.Get(doctype)
	if !ok {
		return false
	}
	if dt.IsTable {
		p := e.parentDoctype(doctype)
		if p == "" {
			return false
		}
		if pt == Read || pt == Select {
			return e.CanDoctype(a, p, Read)
		}
		return e.CanDoctype(a, p, Write)
	}
	g := e.RoleGrant(dt, a, 0)
	return g.Full[pt] || g.IfOwner[pt]
}

// Can reports whether a may perform pt on doc (nil doc = doctype level).
func (e *Engine) Can(ctx context.Context, a actor.Actor, doctype string, pt PType, doc document.Doc) bool {
	if a.IsAdmin() {
		return true
	}
	dt, ok := e.Reg.Get(doctype)
	if !ok {
		return false
	}
	if dt.IsTable {
		return e.CanDoctype(a, doctype, pt)
	}
	g := e.RoleGrant(dt, a, 0)
	allowed := g.Full[pt]
	if !allowed && g.IfOwner[pt] {
		allowed = doc == nil || doc.Str("owner") == a.User || (doc.Str("owner") == "" && pt == Create)
	}
	if sr, ok := e.shareFor(doctype, a); !allowed && ok && doc != nil && sr.can != nil {
		allowed = sr.can(ctx, a, doc, pt)
	}
	if !allowed {
		return false
	}
	e.mu.RLock()
	hook := e.has[doctype]
	e.mu.RUnlock()
	if hook != nil && doc != nil {
		return hook(ctx, a, doc, pt)
	}
	return true
}

// Levels returns permlevels where a has pt on dt.
func (e *Engine) Levels(dt *schema.DocType, a actor.Actor, pt PType) map[int]bool {
	out := map[int]bool{}
	if a.IsAdmin() {
		for _, f := range dt.Fields {
			out[f.Permlevel] = true
		}
		out[0] = true
		return out
	}
	roles := roleSet(a)
	for _, p := range dt.Permissions {
		if roles[p.Role] && p.Has(string(pt)) {
			out[p.Permlevel] = true
		}
	}
	// level 0 read implied for child tables via parent
	if dt.IsTable {
		out[0] = true
	}
	return out
}

// FilterFields removes fields the actor cannot read (permlevel>0), recursively for children.
func (e *Engine) FilterFields(dt *schema.DocType, a actor.Actor, doc document.Doc) document.Doc {
	if a.IsAdmin() || doc == nil {
		return doc
	}
	levels := e.Levels(dt, a, Read)
	for _, f := range dt.Fields {
		if f.Permlevel > 0 && !levels[f.Permlevel] {
			delete(doc, f.Fieldname)
			continue
		}
		if schema.IsTableType(f.Fieldtype) {
			if cdt, ok := e.Reg.Get(f.Options); ok {
				for _, kid := range doc.Children(f.Fieldname) {
					e.filterChild(dt, cdt, a, kid)
				}
			}
		}
	}
	return doc
}

func (e *Engine) filterChild(parent, cdt *schema.DocType, a actor.Actor, kid document.Doc) {
	levels := e.Levels(parent, a, Read)
	for _, f := range cdt.Fields {
		if f.Permlevel > 0 && !levels[f.Permlevel] {
			delete(kid, f.Fieldname)
		}
	}
}

// CheckWritableFields refuses values at permlevels the actor cannot write.
func (e *Engine) CheckWritableFields(dt *schema.DocType, a actor.Actor, values document.Doc) error {
	if a.IsAdmin() {
		return nil
	}
	levels := e.Levels(dt, a, Write)
	for k := range values {
		f, ok := dt.Field(k)
		if !ok {
			continue
		}
		if f.Permlevel > 0 && !levels[f.Permlevel] {
			return compat.Permission("Not allowed to set %s", f.Fieldname)
		}
		if schema.IsTableType(f.Fieldtype) {
			if cdt, ok := e.Reg.Get(f.Options); ok {
				for _, kid := range values.Children(k) {
					for kk := range kid {
						cf, ok := cdt.Field(kk)
						if ok && cf.Permlevel > 0 && !levels[cf.Permlevel] {
							return compat.Permission("Not allowed to set %s", cf.Fieldname)
						}
					}
				}
			}
		}
	}
	return nil
}

// ListWhere returns the permission predicate for list reads.
func (e *Engine) ListWhere(ctx context.Context, a actor.Actor, doctype string) (sq.Sqlizer, error) {
	if a.IsAdmin() {
		return nil, nil
	}
	dt, ok := e.Reg.Get(doctype)
	if !ok {
		return nil, compat.NotFound("DocType %s not found", doctype)
	}
	if dt.IsTable {
		if !e.CanDoctype(a, doctype, Read) {
			return nil, compat.Permission("No permission to read %s", doctype)
		}
		return nil, nil
	}
	g := e.RoleGrant(dt, a, 0)
	var conds sq.And
	var shared sq.Sqlizer
	if sr, ok := e.shareFor(doctype, a); ok && sr.query != nil && !(g.Full[Read] || g.Full[Select]) {
		c, err := sr.query(ctx, a)
		if err != nil {
			return nil, err
		}
		shared = c
	}
	switch {
	case g.Full[Read] || g.Full[Select]:
	case g.IfOwner[Read]:
		own := sq.Eq{`"` + dt.Table() + `"."owner"`: a.User}
		if shared != nil {
			conds = append(conds, sq.Or{own, shared})
		} else {
			conds = append(conds, own)
		}
	case shared != nil:
		conds = append(conds, shared)
	default:
		return nil, compat.Permission("No permission to read %s", doctype)
	}
	e.mu.RLock()
	hook := e.query[doctype]
	e.mu.RUnlock()
	if hook != nil {
		c, err := hook(ctx, a)
		if err != nil {
			return nil, err
		}
		if c != nil {
			conds = append(conds, c)
		}
	}
	if len(conds) == 0 {
		return nil, nil
	}
	return conds, nil
}

// DocPermissions returns {"read":1,...} for a document.
func (e *Engine) DocPermissions(ctx context.Context, a actor.Actor, doctype string, doc document.Doc) map[string]int {
	out := map[string]int{}
	for _, pt := range AllPTypes {
		if e.Can(ctx, a, doctype, pt, doc) {
			out[string(pt)] = 1
		} else {
			out[string(pt)] = 0
		}
	}
	return out
}
