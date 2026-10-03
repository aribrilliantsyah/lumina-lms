package perm_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"testing"

	sq "github.com/Masterminds/squirrel"
	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/perm"
	"lms/internal/schema"
)

func reg(t *testing.T) *schema.Registry {
	r, err := schema.Load(schema.Embedded)
	require.NoError(t, err)
	return r
}

// Port of lms/tests/test_docperm_snapshot.py.
func TestSnapshotMatchesFrappeDocperms(t *testing.T) {
	r := reg(t)
	b, err := os.ReadFile("testdata/docperms.json")
	require.NoError(t, err)
	var want map[string]map[string][]string
	require.NoError(t, json.Unmarshal(b, &want))
	roles := map[string]bool{"Batch Evaluator": true, "Course Creator": true, "LMS Student": true, "Moderator": true}
	ptypes := []string{"read", "write", "create", "delete", "submit", "cancel", "amend", "share", "report", "export"}
	got := map[string]map[string][]string{}
	for _, dt := range r.All() {
		if dt.Module == "Core" || dt.Module == "Payment Gateways" {
			continue
		}
		for _, p := range dt.Permissions {
			if !roles[p.Role] {
				continue
			}
			key := fmt.Sprintf("%s#%d", p.Role, p.Permlevel)
			if p.IfOwner {
				key += "#if_owner"
			}
			var ps []string
			for _, pt := range ptypes {
				if p.Has(pt) {
					ps = append(ps, pt)
				}
			}
			if len(ps) == 0 {
				continue
			}
			if got[dt.Name] == nil {
				got[dt.Name] = map[string][]string{}
			}
			got[dt.Name][key] = append(got[dt.Name][key], ps...)
		}
	}
	for _, m := range []map[string]map[string][]string{got, want} {
		for _, v := range m {
			for k := range v {
				sort.Strings(v[k])
			}
		}
	}
	require.Equal(t, want, got)
}

func TestIfOwner(t *testing.T) {
	r := reg(t)
	e := perm.New(r)
	st := actor.Actor{User: "s@x.com", Roles: []string{"LMS Student"}}
	ctx := context.Background()
	require.True(t, e.Can(ctx, st, "LMS Enrollment", perm.Read, document.Doc{"owner": "s@x.com"}))
	require.False(t, e.Can(ctx, st, "LMS Enrollment", perm.Read, document.Doc{"owner": "o@x.com"}))
	w, err := e.ListWhere(ctx, st, "LMS Enrollment")
	require.NoError(t, err)
	sql, args, _ := w.ToSql()
	require.Contains(t, sql, `"owner"`)
	require.Equal(t, []any{"s@x.com"}, args)
}

func TestPermlevelFieldStripping(t *testing.T) {
	r := reg(t)
	e := perm.New(r)
	dt := r.MustGet("LMS Question")
	cc := actor.Actor{User: "c@x.com", Roles: []string{"Course Creator"}}
	st := actor.Actor{User: "s@x.com", Roles: []string{"LMS Student"}}
	d := e.FilterFields(dt, cc, document.Doc{"question": "q", "explanation_1": "e"})
	require.Equal(t, "e", d["explanation_1"])
	d = e.FilterFields(dt, st, document.Doc{"question": "q", "explanation_1": "e"})
	_, ok := d["explanation_1"]
	require.False(t, ok)
	require.Error(t, e.CheckWritableFields(dt, st, document.Doc{"explanation_1": "x"}))
}

func TestHookMustAlsoAgree(t *testing.T) {
	r := reg(t)
	e := perm.New(r)
	mod := actor.Actor{User: "m@x.com", Roles: []string{"Moderator"}}
	ctx := context.Background()
	require.True(t, e.Can(ctx, mod, "LMS Category", perm.Read, document.Doc{"name": "x"}))
	e.RegisterHasPermission("LMS Category", func(context.Context, actor.Actor, document.Doc, perm.PType) bool { return false })
	require.False(t, e.Can(ctx, mod, "LMS Category", perm.Read, document.Doc{"name": "x"}))
	require.True(t, e.Can(ctx, actor.System, "LMS Category", perm.Delete, document.Doc{"name": "x"}))
}

func TestGuestHasNoReadOnLMSEnrollment(t *testing.T) {
	e := perm.New(reg(t))
	_, err := e.ListWhere(context.Background(), actor.Guest, "LMS Enrollment")
	require.Error(t, err)
}

func TestShareGrantsBeyondIfOwner(t *testing.T) {
	e := perm.New(reg(t))
	ctx := context.Background()
	st := actor.Actor{User: "s@x.com", Roles: []string{"LMS Student"}}
	doc := document.Doc{"owner": "o@x.com", "user": "s@x.com"}
	require.False(t, e.Can(ctx, st, "LMS Enrollment", perm.Read, doc))
	e.RegisterShare("LMS Enrollment",
		func(_ context.Context, a actor.Actor, d document.Doc, pt perm.PType) bool {
			return pt == perm.Read && d.Str("user") == a.User
		},
		func(_ context.Context, a actor.Actor) (sq.Sqlizer, error) {
			return sq.Eq{`"lms_enrollment"."member"`: a.User}, nil
		})
	require.True(t, e.Can(ctx, st, "LMS Enrollment", perm.Read, doc))
	require.False(t, e.Can(ctx, st, "LMS Enrollment", perm.Write, doc))
	require.False(t, e.Can(ctx, actor.Guest, "LMS Enrollment", perm.Read, doc))
	w, err := e.ListWhere(ctx, st, "LMS Enrollment")
	require.NoError(t, err)
	sql, args, _ := w.ToSql()
	require.Contains(t, sql, " OR ")
	require.Equal(t, []any{"s@x.com", "s@x.com"}, args)
}
