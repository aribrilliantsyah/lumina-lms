package payment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/domain/payment"
)

func TestQRISCheckoutProofAndVerify(t *testing.T) {
	env := newEnv(t)
	admin := env.Login(t, "Administrator")
	inst := env.User(t, "inst@x.com", "Course Creator")
	learner := env.User(t, "learner@x.com", "LMS Student")
	course := mkCourse(t, env, "Go QRIS Course", inst, document.Doc{"paid_course": 1, "course_price": 150000, "currency": "IDR"})
	cl := env.Login(t, learner)

	// 1. Admin creates a QRIS payment method.
	var method map[string]any
	admin.Call(t, "lms.lms.qris.admin_save_method", map[string]any{
		"type":         "qris",
		"name":         "QRIS Daksara",
		"provider":     "QRIS",
		"qr_image_url": "/files/qris.png",
		"instructions": "Scan QRIS sesuai nominal.",
		"is_active":    1,
		"sort_order":   1,
	}, &method)
	methodID := int64(method["id"].(float64))
	require.Greater(t, methodID, int64(0))

	// 2. Learner initiates checkout -> gets pending order with unique_code 1..555.
	var checkout map[string]any
	cl.Call(t, "lms.lms.qris.get_checkout", map[string]any{"course": course}, &checkout)
	require.Equal(t, false, checkout["enrolled"])
	order := checkout["order"].(map[string]any)
	orderID := order["order_id"].(string)
	uniqueCode := int(order["unique_code"].(float64))
	amount := int64(order["amount"].(float64))
	require.GreaterOrEqual(t, uniqueCode, 1)
	require.LessOrEqual(t, uniqueCode, 555)
	require.Equal(t, int64(150000+uniqueCode), amount)

	// Calling get_checkout again reuses the same active pending order.
	var checkout2 map[string]any
	cl.Call(t, "lms.lms.qris.get_checkout", map[string]any{"course": course}, &checkout2)
	require.Equal(t, orderID, checkout2["order"].(map[string]any)["order_id"])

	// 3. Learner submits proof.
	var updated map[string]any
	cl.Call(t, "lms.lms.qris.submit_proof", map[string]any{
		"order_id":          orderID,
		"payment_method_id": methodID,
		"proof_url":         "/private/files/bukti.jpg",
	}, &updated)
	require.Equal(t, "/private/files/bukti.jpg", updated["proof_url"])

	// 4. Admin approves -> order becomes paid and learner is enrolled.
	var verified map[string]any
	admin.Call(t, "lms.lms.qris.admin_verify_order", map[string]any{
		"order_id":   orderID,
		"action":     "approve",
		"admin_note": "Mutasi cocok",
	}, &verified)
	require.Equal(t, "paid", verified["status"])

	var statusResp map[string]any
	cl.Call(t, "lms.lms.qris.get_order_status", map[string]any{"order_id": orderID}, &statusResp)
	require.Equal(t, true, statusResp["enrolled"])
}

func TestQRISPaymentHookByAmount(t *testing.T) {
	env := newEnv(t)
	inst := env.User(t, "inst@x.com", "Course Creator")
	learner := env.User(t, "hook@x.com", "LMS Student")
	course := mkCourse(t, env, "Hook Course", inst, document.Doc{"paid_course": 1, "course_price": 200000, "currency": "IDR"})
	cl := env.Login(t, learner)

	var checkout map[string]any
	cl.Call(t, "lms.lms.qris.get_checkout", map[string]any{"course": course}, &checkout)
	order := checkout["order"].(map[string]any)
	amount := int64(order["amount"].(float64))

	// Hook matches by exact unique amount.
	paidOrder, err := payment.ProcessQRISPaymentHook(t.Context(), env.P, "", &amount, "paid", "REF-123", "auto")
	require.NoError(t, err)
	require.Equal(t, "paid", paidOrder.Status)
	require.Equal(t, "REF-123", paidOrder.MerchantReference)

	// Missing amount -> ErrQRISOrderNotFound.
	wrong := amount + 9999
	_, err = payment.ProcessQRISPaymentHook(t.Context(), env.P, "", &wrong, "paid", "", "")
	require.ErrorIs(t, err, payment.ErrQRISOrderNotFound)
}

func TestQRISBatchCheckoutAndVerify(t *testing.T) {
	env := newEnv(t)
	admin := env.Login(t, "Administrator")
	inst := env.User(t, "inst-qb@x.com", "Course Creator", "Moderator")
	learner := env.User(t, "learner-qb@x.com", "LMS Student")

	course := mkCourse(t, env, "Batch Exclusive Course", inst, document.Doc{"disable_self_learning": 1})
	batch := mkBatch(t, env, "Paid QRIS Batch", inst, document.Doc{
		"paid_batch": 1,
		"amount":     750000,
		"currency":   "IDR",
		"seat_count": 10,
		"courses":    []any{map[string]any{"course": course}},
	})

	cl := env.Login(t, learner)
	var checkout map[string]any
	cl.Call(t, "lms.lms.qris.get_checkout", map[string]any{
		"item_type": "batch",
		"item_id":   batch,
	}, &checkout)
	require.Equal(t, false, checkout["enrolled"])
	require.Equal(t, "batch", checkout["item_type"])
	order := checkout["order"].(map[string]any)
	orderID := order["order_id"].(string)
	require.Contains(t, orderID, "BATCH-")
	uniqueCode := int(order["unique_code"].(float64))
	require.Equal(t, int64(750000+uniqueCode), int64(order["amount"].(float64)))

	// Approve -> batch enrollment + auto-enrolled in batch course (even with disable_self_learning=1)
	var verified map[string]any
	admin.Call(t, "lms.lms.qris.admin_verify_order", map[string]any{
		"order_id": orderID,
		"action":   "approve",
	}, &verified)
	require.Equal(t, "paid", verified["status"])

	var statusResp map[string]any
	cl.Call(t, "lms.lms.qris.get_order_status", map[string]any{"order_id": orderID}, &statusResp)
	require.Equal(t, true, statusResp["enrolled"])

	var cCount int
	require.NoError(t, env.P.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM lms_enrollment WHERE member = $1 AND course = $2`, learner, course).Scan(&cCount))
	require.Equal(t, 1, cCount)
}
