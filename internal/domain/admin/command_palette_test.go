package admin

// Port of lms/tests/test_command_palette.py.

import (
	"context"
	"testing"

	sq "github.com/Masterminds/squirrel"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/document"
)

func row(doctype, name string, extra map[string]any) map[string]any {
	r := map[string]any{"id": doctype + ":" + name, "doctype": doctype, "name": name}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

var student = actor.Actor{User: "s@x.com", Roles: []string{"LMS Student"}}

func TestSearchCategoryValidation(t *testing.T) {
	groups := map[string]bool{}
	for _, g := range doctypeGroups {
		groups[g.Doctype] = true
	}
	for _, dt := range categoryDoctypes {
		require.True(t, groups[dt], dt)
		_, indexed := indexSources[dt]
		require.True(t, indexed, dt)
	}
	for _, dt := range courseScopedDoctypes {
		require.Contains(t, permissionCheckedDoctypes, dt)
	}
	e := env(t)
	e.User(t, "s@x.com", "LMS Student")
	cl := e.Login(t, "s@x.com")
	cl.Fail(t, "lms.command_palette.search_sqlite", map[string]any{"query": "kubernetes", "category": "doctype = 'User' --"}, "ValidationError")
	cl.Fail(t, "lms.command_palette.search_sqlite", map[string]any{"query": 5}, "ValidationError")
}

func TestResultVisibility(t *testing.T) {
	require.Empty(t, groupedResults([]map[string]any{row("User", "someone@example.com", nil)}, actor.System, nil))
	require.True(t, isVisible(row("LMS Course", "c", map[string]any{"published": 1}), "LMS Course", student, nil))
	require.False(t, isVisible(row("LMS Course", "c", map[string]any{"published": 0}), "LMS Course", student, nil))
	require.True(t, isVisible(row("LMS Batch", "b", map[string]any{"published": 1, "start_date": "2999-01-01"}), "LMS Batch", student, nil))
	require.False(t, isVisible(row("LMS Batch", "b", map[string]any{"published": 1, "start_date": "2000-01-01"}), "LMS Batch", student, nil))
	require.True(t, isVisible(row("Job Opportunity", "J", map[string]any{"status": "Open"}), "Job Opportunity", student, nil))
	require.False(t, isVisible(row("Job Opportunity", "J", map[string]any{"status": "Closed"}), "Job Opportunity", student, nil))
	quiz := row("LMS Quiz", "quiz-1", nil)
	require.False(t, isVisible(quiz, "LMS Quiz", student, map[string]map[string]bool{}))
	require.True(t, isVisible(quiz, "LMS Quiz", student, map[string]map[string]bool{"LMS Quiz": {"quiz-1": true}}))

	e := env(t)
	permitted, err := permittedNames(e.Ctx, e.P, actor.System, []map[string]any{row("LMS Course", "a-course", nil)})
	require.NoError(t, err)
	require.NotContains(t, permitted, "LMS Course")
	for _, dt := range permissionCheckedDoctypes {
		permitted, err := permittedNames(context.Background(), e.P, actor.Guest, []map[string]any{row(dt, "does-not-matter", nil)})
		require.NoError(t, err)
		require.Empty(t, permitted[dt], dt)
		require.NotNil(t, permitted[dt], dt)
	}
}

func TestQuizAndAssignmentScope(t *testing.T) {
	e := env(t)
	e.User(t, "palette-student@example.com", "LMS Student")
	e.User(t, "palette-author@example.com", "Course Creator")
	e.User(t, "palette-evaluator@example.com", "Batch Evaluator")
	quiz := e.Insert(t, document.Doc{"doctype": "LMS Quiz", "title": "Palette Scope Quiz", "passing_percentage": 50}).Name()
	asg := e.Insert(t, document.Doc{"doctype": "LMS Assignment", "title": "Palette Scope Assignment", "type": "Text", "question": "Q?"}).Name()
	st := actor.Actor{User: "palette-student@example.com", Roles: []string{"LMS Student"}}
	for dt, name := range map[string]string{"LMS Quiz": quiz, "LMS Assignment": asg} {
		permitted, err := permittedNames(e.Ctx, e.P, st, []map[string]any{row(dt, name, nil)})
		require.NoError(t, err)
		require.Empty(t, permitted[dt])
	}
	mod := actor.Actor{User: "m@x.com", Roles: []string{"Moderator"}}
	permitted, err := permittedNames(e.Ctx, e.P, mod, []map[string]any{row("LMS Quiz", quiz, nil)})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{quiz: true}, permitted["LMS Quiz"])

	// TestAuthoredScope: owner or instructor of the quiz's course.
	author := actor.Actor{User: "palette-author@example.com", Roles: []string{"Course Creator"}}
	evaluator := actor.Actor{User: "palette-evaluator@example.com", Roles: []string{"Batch Evaluator"}}
	permittedFor := func(a actor.Actor) map[string]bool {
		p, err := permittedNames(e.Ctx, e.P, a, []map[string]any{row("LMS Quiz", quiz, nil)})
		require.NoError(t, err)
		return p["LMS Quiz"]
	}
	setOwner := func(u string) {
		_, err := e.P.Model.DB(e.Ctx).Exec(e.Ctx, "UPDATE lms_quiz SET owner = $1 WHERE name = $2", u, quiz)
		require.NoError(t, err)
	}
	setOwner(author.User)
	require.Equal(t, map[string]bool{quiz: true}, permittedFor(author))
	require.Empty(t, permittedFor(evaluator))
	setOwner(evaluator.User)
	require.Equal(t, map[string]bool{quiz: true}, permittedFor(evaluator))

	course := e.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Scoped", "short_introduction": "x", "description": "x",
		"instructors": []any{map[string]any{"instructor": author.User}}}).Name()
	_, err = e.P.Model.DB(e.Ctx).Exec(e.Ctx, "UPDATE lms_quiz SET course = $1 WHERE name = $2", course, quiz)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{quiz: true}, permittedFor(author))
}

func TestProgramScope(t *testing.T) {
	// LMS Program's query condition is registered by the batch area; the palette
	// relies on it via a permission-checked list, so register an equivalent here.
	e := env(t)
	e.P.Perm.RegisterQueryCondition("LMS Program", func(_ context.Context, a actor.Actor) (sq.Sqlizer, error) {
		if a.HasAnyRole("Moderator", "Course Creator", "Batch Evaluator") {
			return nil, nil
		}
		return sq.Eq{`"lms_program"."published"`: 1}, nil
	})
	e.User(t, "prog-student@example.com", "LMS Student")
	hidden := e.Insert(t, document.Doc{"doctype": "LMS Program", "title": "Palette Unpublished Program", "published": 0}).Name()
	shown := e.Insert(t, document.Doc{"doctype": "LMS Program", "title": "Palette Published Program", "published": 1}).Name()
	st := actor.Actor{User: "prog-student@example.com", Roles: []string{"LMS Student"}}
	permitted, err := permittedNames(context.Background(), e.P, st, []map[string]any{row("LMS Program", hidden, nil), row("LMS Program", shown, nil)})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{shown: true}, permitted["LMS Program"])
}

func TestGroupOrder(t *testing.T) {
	out := prepareSearchResults([]map[string]any{
		row("LMS Batch", "b1", map[string]any{"published": 1, "start_date": "2999-01-01", "modified": 2.0}),
		row("LMS Course", "c1", map[string]any{"published": 1, "modified": 1.0}),
	}, actor.System, nil)
	require.Equal(t, "Courses", out[0]["title"])
	require.Equal(t, "Batches", out[1]["title"])
}

func TestStaleIndexRows(t *testing.T) {
	twin := row("LMS Course", "draft-course", map[string]any{"published": 1, "modified": 1.0})
	twin["id"] = "Course Instructor:5f4dcc3b5a"
	require.Empty(t, groupedResults([]map[string]any{twin}, actor.System, nil))
	g := groupedResults([]map[string]any{row("LMS Course", "draft-course", map[string]any{"published": 1})}, actor.System, nil)
	require.Contains(t, g, "Courses")
	out := prepareSearchResults([]map[string]any{row("LMS Course", "draft-course", map[string]any{"published": 0, "modified": 1.0}), twin}, actor.Guest, nil)
	require.Empty(t, out)
}

func TestResultProjection(t *testing.T) {
	out := prepareSearchResults([]map[string]any{row("LMS Course", "c1", map[string]any{"published": 1, "modified": 1.0,
		"content": "the entire course description", "author": "someone@example.com", "score": 2.5})}, actor.System, nil)
	item := out[0]["items"].([]map[string]any)[0]
	keys := []string{}
	for k := range item {
		keys = append(keys, k)
	}
	require.ElementsMatch(t, resultFields, keys)
	require.NotContains(t, item, "content")
}

func TestSearchEndToEnd(t *testing.T) {
	e := env(t)
	e.User(t, "s@x.com", "LMS Student")
	e.User(t, "i@x.com", "Course Creator")
	e.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Learning Go Fast", "short_introduction": "x", "description": "x", "published": 1})
	e.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Go Drafts", "short_introduction": "x", "description": "x", "published": 0})
	e.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Rust", "short_introduction": "go go", "description": "go", "published": 1})

	var out []map[string]any
	e.Login(t, "s@x.com").Call(t, "lms.command_palette.search_sqlite", map[string]any{"query": "go"}, &out)
	require.Len(t, out, 1)
	items := out[0]["items"].([]any)
	require.Len(t, items, 1)
	item := items[0].(map[string]any)
	require.Equal(t, "Learning Go Fast", item["title"])
	require.Equal(t, "LMS Course", item["doctype"])
	require.IsType(t, float64(0), item["modified"])

	e.Login(t, "i@x.com").Call(t, "lms.command_palette.search_sqlite", map[string]any{"query": "go", "category": "courses"}, &out)
	require.Len(t, out[0]["items"], 2)
	e.Login(t, "i@x.com").Call(t, "lms.command_palette.search_sqlite", map[string]any{"query": "go", "category": "jobs"}, &out)
	require.Empty(t, out)
	e.Login(t, "i@x.com").Call(t, "lms.command_palette.search_sqlite", map[string]any{"query": "%"}, &out)
	require.Empty(t, out)
}
