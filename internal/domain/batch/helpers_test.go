package batch_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/batch"
	"lms/internal/domain/common"
	"lms/internal/perm"
)

func newEnv(t *testing.T) *apptest.Env {
	t.Helper()
	return apptest.New(t, domain.Area{Name: "batch", Register: batch.Register, Mount: batch.Mount})
}

var seq int

func uniq(prefix string) string {
	seq++
	return fmt.Sprintf("%s %d %d", prefix, time.Now().UnixNano()%1e6, seq)
}

func mkCourse(t *testing.T, env *apptest.Env, instructor string) string {
	t.Helper()
	return env.Insert(t, document.Doc{"doctype": "LMS Course", "title": uniq("Course"), "description": "d",
		"short_introduction": "s", "published": 1, "instructors": []any{map[string]any{"instructor": instructor}}}).Name()
}

func today() string { return time.Now().Format("2006-01-02") }

func mkBatch(t *testing.T, env *apptest.Env, course, instructor, evaluator string, extra document.Doc) string {
	t.Helper()
	d := document.Doc{"doctype": "LMS Batch", "title": uniq("Batch"), "description": "d", "batch_details": "b",
		"start_date": today(), "end_date": time.Now().AddDate(0, 0, 10).Format("2006-01-02"),
		"start_time": "09:00:00", "end_time": "11:00:00", "timezone": "Asia/Kolkata", "published": 1,
		"evaluation_end_date": time.Now().AddDate(0, 0, 120).Format("2006-01-02"),
		"instructors":         []any{map[string]any{"instructor": instructor}},
		"courses":             []any{map[string]any{"course": course, "evaluator": evaluator}}}
	for k, v := range extra {
		d[k] = v
	}
	return env.Insert(t, d).Name()
}

// mkLiveClass inserts a live class row directly (Python: db_insert, no controller).
func mkLiveClass(t *testing.T, env *apptest.Env, batchName string) string {
	t.Helper()
	name := fmt.Sprintf("lc%d", time.Now().UnixNano())
	_, err := env.P.Pool.Exec(context.Background(), `INSERT INTO lms_live_class(name, owner, creation, modified, modified_by, docstatus, idx,
		title, batch_name, date, time, duration, timezone, host, start_url)
		VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, 0, $2, $3, current_date, '10:00:00', 60, 'Asia/Kolkata', 'Administrator', 'https://zoom.example/s/1?zak=CANARY')`,
		name, uniq("Class"), batchName)
	require.NoError(t, err)
	return name
}

func actorOf(env *apptest.Env, user string) actor.Actor {
	if user == "Guest" {
		return actor.Guest
	}
	return actor.Actor{User: user, Roles: append(common.RolesOf(context.Background(), env.P.Pool, user), "All")}
}

func can(t *testing.T, env *apptest.Env, user, doctype, name string, pt perm.PType) bool {
	t.Helper()
	d := env.Get(t, doctype, name)
	d["doctype"] = doctype
	return env.P.Perm.Can(context.Background(), actorOf(env, user), doctype, pt, d)
}

func asUser(env *apptest.Env, user string) context.Context {
	return actor.With(context.Background(), actorOf(env, user))
}
