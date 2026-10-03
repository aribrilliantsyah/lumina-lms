package payment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

func TestBillingAccessAndOrderSummary(t *testing.T) {
	env := newEnv(t)
	inst := env.User(t, "inst@x.com", "Course Creator")
	learner := env.User(t, "learner@x.com", "LMS Student")
	course := mkCourse(t, env, "Paid", inst, document.Doc{"paid_course": 1, "course_price": 123456, "currency": "INR"})
	free := mkCourse(t, env, "Free", inst, nil)
	cl := env.Login(t, learner)

	var meta map[string]any
	cl.Call(t, "lms.lms.api.get_payment_field_meta", nil, &meta)
	require.Contains(t, meta, "billing_name")
	require.Contains(t, meta["member"], "reqd")

	var out map[string]any
	cl.Call(t, "lms.lms.api.validate_billing_access", map[string]any{"billing_type": "course", "name": course}, &out)
	require.Equal(t, true, out["access"])
	require.Equal(t, "", out["message"])
	require.Nil(t, out["address"])
	require.Contains(t, out["billing_field_meta"], "address_line1")

	cl.Call(t, "lms.lms.api.validate_billing_access", map[string]any{"billing_type": "nope", "name": course}, &out)
	require.Equal(t, false, out["access"])
	require.Equal(t, "Module is incorrect.", out["message"])

	env.Insert(t, document.Doc{"doctype": "LMS Enrollment", "member": learner, "course": course})
	cl.Call(t, "lms.lms.api.validate_billing_access", map[string]any{"billing_type": "course", "name": course}, &out)
	require.Equal(t, "You are already enrolled for this course.", out["message"])

	var sum map[string]any
	cl.Call(t, "lms.lms.utils.get_order_summary", map[string]any{"doctype": "LMS Course", "docname": course, "country": "Germany"}, &sum)
	require.EqualValues(t, 123456, sum["total_amount"])
	require.Equal(t, "₹ 1,23,456", sum["total_amount_formatted"])
	require.EqualValues(t, 0, sum["gst_applied"])
	cl.Fail(t, "lms.lms.utils.get_order_summary", map[string]any{"doctype": "LMS Course", "docname": free}, "ValidationError")
	cl.Fail(t, "lms.lms.utils.get_order_summary", map[string]any{"doctype": "LMS Course", "docname": course, "coupon": "NOPE", "country": "Germany"}, "ValidationError")
}
