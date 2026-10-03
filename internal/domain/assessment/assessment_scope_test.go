package assessment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/perm"
)

// Port of lms/tests/security/test_assessment_scope.py. can_access_assessment is
// measured through has_permission(read) and can_administer_assessment through
// has_permission(write); list reads go through the registered query condition.

type scope struct {
	*fx
	instructor, author, member, outsider, siteAdmin string
	course, quiz, assignment, exercise              string
}

func newScope(t *testing.T) *scope {
	f := newEnv(t)
	s := &scope{fx: f}
	s.instructor = f.user("aps-instr", "Course Creator")
	s.author = f.user("aps-author", "Course Creator")
	s.member = f.user("aps-member", "LMS Student")
	s.outsider = f.user("aps-outsider", "LMS Student")
	s.siteAdmin = f.user("aps-sysman", "System Manager")
	s.course = f.course(s.instructor)
	s.quiz = f.quiz(s.author, nil)
	s.assignment = f.assignment("Administrator", nil)
	s.exercise = f.exercise("Administrator")
	f.enroll(s.member, s.course)
	return s
}

func (s *scope) reads(dt, name, user string) bool { return s.may(user, dt, name, perm.Read) }

func TestAssessmentScope_Placement(t *testing.T) {
	s := newScope(t)
	const Q = "LMS Quiz"

	// unplaced: only the author (and admins)
	require.True(t, s.reads(Q, s.quiz, s.author))
	require.True(t, s.reads(Q, s.quiz, "Administrator"))
	require.True(t, s.reads(Q, s.quiz, s.siteAdmin))
	require.False(t, s.reads(Q, s.quiz, s.member))
	require.False(t, s.reads(Q, s.quiz, s.instructor))
	require.True(t, s.lists(s.author, Q, s.quiz))
	require.False(t, s.lists(s.member, Q, s.quiz))

	// a saved lesson places the quiz for its course
	s.place(s.course, Q, s.quiz, false)
	require.True(t, s.reads(Q, s.quiz, s.instructor))
	require.True(t, s.reads(Q, s.quiz, s.member))
	require.False(t, s.reads(Q, s.quiz, s.outsider))
	require.True(t, s.lists(s.member, Q, s.quiz))
	require.True(t, s.lists(s.instructor, Q, s.quiz))
	require.False(t, s.lists(s.outsider, Q, s.quiz))

	// an enrolled member may access but not administer
	require.False(t, s.may(s.member, Q, s.quiz, perm.Write))
	require.True(t, s.may(s.instructor, Q, s.quiz, perm.Write))
}

func TestAssessmentScope_Handover(t *testing.T) {
	s := newScope(t)
	successor := s.user("aps-successor", "Course Creator")
	co := s.user("aps-co", "Course Creator")
	s.setAuthors("LMS Quiz", s.quiz, successor)
	require.Equal(t, s.author, s.value(`SELECT owner FROM lms_quiz WHERE name = $1`, s.quiz))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.author))
	require.True(t, s.reads("LMS Quiz", s.quiz, successor))
	s.setAuthors("LMS Quiz", s.quiz, s.author, co)
	require.True(t, s.reads("LMS Quiz", s.quiz, co))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.outsider))
}

func TestAssessmentScope_InstructorOnly(t *testing.T) {
	s := newScope(t)
	lesson := s.place(s.course, "LMS Quiz", s.quiz, true)
	require.Equal(t, "1", s.value(`SELECT instructor_only::text FROM lms_lesson_assessment WHERE parent = $1 AND assessment_name = $2`, lesson, s.quiz))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.member))
	require.False(t, s.lists(s.member, "LMS Quiz", s.quiz))
	require.True(t, s.reads("LMS Quiz", s.quiz, s.instructor))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.outsider))

	// follows the chapter, not the Course Lesson.course mirror
	arrived := s.user("aps-arrived", "Course Creator")
	arrivedCourse := s.fx.course(arrived)
	s.exec(`UPDATE course_chapter SET course = $1 WHERE name = (SELECT chapter FROM course_lesson WHERE name = $2)`, arrivedCourse, lesson)
	s.exec(`UPDATE lms_quiz SET course = NULL, lesson = NULL WHERE name = $1`, s.quiz)
	require.True(t, s.reads("LMS Quiz", s.quiz, arrived))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.instructor))
	require.True(t, s.lists(arrived, "LMS Quiz", s.quiz))
	require.False(t, s.lists(s.instructor, "LMS Quiz", s.quiz))
}

func TestAssessmentScope_OtherDoctypes(t *testing.T) {
	s := newScope(t)
	s.place(s.course, "LMS Assignment", s.assignment, false)
	require.True(t, s.reads("LMS Assignment", s.assignment, s.member))
	require.False(t, s.reads("LMS Assignment", s.assignment, s.outsider))
	require.True(t, s.lists(s.member, "LMS Assignment", s.assignment))

	s.place(s.course, "LMS Programming Exercise", s.exercise, false)
	require.True(t, s.reads("LMS Programming Exercise", s.exercise, s.member))
	require.False(t, s.reads("LMS Programming Exercise", s.exercise, s.outsider))
	require.True(t, s.lists(s.member, "LMS Programming Exercise", s.exercise))

	// in-video quiz
	s.lesson(s.chapter(s.course), document.Doc{"content": `{"blocks":[{"type":"upload","data":{"quizzes":[{"quiz":"` + s.quiz + `"}]}}]}`})
	require.True(t, s.reads("LMS Quiz", s.quiz, s.member))
}

func TestAssessmentScope_LegacyStamp(t *testing.T) {
	s := newScope(t)
	s.exec(`UPDATE lms_quiz SET course = $1 WHERE name = $2`, s.course, s.quiz)
	require.True(t, s.reads("LMS Quiz", s.quiz, s.instructor))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.member))
	require.True(t, s.lists(s.instructor, "LMS Quiz", s.quiz))
	require.False(t, s.lists(s.member, "LMS Quiz", s.quiz))

	// the stamp's own lesson wins over the stamped course
	other := s.user("aps-other", "Course Creator")
	otherCourse := s.fx.course(other)
	lesson := s.lesson(s.chapter(otherCourse), nil)
	s.exec(`UPDATE lms_quiz SET lesson = $1 WHERE name = $2`, lesson, s.quiz)
	require.True(t, s.reads("LMS Quiz", s.quiz, other))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.instructor))
	require.True(t, s.lists(other, "LMS Quiz", s.quiz))
	require.False(t, s.lists(s.instructor, "LMS Quiz", s.quiz))

	s.exec(`UPDATE lms_assignment SET course = $1 WHERE name = $2`, s.course, s.assignment)
	require.True(t, s.reads("LMS Assignment", s.assignment, s.instructor))
	require.False(t, s.reads("LMS Assignment", s.assignment, s.member))
	require.True(t, s.lists(s.instructor, "LMS Assignment", s.assignment))
	require.False(t, s.lists(s.member, "LMS Assignment", s.assignment))
}

func TestAssessmentScope_QuizID(t *testing.T) {
	s := newScope(t)
	lesson := s.lesson(s.chapter(s.course), nil)
	s.exec(`UPDATE course_lesson SET quiz_id = $1 WHERE name = $2`, s.quiz, lesson)
	require.True(t, s.reads("LMS Quiz", s.quiz, s.member))
	require.True(t, s.lists(s.member, "LMS Quiz", s.quiz))
	require.False(t, s.lists(s.outsider, "LMS Quiz", s.quiz))
}

func TestAssessmentScope_Batch(t *testing.T) {
	f := newEnv(t)
	instructor := f.user("abs-instr", "Course Creator", "Batch Evaluator")
	evaluator := f.user("abs-eval", "Batch Evaluator")
	otherEval := f.user("abs-other", "Batch Evaluator")
	student := f.user("abs-student", "LMS Student")
	quiz := f.quiz("Administrator", nil)
	ex := f.exercise("Administrator")
	batch := f.batch(instructor, evaluator, [2]string{"LMS Quiz", quiz}, [2]string{"LMS Programming Exercise", ex})
	f.batch(instructor, otherEval)
	f.batchEnroll(student, batch)

	for _, dt := range [][2]string{{"LMS Quiz", quiz}, {"LMS Programming Exercise", ex}} {
		require.True(t, f.may(evaluator, dt[0], dt[1], perm.Read))
		require.True(t, f.lists(evaluator, dt[0], dt[1]))
		require.False(t, f.may(otherEval, dt[0], dt[1], perm.Read))
		require.False(t, f.lists(otherEval, dt[0], dt[1]))
	}
	require.True(t, f.lists(instructor, "LMS Quiz", quiz))
	require.True(t, f.lists(student, "LMS Quiz", quiz))
	require.True(t, f.may(student, "LMS Quiz", quiz, perm.Read))
	// a batch member accesses but does not administer
	require.False(t, f.may(student, "LMS Quiz", quiz, perm.Write))
	require.True(t, f.may(evaluator, "LMS Quiz", quiz, perm.Write))
	require.True(t, f.may(instructor, "LMS Quiz", quiz, perm.Write))
}

func TestAssessmentScope_SequentialLock(t *testing.T) {
	s := newScope(t)
	s.exec(`UPDATE lms_course SET enforce_lesson_completion = 1 WHERE name = $1`, s.course)
	ch := s.chapter(s.course)
	s.lesson(ch, nil)
	s.lesson(ch, document.Doc{"content": blob("LMS Quiz", s.quiz)})
	// listed (the list layer cannot express the lock) but refused when opened
	require.True(t, s.lists(s.member, "LMS Quiz", s.quiz))
	require.False(t, s.reads("LMS Quiz", s.quiz, s.member))
}

func TestAssessmentScope_Unrestricted(t *testing.T) {
	s := newScope(t)
	mod := s.user("aps-mod", "Moderator")
	require.True(t, s.lists(mod, "LMS Quiz", s.quiz))
	require.True(t, s.lists("Administrator", "LMS Quiz", s.quiz))
	require.True(t, s.lists(s.siteAdmin, "LMS Quiz", s.quiz))
	require.False(t, s.lists("Guest", "LMS Quiz", s.quiz))
}
