package course_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
)

func names(rows []map[string]any) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r["name"].(string))
	}
	return out
}

func unpublished(rows []map[string]any) []string {
	out := []string{}
	for _, r := range rows {
		if r["published"] != float64(1) {
			out = append(out, r["name"].(string))
		}
	}
	return out
}

func (f *fx) allowGuests() {
	require.NoError(f.t, f.env.P.Store.SetValue(f.env.Ctx, f.env.P.Pool, "LMS Settings", "LMS Settings", document.Doc{"allow_guest_access": 1}))
}

func getCourses(t *testing.T, cl *apptest.Client, filters map[string]any) []map[string]any {
	var rows []map[string]any
	cl.Call(t, "lms.lms.utils.get_courses", map[string]any{"filters": filters, "limit_page_length": 120}, &rows)
	return rows
}

// Port of lms/tests/security/test_course_listing_disclosure.py (course half;
// get_batches and get_course_outline belong to the batch and lesson areas).
func TestCourseListingDisclosure(t *testing.T) {
	f := newFx(t)
	f.allowGuests()
	instr := f.user("disc-instr@x.com", "Course Creator")
	mod := f.user("disc-mod@x.com", "Moderator")
	stud := f.user("disc-stud@x.com", "LMS Student")
	draft := f.course("Disclosure Draft", instr, false)
	draftEnrolled := f.course("Disclosure Draft Enrolled", instr, false)
	live := f.course("Disclosure Live", instr, true)
	f.env.Insert(t, document.Doc{"doctype": "LMS Enrollment", "member": stud, "course": draftEnrolled})

	guest, student := f.env.Guest(), f.env.Login(t, stud)
	unentitled := map[string]*apptest.Client{"guest": guest, "student": student}

	t.Run("unentitled callers never get unpublished courses", func(t *testing.T) {
		for label, cl := range unentitled {
			rows := getCourses(t, cl, map[string]any{"published": 0})
			require.Empty(t, unpublished(rows), label)
			require.NotContains(t, names(rows), draft, label)
			var n float64
			cl.Call(t, "lms.lms.utils.get_course_count", map[string]any{"filters": map[string]any{"published": 0}}, &n)
			require.Equal(t, float64(len(rows)), n, label)
			var details map[string]any
			cl.Call(t, "lms.lms.utils.get_course_details", map[string]any{"course": draft}, &details)
			require.Empty(t, details, label)
		}
	})

	t.Run("or filters cannot smuggle a draft back in", func(t *testing.T) {
		rows := getCourses(t, guest, map[string]any{"published": 0, "title": []any{"like", "%Disclosure Draft%"}})
		require.Empty(t, unpublished(rows))
	})

	t.Run("published rows unaffected", func(t *testing.T) {
		for label, cl := range unentitled {
			rows := getCourses(t, cl, map[string]any{"published": 1, "title": []any{"like", "%Disclosure Live%"}})
			require.Contains(t, names(rows), live, label)
		}
	})

	t.Run("author lists own drafts", func(t *testing.T) {
		rows := getCourses(t, f.env.Login(t, instr), map[string]any{"created": 1})
		require.Contains(t, names(rows), draft)
	})

	t.Run("member lists a course unpublished under them", func(t *testing.T) {
		rows := getCourses(t, student, map[string]any{"enrolled": 1})
		require.Contains(t, names(rows), draftEnrolled)
		require.NotNil(t, rows[0]["membership"])
	})

	t.Run("moderator lists every draft", func(t *testing.T) {
		rows := getCourses(t, f.env.Login(t, mod), map[string]any{"published": 0})
		require.Contains(t, names(rows), draft)
	})

	t.Run("guest access disabled hides the catalogue", func(t *testing.T) {
		require.NoError(t, f.env.P.Store.SetValue(f.env.Ctx, f.env.P.Pool, "LMS Settings", "LMS Settings", document.Doc{"allow_guest_access": 0}))
		require.Empty(t, getCourses(t, guest, map[string]any{}))
		f.allowGuests()
	})
}
