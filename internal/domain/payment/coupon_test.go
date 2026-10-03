package payment_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/payment"
)

func newEnv(t *testing.T) *apptest.Env {
	t.Helper()
	return apptest.New(t, domain.Area{Name: "payment", Register: payment.Register, Mount: payment.Mount})
}

func mkCourse(t *testing.T, env *apptest.Env, title, instructor string, extra document.Doc) string {
	t.Helper()
	d := document.Doc{"doctype": "LMS Course", "title": title, "description": "d", "short_introduction": "s",
		"published": 1, "instructors": []any{map[string]any{"instructor": instructor}}}
	for k, v := range extra {
		d[k] = v
	}
	return env.Insert(t, d).Name()
}

func mkBatch(t *testing.T, env *apptest.Env, title, instructor string, extra document.Doc) string {
	t.Helper()
	d := document.Doc{"doctype": "LMS Batch", "title": title, "description": "d", "batch_details": "b",
		"start_date": "2099-01-01", "end_date": "2099-02-01", "start_time": "10:00:00", "end_time": "11:00:00",
		"timezone": "UTC", "published": 1, "seat_count": 10,
		"instructors": []any{map[string]any{"instructor": instructor}}}
	for k, v := range extra {
		d[k] = v
	}
	return env.Insert(t, d).Name()
}

func couponDoc(code string, pct int, items ...[2]string) document.Doc {
	rows := []any{}
	for _, it := range items {
		rows = append(rows, map[string]any{"reference_doctype": it[0], "reference_name": it[1]})
	}
	return document.Doc{"doctype": "LMS Coupon", "code": code, "discount_type": "Percentage",
		"percentage_discount": pct, "enabled": 1, "applicable_items": rows}
}

func listed(t *testing.T, cl *apptest.Client) map[string]bool {
	t.Helper()
	var rows []map[string]any
	cl.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Coupon", "fields": []string{"name"}, "limit_page_length": 0}, &rows)
	out := map[string]bool{}
	for _, r := range rows {
		out[fmt.Sprint(r["name"])] = true
	}
	return out
}

func setArgs(name string, values map[string]any) map[string]any {
	return map[string]any{"doctype": "LMS Coupon", "name": name, "fieldname": values}
}

// Port of lms/tests/security/test_coupon_scope.py.
func TestCouponScope(t *testing.T) {
	env := newEnv(t)
	author := env.User(t, "author@x.com", "Course Creator")
	outsider := env.User(t, "outsider@x.com", "Course Creator")
	evaluator := env.User(t, "eval@x.com", "Batch Evaluator")
	moderator := env.User(t, "mod@x.com", "Moderator")
	learner := env.User(t, "learner@x.com", "LMS Student")
	sysman := env.User(t, "sm@x.com", "System Manager")

	course := mkCourse(t, env, "Scope Course", author, document.Doc{"paid_course": 1, "course_price": 1000, "currency": "INR"})
	otherCourse := mkCourse(t, env, "Scope Other", outsider, nil)
	batch := mkBatch(t, env, "Scope Batch", author, nil)
	otherBatch := mkBatch(t, env, "Scope Other Batch", outsider, nil)

	merchant := env.Insert(t, couponDoc("WELCOME", 5, [2]string{"LMS Course", course})).Name()
	own := env.Insert(t, couponDoc("MINE", 20, [2]string{"LMS Course", course}, [2]string{"LMS Batch", batch})).Name()
	mixed := env.Insert(t, couponDoc("MIXED", 10, [2]string{"LMS Course", course}, [2]string{"LMS Course", otherCourse})).Name()
	gone := env.Insert(t, couponDoc("GONE", 10, [2]string{"LMS Course", course})).Name()
	_, err := env.P.Pool.Exec(env.Ctx, `UPDATE lms_coupon_item SET reference_name = 'course-that-is-gone' WHERE parent = $1`, gone)
	require.NoError(t, err)
	empty := env.Insert(t, couponDoc("EMPTY", 10, [2]string{"LMS Course", course})).Name()
	_, err = env.P.Pool.Exec(env.Ctx, `DELETE FROM lms_coupon_item WHERE parent = $1`, empty)
	require.NoError(t, err)

	mint := func(cl *apptest.Client, course, exc string) {
		t.Helper()
		doc := couponDoc("MINT"+course, 100, [2]string{"LMS Course", course})
		if exc == "" {
			cl.Call(t, "frappe.client.insert", map[string]any{"doc": doc}, nil)
			return
		}
		cl.Fail(t, "frappe.client.insert", map[string]any{"doc": doc}, exc)
	}
	get := func(cl *apptest.Client, name string) {
		t.Helper()
		cl.Fail(t, "frappe.client.get", map[string]any{"doctype": "LMS Coupon", "name": name}, "PermissionError")
	}

	for _, who := range []string{outsider, evaluator} {
		cl := env.Login(t, who)
		t.Run("unrelated cannot mint/read/list/delete "+who, func(t *testing.T) {
			mint(cl, course, "PermissionError")
			get(cl, merchant)
			require.False(t, listed(t, cl)[merchant])
			cl.Fail(t, "frappe.client.delete", map[string]any{"doctype": "LMS Coupon", "name": merchant}, "PermissionError")
			require.True(t, env.Exists("LMS Coupon", merchant))
		})
	}

	t.Run("unrelated cannot repoint the merchant's code", func(t *testing.T) {
		cl := env.Login(t, evaluator)
		cl.Fail(t, "frappe.client.set_value", setArgs(merchant, map[string]any{
			"percentage_discount": 100, "applicable_items": []any{map[string]any{"reference_doctype": "LMS Course", "reference_name": otherCourse}}}), "PermissionError")
		require.EqualValues(t, 5, env.Get(t, "LMS Coupon", merchant)["percentage_discount"])
	})

	authorCl := env.Login(t, author)
	countItems := func(name string) int {
		var n int
		require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM lms_coupon_item WHERE parent = $1`, name).Scan(&n))
		return n
	}
	t.Run("author cannot repoint own coupon at someone else's course or batch", func(t *testing.T) {
		items := []any{
			map[string]any{"reference_doctype": "LMS Course", "reference_name": course},
			map[string]any{"reference_doctype": "LMS Batch", "reference_name": batch},
			map[string]any{"reference_doctype": "LMS Course", "reference_name": otherCourse},
		}
		authorCl.Fail(t, "frappe.client.set_value", setArgs(own, map[string]any{"applicable_items": items}), "PermissionError")
		authorCl.Fail(t, "frappe.client.set_value", setArgs(own, map[string]any{
			"applicable_items": []any{map[string]any{"reference_doctype": "LMS Batch", "reference_name": otherBatch}}}), "PermissionError")
		require.Equal(t, 2, countItems(own))
	})

	t.Run("coupon spanning two authors belongs to neither", func(t *testing.T) {
		for _, who := range []string{author, outsider} {
			cl := env.Login(t, who)
			require.False(t, listed(t, cl)[mixed])
			get(cl, mixed)
		}
	})

	t.Run("gone target and empty coupon are denied", func(t *testing.T) {
		get(authorCl, gone)
		get(authorCl, empty)
		l := listed(t, authorCl)
		require.False(t, l[gone])
		require.False(t, l[empty])
	})

	t.Run("gone batch is denied even to its old instructor", func(t *testing.T) {
		b := mkBatch(t, env, "Gone Batch", author, nil)
		c := env.Insert(t, couponDoc("GONEB", 10, [2]string{"LMS Batch", b})).Name()
		_, err := env.P.Pool.Exec(env.Ctx, `DELETE FROM lms_batch WHERE name = $1`, b)
		require.NoError(t, err)
		get(authorCl, c)
		require.False(t, listed(t, authorCl)[c])
	})

	t.Run("half-filled item defers to the mandatory check", func(t *testing.T) {
		doc := couponDoc("HALF", 10)
		doc["applicable_items"] = []any{map[string]any{"reference_doctype": "LMS Course"}}
		authorCl.Fail(t, "frappe.client.insert", map[string]any{"doc": doc}, "MandatoryError")
	})

	t.Run("learner and guest reach no coupon", func(t *testing.T) {
		for _, cl := range []*apptest.Client{env.Login(t, learner), env.Guest()} {
			r := cl.Post("frappe.client.get", map[string]any{"doctype": "LMS Coupon", "name": merchant})
			require.NotEqual(t, 200, r.Status)
			r = cl.Post("frappe.client.get_list", map[string]any{"doctype": "LMS Coupon"})
			require.NotEqual(t, 200, r.Status)
		}
	})

	t.Run("course's own instructor authors a coupon", func(t *testing.T) {
		var out map[string]any
		authorCl.Call(t, "frappe.client.insert", map[string]any{"doc": couponDoc("authorown", 100, [2]string{"LMS Course", course})}, &out)
		require.Equal(t, author, out["owner"])
		require.Equal(t, "AUTHOROWN", out["code"])
		require.True(t, listed(t, authorCl)[fmt.Sprint(out["name"])])
		require.True(t, listed(t, authorCl)[own])
		var got map[string]any
		authorCl.Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Coupon", "name": own}, &got)
		require.Equal(t, "MINE", got["code"])
	})

	t.Run("moderator authors a coupon and a learner redeems it", func(t *testing.T) {
		cl := env.Login(t, moderator)
		var out map[string]any
		cl.Call(t, "frappe.client.insert", map[string]any{"doc": couponDoc("LEGIT", 20, [2]string{"LMS Course", course})}, &out)
		require.True(t, listed(t, cl)[fmt.Sprint(out["name"])])
		lc := env.Login(t, learner)
		var sum map[string]any
		lc.Call(t, "lms.lms.utils.get_order_summary", map[string]any{"doctype": "LMS Course", "docname": course, "coupon": "LEGIT", "country": "Germany"}, &sum)
		require.EqualValues(t, 200, sum["discount_amount"])
		require.EqualValues(t, 800, sum["total_amount"])
		// redemption works although the learner cannot read the coupon
		lc.Call(t, "lms.lms.utils.get_order_summary", map[string]any{"doctype": "LMS Course", "docname": course, "coupon": "WELCOME", "country": "Germany"}, &sum)
		require.EqualValues(t, 50, sum["discount_amount"])
	})

	t.Run("system manager reaches any coupon", func(t *testing.T) {
		cl := env.Login(t, sysman)
		require.True(t, listed(t, cl)[merchant])
		var got map[string]any
		cl.Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Coupon", "name": merchant}, &got)
		require.Equal(t, "WELCOME", got["code"])
	})
}
