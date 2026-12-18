package extapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain/all"
	"lms/internal/extapi"
)

func TestBatchesProgramsAndSelfLearningFilter(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	inst := env.User(t, "inst-bp@x.com", "Course Creator", "Moderator")
	learner := env.User(t, "learner-bp@x.com", "LMS Student")

	_, key := newKey(t, admin, map[string]any{
		"name":   "daksara",
		"scopes": []string{extapi.ScopeCoursesRead, extapi.ScopeParticipantsRead},
	})

	// Standalone course (disable_self_learning = 0)
	standaloneID := env.InsertAs(t, inst, document.Doc{
		"doctype":            "LMS Course",
		"title":              "Go Standalone",
		"short_introduction": "Intro Go",
		"description":        "<p>Go</p>",
		"category":           "Pemrograman",
		"published":          1,
		"instructors":        []any{map[string]any{"instructor": inst}},
	}).Name()

	// Batch-only course (disable_self_learning = 1)
	batchOnlyID := env.InsertAs(t, inst, document.Doc{
		"doctype":               "LMS Course",
		"title":                 "Go Cohort Exclusive",
		"short_introduction":    "Exclusive",
		"description":           "<p>Exclusive</p>",
		"category":              "Pemrograman",
		"published":             1,
		"disable_self_learning": 1,
		"instructors":           []any{map[string]any{"instructor": inst}},
	}).Name()

	// Published Batch bundling both courses
	startDate := time.Now().AddDate(0, 0, 5).Format("2006-01-02")
	endDate := time.Now().AddDate(0, 0, 25).Format("2006-01-02")
	batchID := env.InsertAs(t, inst, document.Doc{
		"doctype":               "LMS Batch",
		"title":                 "Bootcamp Go Batch 1",
		"description":           "Intensif 3 minggu",
		"batch_details":         "<p>Silabus lengkap</p>",
		"category":              "Bootcamp",
		"medium":                "Online",
		"start_date":            startDate,
		"end_date":              endDate,
		"start_time":            "19:00:00",
		"end_time":              "21:00:00",
		"timezone":              "Asia/Jakarta",
		"seat_count":            20,
		"paid_batch":            1,
		"amount":                1500000,
		"currency":              "IDR",
		"certification":         1,
		"published":             1,
		"allow_self_enrollment": 1,
		"instructors":           []any{map[string]any{"instructor": inst}},
		"courses": []any{
			map[string]any{"course": standaloneID},
			map[string]any{"course": batchOnlyID},
		},
	}).Name()

	// Unpublished batch should not appear
	env.InsertAs(t, inst, document.Doc{
		"doctype":       "LMS Batch",
		"title":         "Draft Batch",
		"description":   "Draft",
		"batch_details": "<p>Draft</p>",
		"start_date":    startDate,
		"end_date":      endDate,
		"start_time":    "09:00:00",
		"end_time":      "11:00:00",
		"timezone":      "Asia/Jakarta",
		"published":     0,
		"instructors":   []any{map[string]any{"instructor": inst}},
	})

	// Published Program (Learning Path)
	progID := env.InsertAs(t, inst, document.Doc{
		"doctype":              "LMS Program",
		"title":                "Jalur Backend Go",
		"published":            1,
		"enforce_course_order": 1,
		"program_courses": []any{
			map[string]any{"course": standaloneID},
			map[string]any{"course": batchOnlyID},
		},
	}).Name()

	// 1. self_learning=true filters out disable_self_learning=1
	r := call(t, env, http.MethodGet, "/api/v1/courses?self_learning=true", key, nil)
	require.Equal(t, http.StatusOK, r.Status)
	cList := r.Body["data"].([]any)
	require.Len(t, cList, 1)
	require.Equal(t, standaloneID, cList[0].(map[string]any)["id"])

	// 2. Course detail includes active batches
	r = call(t, env, http.MethodGet, "/api/v1/courses/"+standaloneID, key, nil)
	require.Equal(t, http.StatusOK, r.Status)
	cDetail := r.Body["data"].(map[string]any)
	cBatches := cDetail["batches"].([]any)
	require.Len(t, cBatches, 1)
	require.Equal(t, batchID, cBatches[0].(map[string]any)["id"])

	// 3. Categories include both course & batch categories
	r = call(t, env, http.MethodGet, "/api/v1/categories", key, nil)
	require.Equal(t, http.StatusOK, r.Status)
	cats := r.Body["data"].([]any)
	var catNames []string
	for _, item := range cats {
		catNames = append(catNames, item.(map[string]any)["name"].(string))
	}
	require.Contains(t, catNames, "Pemrograman")
	require.Contains(t, catNames, "Bootcamp")

	// 4. Batches list & detail
	r = call(t, env, http.MethodGet, "/api/v1/batches?status=upcoming", key, nil)
	require.Equal(t, http.StatusOK, r.Status)
	bList := r.Body["data"].([]any)
	require.Len(t, bList, 1)
	b0 := bList[0].(map[string]any)
	require.Equal(t, batchID, b0["id"])
	require.Equal(t, true, b0["paid"])
	require.EqualValues(t, 20, b0["seats_left"])
	require.Equal(t, true, b0["accept_enrollments"])
	require.Len(t, b0["courses"].([]any), 2)

	r = call(t, env, http.MethodGet, "/api/v1/batches/"+batchID, key, nil)
	require.Equal(t, http.StatusOK, r.Status)
	bDetail := r.Body["data"].(map[string]any)
	require.Equal(t, "<p>Silabus lengkap</p>", bDetail["batch_details_html"])

	// 5. Programs list & detail
	r = call(t, env, http.MethodGet, "/api/v1/programs", key, nil)
	require.Equal(t, http.StatusOK, r.Status)
	pList := r.Body["data"].([]any)
	require.Len(t, pList, 1)
	p0 := pList[0].(map[string]any)
	require.Equal(t, progID, p0["id"])
	require.Equal(t, true, p0["enforce_course_order"])
	require.Len(t, p0["courses"].([]any), 2)

	r = call(t, env, http.MethodGet, "/api/v1/programs/"+progID, key, nil)
	require.Equal(t, http.StatusOK, r.Status)

	// 6. Direct enrollment by student in disable_self_learning=1 fails, while batch enrollment (free) auto-enrolls!
	freeBatchID := env.InsertAs(t, inst, document.Doc{
		"doctype":               "LMS Batch",
		"title":                 "Free Cohort",
		"description":           "Free",
		"batch_details":         "<p>Free</p>",
		"category":              "Bootcamp",
		"medium":                "Online",
		"start_date":            startDate,
		"end_date":              endDate,
		"start_time":            "10:00:00",
		"end_time":              "12:00:00",
		"timezone":              "Asia/Jakarta",
		"seat_count":            10,
		"paid_batch":            0,
		"published":             1,
		"allow_self_enrollment": 1,
		"instructors":           []any{map[string]any{"instructor": inst}},
		"courses": []any{
			map[string]any{"course": batchOnlyID},
		},
	}).Name()

	stuClient := env.Login(t, learner)
	stuClient.Fail(t, "frappe.client.insert", map[string]any{
		"doc": map[string]any{"doctype": "LMS Enrollment", "course": batchOnlyID, "member": learner},
	}, "ValidationError")
	stuClient.Call(t, "lms.lms.utils.enroll_in_batch", map[string]any{"batch": freeBatchID}, nil)

	// Verify student is enrolled in both freeBatchID and batchOnlyID
	var enrCount int
	require.NoError(t, env.P.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM lms_enrollment WHERE member = $1 AND course = $2 AND enrollment_from_batch = $3`,
		learner, batchOnlyID, freeBatchID).Scan(&enrCount))
	require.Equal(t, 1, enrCount)

	// Issue a batch certificate and create a pending batch QRIS order to test /trainings
	env.InsertAs(t, inst, document.Doc{
		"doctype":            "LMS Certificate",
		"member":             learner,
		"batch_name":         freeBatchID,
		"batch_title":        "Free Cohort",
		"certificate_number": "CERT-BATCH-001",
		"published":          1,
		"source":             "Uploaded",
		"issue_date":         "2026-12-01",
	})
	_, err := env.P.Pool.Exec(t.Context(), `
		INSERT INTO qris_course_orders (order_id, member, item_type, course, batch, base_amount, unique_code, amount, currency, status, expires_at)
		VALUES ('BATCH-BOOT-999', $1, 'batch', '', $2, 1500000, 123, 1500123, 'IDR', 'pending', now() + interval '1 day')`,
		learner, batchID)
	require.NoError(t, err)

	r = call(t, env, http.MethodGet, "/api/v1/participants/"+learner+"/trainings", key, nil)
	require.Equal(t, http.StatusOK, r.Status)
	tr := r.Body["data"].(map[string]any)
	batches := tr["batches"].([]any)
	require.Len(t, batches, 1)
	require.Equal(t, freeBatchID, batches[0].(map[string]any)["id"])
	certs := tr["certificates"].([]any)
	require.Len(t, certs, 1)
	require.Equal(t, freeBatchID, certs[0].(map[string]any)["batch_id"])
	require.Contains(t, certs[0].(map[string]any)["download_url"], "/lms/batches/")
	pending := tr["pending_orders"].([]any)
	require.Len(t, pending, 1)
	require.Equal(t, "batch", pending[0].(map[string]any)["item_type"])
	require.Equal(t, batchID, pending[0].(map[string]any)["batch_id"])
	require.Contains(t, pending[0].(map[string]any)["pay_url"], "billing%2Fbatch%2F")
}
