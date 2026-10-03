package assessment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/perm"
	"lms/internal/store"
)

// Ports of lms/tests/security/test_authored_content_scope.py, test_content_authors.py,
// test_blank_author_row.py, test_authored_content_child_rows.py,
// test_authored_content_child_row_moves.py and test_authored_content_parent_save_moves.py.

var authoredDoctypes = []string{"LMS Quiz", "LMS Programming Exercise", "LMS Assignment", "LMS Question"}

var editedField = map[string]string{"LMS Quiz": "title", "LMS Programming Exercise": "title", "LMS Assignment": "title", "LMS Question": "question"}

type authored struct {
	*fx
	author, colleague, evaluator, moderator string
}

func newAuthored(t *testing.T) *authored {
	f := newEnv(t)
	return &authored{fx: f,
		author:    f.user("acs-a", "Course Creator"),
		colleague: f.user("acs-c", "Course Creator"),
		evaluator: f.user("acs-e", "Batch Evaluator"),
		moderator: f.user("acs-m", "Course Creator", "Moderator"),
	}
}

// insert creates authored content as user through the permission-checked model.
func (a *authored) insert(doctype, user string, extra document.Doc) string {
	d := map[string]document.Doc{
		"LMS Quiz":                 {"title": uniq("Quiz"), "passing_percentage": 70},
		"LMS Assignment":           {"title": uniq("Assignment"), "type": "Text", "question": "<p>Explain</p>"},
		"LMS Programming Exercise": {"title": uniq("Exercise"), "language": "Python", "problem_statement": "<p>x</p>", "test_cases": []any{map[string]any{"input": "1 2", "expected_output": "3"}}},
		"LMS Question":             {"question": uniq("Q") + "?", "type": "Choices", "option_1": "A", "is_correct_1": 1, "option_2": "B"},
	}[doctype]
	d["doctype"] = doctype
	for k, v := range extra {
		d[k] = v
	}
	out, err := a.P.Model.Insert(a.as(user), d)
	require.NoError(a.t, err, doctype)
	return out.Name()
}

func (a *authored) authors(doctype, name string) []string {
	rows, err := a.P.Pool.Query(a.as("Administrator"), `SELECT coalesce(author,'') FROM lms_content_author WHERE parent = $1 AND parenttype = $2 ORDER BY idx`, name, doctype)
	require.NoError(a.t, err)
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		require.NoError(a.t, rows.Scan(&s))
		out = append(out, s)
	}
	return out
}

func (a *authored) refused(doctype, name, user string) {
	before := a.value(`SELECT `+editedField[doctype]+` FROM `+store.QI(tableOf(doctype))+` WHERE name = $1`, name)
	err := a.update(user, doctype, name, document.Doc{editedField[doctype]: "Rewritten by a bystander"})
	require.True(a.t, compat.IsExc(err, "PermissionError"), "%s write by %s: %v", doctype, user, err)
	err = a.P.Model.Delete(a.as(user), doctype, name)
	require.True(a.t, compat.IsExc(err, "PermissionError"), "%s delete by %s: %v", doctype, user, err)
	require.Equal(a.t, before, a.value(`SELECT `+editedField[doctype]+` FROM `+store.QI(tableOf(doctype))+` WHERE name = $1`, name))
}

func tableOf(doctype string) string {
	return map[string]string{"LMS Quiz": "lms_quiz", "LMS Assignment": "lms_assignment", "LMS Programming Exercise": "lms_programming_exercise", "LMS Question": "lms_question"}[doctype]
}

func TestAuthoredContentScope(t *testing.T) {
	a := newAuthored(t)
	for _, dt := range authoredDoctypes {
		// author writes and deletes
		name := a.insert(dt, a.author, nil)
		require.Equal(t, []string{a.author}, a.authors(dt, name))
		require.NoError(t, a.update(a.author, dt, name, document.Doc{editedField[dt]: "Edited by its author"}))
		require.NoError(t, a.P.Model.Delete(a.as(a.author), dt, name))

		// another holder of the role is refused
		name = a.insert(dt, a.author, nil)
		a.refused(dt, name, a.colleague)

		// a bystander cannot write themselves into authors
		err := a.update(a.colleague, dt, name, document.Doc{"authors": []any{map[string]any{"author": a.colleague}}})
		require.True(t, compat.IsExc(err, "PermissionError"), "%s: %v", dt, err)
		require.Equal(t, []string{a.author}, a.authors(dt, name))

		// a moderator writes and deletes content they did not author
		require.NoError(t, a.update(a.moderator, dt, name, document.Doc{editedField[dt]: "Edited by a moderator"}))
		require.NoError(t, a.P.Model.Delete(a.as(a.moderator), dt, name))

		// a row from before the field existed answers to its owner
		name = a.insert(dt, a.author, nil)
		a.exec(`DELETE FROM lms_content_author WHERE parent = $1 AND parenttype = $2`, name, dt)
		require.NoError(t, a.update(a.author, dt, name, document.Doc{editedField[dt]: "Edited by its owner"}))
		a.refused(dt, name, a.colleague)
	}
	for _, dt := range []string{"LMS Quiz", "LMS Assignment", "LMS Programming Exercise"} {
		name := a.insert(dt, a.author, nil)
		a.refused(dt, name, a.evaluator)
		// an unplaced assessment is read only by its author
		require.False(t, a.may(a.colleague, dt, name, perm.Read))
		require.False(t, a.lists(a.colleague, dt, name))
		require.False(t, a.may(a.evaluator, dt, name, perm.Read))
		require.True(t, a.may(a.author, dt, name, perm.Read))
	}
	// LMS Question read is wide; a Batch Evaluator holds nothing on it
	q := a.insert("LMS Question", a.author, nil)
	require.True(t, a.may(a.colleague, "LMS Question", q, perm.Read))
	require.True(t, a.lists(a.colleague, "LMS Question", q))
	ev := a.as(a.evaluator)
	for _, pt := range []perm.PType{perm.Read, perm.Write, perm.Create, perm.Delete} {
		require.False(t, a.P.Perm.CanDoctype(actorOf(ev), "LMS Question", pt))
	}
	// an assignment author may delete what they authored
	require.True(t, a.P.Perm.CanDoctype(actorOf(ev), "LMS Assignment", perm.Delete))
	asg := a.insert("LMS Assignment", a.evaluator, nil)
	a.refused("LMS Assignment", asg, a.colleague)
	require.NoError(t, a.P.Model.Delete(ev, "LMS Assignment", asg))
}

func TestContentAuthors(t *testing.T) {
	a := newAuthored(t)
	for _, dt := range authoredDoctypes {
		name := a.insert(dt, a.author, nil)
		require.Equal(t, []string{a.author}, a.authors(dt, name))
		require.Equal(t, a.author, a.value(`SELECT owner FROM `+tableOf(dt)+` WHERE name = $1`, name))

		name = a.insert(dt, a.author, document.Doc{"authors": []any{map[string]any{"author": a.colleague}}})
		require.Equal(t, []string{a.colleague}, a.authors(dt, name))
		require.Equal(t, a.author, a.value(`SELECT owner FROM `+tableOf(dt)+` WHERE name = $1`, name))

		// a second author added afterwards survives the save
		name = a.insert(dt, a.author, nil)
		require.NoError(t, a.update(a.author, dt, name, document.Doc{"authors": []any{map[string]any{"author": a.author}, map[string]any{"author": a.colleague}}}))
		require.Equal(t, []string{a.author, a.colleague}, a.authors(dt, name))

		// a reassignment that drops the inserter is not undone by a later save
		require.NoError(t, a.update(a.author, dt, name, document.Doc{"authors": []any{map[string]any{"author": a.colleague}}}))
		require.NoError(t, a.update(a.colleague, dt, name, document.Doc{editedField[dt]: "Later save"}))
		require.Equal(t, []string{a.colleague}, a.authors(dt, name))
	}
}

func TestBlankAuthorRow(t *testing.T) {
	a := newAuthored(t)
	bystander := a.user("bar-b", "Course Creator")
	// a quiz carrying one stored row that names nobody
	quiz := a.insert("LMS Quiz", a.author, nil)
	a.exec(`UPDATE lms_content_author SET author = NULL WHERE parent = $1`, quiz)
	require.Equal(t, []string{""}, a.authors("LMS Quiz", quiz))
	require.True(t, a.may(a.author, "LMS Quiz", quiz, perm.Write))
	require.True(t, a.may(a.author, "LMS Quiz", quiz, perm.Delete))
	require.True(t, a.may(a.moderator, "LMS Quiz", quiz, perm.Write))
	require.False(t, a.may(bystander, "LMS Quiz", quiz, perm.Write))

	// a blank author row cannot be stored in the first place
	_, err := a.P.Model.Insert(a.as(a.author), document.Doc{"doctype": "LMS Quiz", "title": uniq("Refused quiz"), "authors": []any{map[string]any{}}})
	require.True(t, compat.IsExc(err, "MandatoryError"), "%v", err)

	// the seeded row still saves with the field required
	seeded := a.insert("LMS Quiz", a.author, nil)
	require.Equal(t, []string{a.author}, a.authors("LMS Quiz", seeded))
}

func TestAuthoredContentChildRows(t *testing.T) {
	a := newAuthored(t)
	q := a.insert("LMS Question", a.author, nil)
	cases := []struct {
		parent, field string
		row           document.Doc
	}{
		{"LMS Quiz", "questions", document.Doc{"question": q, "marks": 1}},
		{"LMS Programming Exercise", "test_cases", document.Doc{"input": "5", "expected_output": "6"}},
		{"LMS Quiz", "authors", document.Doc{"author": a.colleague}},
		{"LMS Assignment", "authors", document.Doc{"author": a.colleague}},
		{"LMS Question", "authors", document.Doc{"author": a.colleague}},
	}
	childOf := map[string]string{"questions": "LMS Quiz Question", "test_cases": "LMS Test Case", "authors": "LMS Content Author"}
	for _, c := range cases {
		name := a.insert(c.parent, a.author, nil)
		before := a.count(`SELECT count(*) FROM `+store.QI(tableOfChild(childOf[c.field]))+` WHERE parent = $1`, name)
		row := c.row.Clone()
		row["doctype"], row["parent"], row["parenttype"], row["parentfield"] = childOf[c.field], name, c.parent, c.field
		// the bystander is refused
		_, err := a.P.Model.Insert(a.as(a.colleague), row.Clone())
		require.True(t, compat.IsExc(err, "PermissionError"), "%s.%s: %v", c.parent, c.field, err)
		require.Equal(t, before, a.count(`SELECT count(*) FROM `+store.QI(tableOfChild(childOf[c.field]))+` WHERE parent = $1`, name))
		// the author appends
		if c.field != "authors" {
			_, err = a.P.Model.Insert(a.as(a.author), row.Clone())
			require.NoError(t, err, "%s.%s", c.parent, c.field)
			require.Equal(t, before+1, a.count(`SELECT count(*) FROM `+store.QI(tableOfChild(childOf[c.field]))+` WHERE parent = $1`, name))
		}
	}
	require.False(t, a.may(a.colleague, "LMS Quiz", a.insert("LMS Quiz", a.author, nil), perm.Write))
}

func tableOfChild(dt string) string {
	return map[string]string{"LMS Quiz Question": "lms_quiz_question", "LMS Test Case": "lms_test_case", "LMS Content Author": "lms_content_author"}[dt]
}

// Both move doors: a row saved on its own under a new parent, and a row carried
// along by a save of the bystander's own parent. Unlike Frappe, the generic store
// refuses every cross-parent move, so the author/moderator controls are refused too;
// the gate's own message (naming the source parent) is what the bystander gets.
func TestAuthoredContentChildRowMoves(t *testing.T) {
	a := newAuthored(t)
	bystander := a.colleague
	source := a.insert("LMS Programming Exercise", a.author, nil)
	row := a.value(`SELECT name FROM lms_test_case WHERE parent = $1`, source)
	dest := a.insert("LMS Programming Exercise", bystander, nil)
	require.True(t, a.may(bystander, "LMS Programming Exercise", dest, perm.Write))

	// door 1: saved on its own
	_, err := a.P.Model.Insert(a.as(bystander), document.Doc{"doctype": "LMS Test Case", "name": row, "parent": dest,
		"parenttype": "LMS Programming Exercise", "parentfield": "test_cases", "input": "1 2", "expected_output": "3"})
	require.True(t, compat.IsExc(err, "PermissionError"), "%v", err)
	require.Contains(t, err.Error(), source)
	require.Equal(t, source, a.value(`SELECT parent FROM lms_test_case WHERE name = $1`, row))

	// door 2: carried along by a parent save
	err = a.update(bystander, "LMS Programming Exercise", dest, document.Doc{"test_cases": []any{
		map[string]any{"name": row, "input": "1 2", "expected_output": "3"}}})
	require.True(t, compat.IsExc(err, "PermissionError"), "%v", err)
	require.Contains(t, err.Error(), source)
	require.Equal(t, source, a.value(`SELECT parent FROM lms_test_case WHERE name = $1`, row))

	// the authors row that locks the bystander out cannot be stripped
	quiz := a.insert("LMS Quiz", bystander, document.Doc{"authors": []any{map[string]any{"author": a.author}}})
	authorRow := a.value(`SELECT name FROM lms_content_author WHERE parent = $1`, quiz)
	own := a.insert("LMS Quiz", bystander, nil)
	require.False(t, a.may(bystander, "LMS Quiz", quiz, perm.Write))
	err = a.update(bystander, "LMS Quiz", own, document.Doc{"authors": []any{map[string]any{"name": authorRow, "author": a.author}}})
	require.True(t, compat.IsExc(err, "PermissionError"), "%v", err)
	require.Equal(t, []string{a.author}, a.authors("LMS Quiz", quiz))

	// a row whose stored parent is gone is refused, Administrator included
	orphanSrc := a.insert("LMS Programming Exercise", a.author, nil)
	orphan := a.value(`SELECT name FROM lms_test_case WHERE parent = $1`, orphanSrc)
	a.exec(`DELETE FROM lms_programming_exercise WHERE name = $1`, orphanSrc)
	for _, u := range []string{bystander, "Administrator"} {
		err = a.update(u, "LMS Programming Exercise", dest, document.Doc{"test_cases": []any{map[string]any{"name": orphan, "input": "1", "expected_output": "2"}}})
		require.True(t, compat.IsExc(err, "PermissionError"), "%s: %v", u, err)
		require.Contains(t, err.Error(), orphanSrc)
	}

	// an author still adds, reorders and deletes rows on their own content
	require.NoError(t, a.update(a.author, "LMS Programming Exercise", source, document.Doc{"test_cases": []any{
		map[string]any{"input": "9", "expected_output": "10"}, map[string]any{"name": row, "input": "1 2", "expected_output": "3"}}}))
	require.Equal(t, int64(2), a.count(`SELECT count(*) FROM lms_test_case WHERE parent = $1`, source))
	require.NoError(t, a.update(a.author, "LMS Programming Exercise", source, document.Doc{"test_cases": []any{
		map[string]any{"name": row, "input": "1 2", "expected_output": "3"}}}))
	require.Equal(t, int64(1), a.count(`SELECT count(*) FROM lms_test_case WHERE parent = $1`, source))
}
