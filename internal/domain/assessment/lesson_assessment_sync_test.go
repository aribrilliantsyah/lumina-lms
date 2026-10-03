package assessment_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

// Port of lms/tests/test_lesson_assessment_sync.py (database half). The sync hook
// itself belongs to the lesson area; these assert the placement rows the
// assessment permission rules read.

func editorjs(blocks ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"blocks": blocks})
	return string(b)
}

func quizBlock(q string) map[string]any {
	return map[string]any{"type": "quiz", "data": map[string]any{"quiz": q}}
}

func TestLessonAssessmentSync(t *testing.T) {
	f := newEnv(t)
	author := f.user("sync-author", "Course Creator")
	course := f.course(author)
	ch := f.chapter(course)
	qa, qb := f.quiz("Administrator", nil), f.quiz("Administrator", nil)
	asg, ex := f.assignment("Administrator", nil), f.exercise("Administrator")
	rows := func(lesson string) [][3]string {
		r, err := f.P.Pool.Query(f.Ctx, `SELECT assessment_type, assessment_name, instructor_only::text FROM lms_lesson_assessment WHERE parent = $1 ORDER BY idx`, lesson)
		require.NoError(t, err)
		defer r.Close()
		out := [][3]string{}
		for r.Next() {
			var x [3]string
			require.NoError(t, r.Scan(&x[0], &x[1], &x[2]))
			out = append(out, x)
		}
		return out
	}
	l := f.lesson(ch, document.Doc{"content": editorjs(quizBlock(qa))})
	require.Equal(t, [][3]string{{"LMS Quiz", qa, "0"}}, rows(l))
	l = f.lesson(ch, document.Doc{"content": editorjs(map[string]any{"type": "upload", "data": map[string]any{"quizzes": []any{map[string]any{"quiz": qa}}}})})
	require.Equal(t, [][3]string{{"LMS Quiz", qa, "0"}}, rows(l))
	l = f.lesson(ch, document.Doc{"content": editorjs(map[string]any{"type": "assignment", "data": map[string]any{"assignment": asg}})})
	require.Equal(t, [][3]string{{"LMS Assignment", asg, "0"}}, rows(l))
	l = f.lesson(ch, document.Doc{"content": editorjs(map[string]any{"type": "program", "data": map[string]any{"exercise": ex}})})
	require.Equal(t, [][3]string{{"LMS Programming Exercise", ex, "0"}}, rows(l))
	l = f.lesson(ch, document.Doc{"instructor_content": editorjs(quizBlock(qa))})
	require.Equal(t, [][3]string{{"LMS Quiz", qa, "1"}}, rows(l))
	l = f.lesson(ch, document.Doc{"content": editorjs(quizBlock(qa)), "instructor_content": editorjs(quizBlock(qa))})
	require.Equal(t, [][3]string{{"LMS Quiz", qa, "0"}}, rows(l))

	// resaving replaces; removing the embed removes the row
	require.NoError(t, f.update("Administrator", "Course Lesson", l, document.Doc{"content": editorjs(quizBlock(qb)), "instructor_content": nil}))
	require.Equal(t, [][3]string{{"LMS Quiz", qb, "0"}}, rows(l))
	require.NoError(t, f.update("Administrator", "Course Lesson", l, document.Doc{"content": editorjs(map[string]any{"type": "markdown", "data": map[string]any{"text": "no quiz"}})}))
	require.Empty(t, rows(l))

	// a dangling reference is dropped; no assessments, no rows
	l = f.lesson(ch, document.Doc{"content": editorjs(map[string]any{"type": "assignment", "data": map[string]any{"assignment": "missing-x"}})})
	require.Empty(t, rows(l))
	require.Empty(t, rows(f.lesson(ch, nil)))

	// legacy body macros
	l = f.lesson(ch, document.Doc{"body": "{{ Quiz('" + qa + "') }} {{ Assignment(\"" + asg + "\") }}"})
	require.Equal(t, [][3]string{{"LMS Quiz", qa, "0"}, {"LMS Assignment", asg, "0"}}, rows(l))
}
