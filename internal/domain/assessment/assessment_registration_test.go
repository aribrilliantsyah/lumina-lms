package assessment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/perm"
	"lms/internal/store"
)

// Port of lms/tests/security/test_assessment_registration.py: both halves are
// registered for all three doctypes and agree with each other for every actor.

func TestAssessmentRegistration(t *testing.T) {
	s := newScope(t)
	has, query := s.P.Perm.HookedDoctypes()
	for _, dt := range []string{"LMS Quiz", "LMS Assignment", "LMS Programming Exercise",
		"LMS Quiz Submission", "LMS Assignment Submission", "LMS Programming Exercise Submission"} {
		require.Contains(t, has, dt)
		require.Contains(t, query, dt)
	}
	require.Contains(t, has, "LMS Question")

	assessments := [][2]string{{"LMS Quiz", s.quiz}, {"LMS Assignment", s.assignment}, {"LMS Programming Exercise", s.exercise}}
	stranger := s.user("areg-stranger", "Course Creator")
	actors := []string{s.member, s.outsider, s.instructor, s.author, stranger, s.siteAdmin, "Administrator"}

	// unplaced: owner on both layers, member on neither
	for _, a := range assessments {
		owner := s.value(`SELECT owner FROM `+store.QI(tableOf(a[0]))+` WHERE name = $1`, a[1])
		require.True(t, s.reads(a[0], a[1], owner))
		require.True(t, s.lists(owner, a[0], a[1]))
		require.False(t, s.reads(a[0], a[1], s.member))
		require.False(t, s.lists(s.member, a[0], a[1]))
	}
	for _, a := range assessments {
		s.place(s.course, a[0], a[1], false)
	}
	for _, a := range assessments {
		for _, u := range actors {
			require.Equal(t, s.reads(a[0], a[1], u), s.lists(u, a[0], a[1]), "%s %s", a[0], u)
		}
		require.True(t, s.P.Perm.CanDoctype(actorOf(s.as(s.outsider)), a[0], perm.Read), "the student's DocPerm still grants the doctype")
		require.False(t, s.reads(a[0], a[1], s.outsider))
		require.False(t, s.lists("Guest", a[0], a[1]))
	}

	// the ptype split
	require.True(t, s.may(s.member, "LMS Quiz", s.quiz, perm.Read))
	require.False(t, s.may(s.member, "LMS Quiz", s.quiz, perm.Write))
	require.False(t, s.may(s.member, "LMS Quiz", s.quiz, perm.Delete))
	require.True(t, s.may(s.instructor, "LMS Quiz", s.quiz, perm.Write))
	require.True(t, s.P.Perm.CanDoctype(actorOf(s.as(stranger)), "LMS Quiz", perm.Write))
	require.False(t, s.may(stranger, "LMS Quiz", s.quiz, perm.Write))
	require.False(t, s.lists(stranger, "LMS Quiz", s.quiz))

	// create is the DocPerm's to decide
	out, err := s.P.Model.Insert(s.as(stranger), document.Doc{"doctype": "LMS Quiz", "title": uniq("Created By A Stranger")})
	require.NoError(t, err)
	require.Equal(t, stranger, s.value(`SELECT owner FROM lms_quiz WHERE name = $1`, out.Name()))
}

func TestSequentialLockDivergence(t *testing.T) {
	f := newEnv(t)
	instructor := f.user("alock-instr", "Course Creator")
	member := f.user("alock-member", "LMS Student")
	course := f.course(instructor)
	quiz := f.quiz("Administrator", nil)
	f.enroll(member, course)
	f.exec(`UPDATE lms_course SET enforce_lesson_completion = 1 WHERE name = $1`, course)
	ch := f.chapter(course)
	first := f.lesson(ch, nil)
	f.lesson(ch, document.Doc{"content": blob("LMS Quiz", quiz)})
	require.True(t, f.lists(member, "LMS Quiz", quiz))
	require.False(t, f.may(member, "LMS Quiz", quiz, perm.Read))
	f.Insert(t, document.Doc{"doctype": "LMS Course Progress", "lesson": first, "member": member, "status": "Complete", "course": course, "chapter": ch})
	require.True(t, f.may(member, "LMS Quiz", quiz, perm.Read))
}
