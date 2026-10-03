package schema

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func q(id string) string { return pgx.Identifier{id}.Sanitize() }

// Sync creates or extends tables for every doctype. It never drops.
func Sync(ctx context.Context, pool *pgxpool.Pool, r *Registry) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS singles (doctype text NOT NULL, field text NOT NULL, value text, PRIMARY KEY (doctype, field))`,
		`CREATE TABLE IF NOT EXISTS series (name text PRIMARY KEY, current bigint NOT NULL DEFAULT 0)`,
	}
	for _, s := range stmts {
		if _, err := pool.Exec(ctx, s); err != nil {
			return err
		}
	}
	for _, dt := range r.All() {
		if dt.IsSingle {
			continue
		}
		if err := syncTable(ctx, pool, dt); err != nil {
			return fmt.Errorf("sync %s: %w", dt.Name, err)
		}
	}
	return nil
}

func columnDef(f Field) string {
	pg, _ := ColumnType(f.Fieldtype)
	def := q(f.Fieldname) + " " + pg
	if f.Fieldtype == "Check" {
		d := f.DefaultString()
		if d != "1" {
			d = "0"
		}
		def += " NOT NULL DEFAULT " + d
	}
	return def
}

func syncTable(ctx context.Context, pool *pgxpool.Pool, dt *DocType) error {
	table := dt.Table()
	cols := []string{
		"name text PRIMARY KEY",
		"owner text",
		"creation timestamp(6)",
		"modified timestamp(6)",
		"modified_by text",
		"docstatus smallint NOT NULL DEFAULT 0",
		"idx bigint NOT NULL DEFAULT 0",
	}
	if dt.IsTable {
		cols = append(cols, "parent text", "parenttype text", "parentfield text")
	}
	seen := map[string]bool{}
	for _, c := range append(append([]string{}, StandardFieldNames...), ChildFieldNames...) {
		seen[c] = true
	}
	var data []Field
	for _, f := range dt.DataFields() {
		if seen[f.Fieldname] {
			continue
		}
		seen[f.Fieldname] = true
		data = append(data, f)
		cols = append(cols, columnDef(f))
	}
	create := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (%s)", q(table), strings.Join(cols, ", "))
	if _, err := pool.Exec(ctx, create); err != nil {
		return err
	}
	// add missing columns
	for _, f := range data {
		if _, err := pool.Exec(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN IF NOT EXISTS %s", q(table), columnDef(f))); err != nil {
			return err
		}
	}
	if dt.IsTable {
		for _, c := range []string{"parent", "parenttype", "parentfield"} {
			if _, err := pool.Exec(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN IF NOT EXISTS %s text", q(table), c)); err != nil {
				return err
			}
		}
	}
	idx := []string{
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s (modified)", q(table+"_modified"), q(table)),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s (creation)", q(table+"_creation"), q(table)),
	}
	if dt.IsTable {
		idx = append(idx, fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s (parent)", q(table+"_parent"), q(table)))
	}
	for _, f := range data {
		switch {
		case bool(f.Unique):
			idx = append(idx, fmt.Sprintf("CREATE UNIQUE INDEX IF NOT EXISTS %s ON %s (%s)",
				q(trimIdent(table+"_"+f.Fieldname+"_uniq")), q(table), q(f.Fieldname)))
		case f.Fieldtype == "Link" || bool(f.SearchIndex):
			idx = append(idx, fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s (%s)",
				q(trimIdent(table+"_"+f.Fieldname+"_idx")), q(table), q(f.Fieldname)))
		}
	}
	if dt.Autoname == "autoincrement" {
		idx = append(idx, fmt.Sprintf("CREATE SEQUENCE IF NOT EXISTS %s", q(table+"_name_seq")))
	}
	for _, s := range idx {
		if _, err := pool.Exec(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}

func trimIdent(s string) string {
	if len(s) > 63 {
		return s[:63]
	}
	return s
}
