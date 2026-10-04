package testutil

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"io/fs"
	"os"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lms/internal/db"
	"lms/internal/schema"
	"lms/migrations"
)

func schemaHash() string {
	h := sha1.New()
	var paths []string
	_ = fs.WalkDir(schema.Embedded, "doctypes", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, p)
		}
		return nil
	})
	sort.Strings(paths)
	for _, p := range paths {
		b, _ := fs.ReadFile(schema.Embedded, p)
		h.Write([]byte(p))
		h.Write(b)
	}
	if extra := os.Getenv("LMS_TEST_SCHEMA_SALT"); extra != "" {
		h.Write([]byte(extra))
	}
	h.Write([]byte(migrationsSalt))
	// Migrations are part of the template too: a new or edited one rebuilds it.
	ents, _ := fs.ReadDir(migrations.FS, ".")
	for _, e := range ents {
		b, _ := fs.ReadFile(migrations.FS, e.Name())
		h.Write([]byte(e.Name()))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// bump when system migrations change
const migrationsSalt = "m3"

// NewSyncedDB returns a fresh database with migrations applied and every
// doctype table synced. It clones a cached template database, so it is fast.
func NewSyncedDB(t *testing.T) (*pgxpool.Pool, *schema.Registry) {
	t.Helper()
	admin := os.Getenv("LMS_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("LMS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	reg, err := schema.Load(schema.Embedded)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := "lms_tmpl_" + schemaHash()

	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(424242)"); err != nil {
		t.Fatal(err)
	}
	var exists bool
	_ = conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname=$1)", tmpl).Scan(&exists)
	if !exists {
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+tmpl); err != nil {
			_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock(424242)")
			t.Fatalf("create template: %v", err)
		}
		p, err := db.Open(ctx, DSNFor(t, tmpl))
		if err == nil {
			err = db.Migrate(ctx, p)
		}
		if err == nil {
			err = schema.Sync(ctx, p, reg)
		}
		if p != nil {
			p.Close()
		}
		if err != nil {
			_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+tmpl+" WITH (FORCE)")
			_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock(424242)")
			t.Fatalf("build template: %v", err)
		}
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	name := "lms_test_" + hex.EncodeToString(b)
	_, err = conn.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+tmpl)
	_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock(424242)")
	if err != nil {
		t.Fatalf("clone template: %v", err)
	}
	pool, err := db.Open(ctx, DSNFor(t, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		c, err := pgx.Connect(context.Background(), admin)
		if err == nil {
			_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
			_ = c.Close(context.Background())
		}
	})
	return pool, reg
}
