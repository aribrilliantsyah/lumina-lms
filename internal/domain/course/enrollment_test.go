package course_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/course"
)

// Port of lms/tests/security/test_enrollment_field_guard.py.
func TestEnrollmentFieldGuard(t *testing.T) {
	f := newFx(t)
	stud := f.user("efstud@x.com", "LMS Student")
	mod := f.user("efmod@x.com", "Moderator")
	c := f.course("Guard Course", mod, true)
	enr := f.enroll(stud, c)
	set := func(user, field string, v any) {
		f.env.Login(t, user).Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Enrollment", "name": enr, "fieldname": field, "value": v}, nil)
	}

	set(stud, "progress", 100)
	require.Equal(t, float64(0), f.value("LMS Enrollment", enr, "progress"))
	set(stud, "purchased_certificate", 1)
	require.Equal(t, int64(0), f.value("LMS Enrollment", enr, "purchased_certificate"))
	set(mod, "progress", 100)
	require.Equal(t, float64(100), f.value("LMS Enrollment", enr, "progress"))
	require.NoError(t, f.env.P.Store.SetValue(context.Background(), f.env.P.Pool, "LMS Enrollment", enr, document.Doc{"progress": 55}))
	require.Equal(t, float64(55), f.value("LMS Enrollment", enr, "progress"))
}

// Port of lms/tests/security/test_enrollment_identity_fields.py (course half;
// the LMS Batch Enrollment cases belong to the batch area).
func TestEnrollmentIdentityFields(t *testing.T) {
	f := newFx(t)
	stud := f.user("eif-stud@x.com", "LMS Student")
	other := f.user("eif-other@x.com", "LMS Student")
	mod := f.user("eif-mod@x.com", "Moderator")
	free := f.course("Free Course", mod, true)
	paid := f.course("Paid Course", mod, true)
	enr := f.enroll(stud, free)

	setFails := func(user, field, value, exc string) *compat.Error {
		r := f.env.Login(t, user).Fail(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Enrollment", "name": enr, "fieldname": field, "value": value}, exc)
		return &compat.Error{ExcType: r.ExcType, Messages: r.Messages}
	}

	t.Run("student cannot repoint to a paid course", func(t *testing.T) {
		e := setFails(stud, "course", paid, "CannotChangeConstantError")
		msg := e.Error()
		require.Contains(t, msg, enr)
		require.Contains(t, msg, free)
		require.Contains(t, msg, paid)
		require.Equal(t, free, f.value("LMS Enrollment", enr, "course"))
	})
	t.Run("student cannot hand enrollment to another member", func(t *testing.T) {
		setFails(stud, "member", other, "CannotChangeConstantError")
		require.Equal(t, stud, f.value("LMS Enrollment", enr, "member"))
	})
	t.Run("student cannot attach enrollment to a batch", func(t *testing.T) {
		setFails(stud, "enrollment_from_batch", "some-batch", "")
		require.Nil(t, f.value("LMS Enrollment", enr, "enrollment_from_batch"))
	})
	t.Run("moderator cannot repoint either", func(t *testing.T) {
		setFails(mod, "course", paid, "CannotChangeConstantError")
		require.Equal(t, free, f.value("LMS Enrollment", enr, "course"))
	})
	t.Run("guest cannot edit", func(t *testing.T) {
		r := f.env.Guest().Post("frappe.client.set_value", map[string]any{"doctype": "LMS Enrollment", "name": enr, "fieldname": "course", "value": paid})
		require.NotEqual(t, 200, r.Status)
		require.Equal(t, free, f.value("LMS Enrollment", enr, "course"))
	})
	t.Run("unchanged resave still works", func(t *testing.T) {
		f.env.Login(t, stud).Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Enrollment", "name": enr, "fieldname": "course", "value": free}, nil)
	})
}

// Port of lms/tests/test_enrollment_races.py (course half).
func TestEnrollmentRaces(t *testing.T) {
	f := newFx(t)
	instr := f.user("race-instr@x.com", "Course Creator", "Moderator")
	member := f.user("race-member@x.com", "LMS Student")
	c := f.course("Race Course", instr, true)

	t.Run("unique index exists and refuses a raw duplicate", func(t *testing.T) {
		var ok bool
		require.NoError(t, f.env.P.Pool.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE tablename = 'lms_enrollment' AND indexname = 'unique_course_member')`).Scan(&ok))
		require.True(t, ok)
		f.enroll(member, c)
		_, err := f.env.P.Pool.Exec(context.Background(), `INSERT INTO lms_enrollment(name, owner, creation, modified, modified_by, docstatus, idx, course, member) VALUES ('dup', 'x', now(), now(), 'x', 0, 0, $1, $2)`, c, member)
		require.Error(t, err)
	})

	t.Run("sequential duplicate gets the friendly error", func(t *testing.T) {
		_, err := f.env.P.Model.Insert(f.env.Ctx, document.Doc{"doctype": "LMS Enrollment", "member": member, "course": c})
		require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)
		require.Contains(t, err.Error(), "already enrolled")
	})

	t.Run("concurrent enrolments: exactly one wins", func(t *testing.T) {
		m2 := f.user("race-member2@x.com", "LMS Student")
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = f.env.P.Model.Insert(f.env.Ctx, document.Doc{"doctype": "LMS Enrollment", "member": m2, "course": c})
			}()
		}
		wg.Wait()
		ok := 0
		for _, e := range errs {
			if e == nil {
				ok++
			}
		}
		require.Equal(t, 1, ok)
		require.Equal(t, int64(1), countRows(f, `SELECT count(*) FROM lms_enrollment WHERE member = $1`, m2))
	})
}

func countRows(f *fx, sql string, args ...any) int64 {
	var n int64
	require.NoError(f.t, f.env.P.Pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

// Port of lms/tests/test_share_enrollment_patch.py: a legacy enrollment created
// by someone else is handed to its member (this port's equivalent of the DocShare).
func TestShareEnrollmentPatch(t *testing.T) {
	f := newFx(t)
	instr := f.user("sep-instr@x.com", "Course Creator", "Moderator")
	c := f.course("Share Enrollment Patch Course", instr, true)
	legacy := func(email string) string {
		f.user(email, "LMS Student")
		e := f.enroll(email, c)
		require.NoError(t, f.env.P.Store.SetValue(context.Background(), f.env.P.Pool, "LMS Enrollment", e, document.Doc{"owner": instr}))
		return e
	}
	byOther := legacy("sep-1@x.com")
	noOwner := legacy("sep-2@x.com")
	_, err := f.env.P.Pool.Exec(context.Background(), `UPDATE lms_enrollment SET owner = NULL WHERE name = $1`, noOwner)
	require.NoError(t, err)
	missing := legacy("sep-3@x.com")
	_, err = f.env.P.Pool.Exec(context.Background(), `UPDATE lms_enrollment SET member = 'missing-user@x.com' WHERE name = $1`, missing)
	require.NoError(t, err)

	n, err := course.ShareMissingEnrollments(context.Background(), f.env.P)
	require.NoError(t, err)
	require.Equal(t, int64(2), n)
	require.Equal(t, "sep-1@x.com", f.value("LMS Enrollment", byOther, "owner"))
	require.Equal(t, "sep-2@x.com", f.value("LMS Enrollment", noOwner, "owner"))
	require.Equal(t, instr, f.value("LMS Enrollment", missing, "owner"))

	// idempotent
	n, err = course.ShareMissingEnrollments(context.Background(), f.env.P)
	require.NoError(t, err)
	require.Zero(t, n)

	// the member now reaches their own row through the if_owner grant
	var got map[string]any
	f.env.Login(t, "sep-1@x.com").Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Enrollment", "name": byOther}, &got)
	require.Equal(t, byOther, got["name"])
}
