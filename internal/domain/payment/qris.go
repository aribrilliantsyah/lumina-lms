package payment

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/files"
	"lms/internal/model"
	"lms/internal/platform"
)

// QRISMethod is a configured manual/QRIS payment method.
type QRISMethod struct {
	ID            int64  `json:"id"`
	Type          string `json:"type"` // qris | bank | ewallet
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	AccountNumber string `json:"account_number"`
	AccountName   string `json:"account_name"`
	Instructions  string `json:"instructions"`
	QRImageURL    string `json:"qr_image_url"`
	LogoURL       string `json:"logo_url"`
	IsActive      bool   `json:"is_active"`
	SortOrder     int    `json:"sort_order"`
}

// QRISOrder is a pending/paid/expired/rejected course or batch payment order.
type QRISOrder struct {
	ID                int64      `json:"id"`
	OrderID           string     `json:"order_id"`
	Member            string     `json:"member"`
	MemberName        string     `json:"member_name,omitempty"`
	ItemType          string     `json:"item_type"` // course | batch
	Course            string     `json:"course"`
	Batch             string     `json:"batch,omitempty"`
	CourseTitle       string     `json:"course_title,omitempty"`
	BatchTitle        string     `json:"batch_title,omitempty"`
	PaymentMethodID   *int64     `json:"payment_method_id"`
	PaymentMethodName string     `json:"payment_method_name,omitempty"`
	BaseAmount        int64      `json:"base_amount"`
	UniqueCode        int        `json:"unique_code"`
	Amount            int64      `json:"amount"`
	Currency          string     `json:"currency"`
	Status            string     `json:"status"`
	ProofURL          string     `json:"proof_url"`
	ProofUploadedAt   *time.Time `json:"proof_uploaded_at"`
	VerifiedBy        string     `json:"verified_by"`
	VerifiedAt        *time.Time `json:"verified_at"`
	AdminNote         string     `json:"admin_note"`
	MerchantReference string     `json:"merchant_reference"`
	PaidAt            *time.Time `json:"paid_at"`
	ExpiresAt         *time.Time `json:"expires_at"`
	CreatedAt         time.Time  `json:"created_at"`
}

var (
	ErrQRISOrderNotFound  = errors.New("pembayaran tidak ditemukan")
	ErrQRISAmountAmbiguous = errors.New("nominal pembayaran ambigu")
)

func registerQRIS(p *platform.Platform) {
	p.Methods.Add("lms.lms.qris.get_checkout", func(c *echo.Context, a compat.Args) (any, error) {
		itemType := strings.TrimSpace(a.String("item_type"))
		itemID := strings.TrimSpace(a.String("item_id"))
		if itemID == "" {
			if b := strings.TrimSpace(a.String("batch")); b != "" {
				itemType, itemID = "batch", b
			} else {
				itemID = strings.TrimSpace(a.String("course"))
			}
		}
		if itemType == "" {
			itemType = "course"
		}
		return qrisCheckout(common.Ctx(c), p, itemType, itemID, a.String("coupon_code"))
	})
	p.Methods.Add("lms.lms.qris.get_order_status", func(c *echo.Context, a compat.Args) (any, error) {
		return qrisOrderStatus(common.Ctx(c), p, a.String("order_id"))
	})
	p.Methods.Register(compat.Method{
		Name:    "lms.lms.qris.submit_proof",
		Methods: []string{http.MethodPost},
		Handler: func(c *echo.Context, a compat.Args) (any, error) {
			return qrisSubmitProof(common.Ctx(c), p, a.String("order_id"), int64(a.Int("payment_method_id", 0)), a.String("proof_url"))
		},
	})
	p.Methods.Add("lms.lms.qris.admin_list_methods", func(c *echo.Context, a compat.Args) (any, error) {
		if err := requireQRISAdmin(common.Ctx(c)); err != nil {
			return nil, err
		}
		return listQRISMethods(common.Ctx(c), p, false)
	})
	p.Methods.Register(compat.Method{
		Name:    "lms.lms.qris.admin_save_method",
		Methods: []string{http.MethodPost},
		Handler: func(c *echo.Context, a compat.Args) (any, error) {
			if err := requireQRISAdmin(common.Ctx(c)); err != nil {
				return nil, err
			}
			m := QRISMethod{
				ID:            int64(a.Int("id", 0)),
				Type:          strings.TrimSpace(a.String("type")),
				Name:          strings.TrimSpace(a.String("name")),
				Provider:      strings.TrimSpace(a.String("provider")),
				AccountNumber: strings.TrimSpace(a.String("account_number")),
				AccountName:   strings.TrimSpace(a.String("account_name")),
				Instructions:  strings.TrimSpace(a.String("instructions")),
				QRImageURL:    strings.TrimSpace(a.String("qr_image_url")),
				LogoURL:       strings.TrimSpace(a.String("logo_url")),
				IsActive:      compat.Truthy(a.Raw("is_active")),
				SortOrder:     a.Int("sort_order", 0),
			}
			return saveQRISMethod(common.Ctx(c), p, m)
		},
	})
	p.Methods.Register(compat.Method{
		Name:    "lms.lms.qris.admin_delete_method",
		Methods: []string{http.MethodPost},
		Handler: func(c *echo.Context, a compat.Args) (any, error) {
			if err := requireQRISAdmin(common.Ctx(c)); err != nil {
				return nil, err
			}
			return nil, deleteQRISMethod(common.Ctx(c), p, int64(a.Int("id", 0)))
		},
	})
	p.Methods.Add("lms.lms.qris.admin_list_orders", func(c *echo.Context, a compat.Args) (any, error) {
		if err := requireQRISAdmin(common.Ctx(c)); err != nil {
			return nil, err
		}
		return listQRISOrders(common.Ctx(c), p, a.String("status"), a.String("q"))
	})
	p.Methods.Register(compat.Method{
		Name:    "lms.lms.qris.admin_verify_order",
		Methods: []string{http.MethodPost},
		Handler: func(c *echo.Context, a compat.Args) (any, error) {
			ctx := common.Ctx(c)
			if err := requireQRISAdmin(ctx); err != nil {
				return nil, err
			}
			return verifyQRISOrder(ctx, p, a.String("order_id"), a.String("action"), a.String("admin_note"))
		},
	})
}

func requireQRISAdmin(ctx context.Context) error {
	ac := actor.From(ctx)
	if ac.IsGuest() || !ac.HasAnyRole("System Manager", common.RoleModerator) {
		return compat.Permission("Only System Manager or Moderator can manage QRIS payments.")
	}
	return nil
}

func listQRISMethods(ctx context.Context, p *platform.Platform, activeOnly bool) ([]QRISMethod, error) {
	q := `SELECT id, type, name, provider, account_number, account_name, instructions, qr_image_url, logo_url, is_active, sort_order
		FROM qris_payment_methods WHERE deleted_at IS NULL`
	if activeOnly {
		q += ` AND is_active = TRUE`
	}
	q += ` ORDER BY sort_order ASC, id ASC`
	rows, err := db(ctx, p).Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QRISMethod{}
	for rows.Next() {
		var m QRISMethod
		if err := rows.Scan(&m.ID, &m.Type, &m.Name, &m.Provider, &m.AccountNumber, &m.AccountName,
			&m.Instructions, &m.QRImageURL, &m.LogoURL, &m.IsActive, &m.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func saveQRISMethod(ctx context.Context, p *platform.Platform, m QRISMethod) (QRISMethod, error) {
	if m.Name == "" {
		return m, compat.Validation("Payment method name is required.")
	}
	switch m.Type {
	case "qris", "bank", "ewallet":
	case "":
		m.Type = "qris"
	default:
		return m, compat.Validation("Type must be qris, bank, or ewallet.")
	}
	if m.ID > 0 {
		_, err := db(ctx, p).Exec(ctx, `UPDATE qris_payment_methods
			SET type=$2, name=$3, provider=$4, account_number=$5, account_name=$6, instructions=$7,
				qr_image_url=$8, logo_url=$9, is_active=$10, sort_order=$11, updated_at=now()
			WHERE id=$1 AND deleted_at IS NULL`,
			m.ID, m.Type, m.Name, m.Provider, m.AccountNumber, m.AccountName, m.Instructions,
			m.QRImageURL, m.LogoURL, m.IsActive, m.SortOrder)
		return m, err
	}
	err := db(ctx, p).QueryRow(ctx, `INSERT INTO qris_payment_methods
		(type, name, provider, account_number, account_name, instructions, qr_image_url, logo_url, is_active, sort_order)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		m.Type, m.Name, m.Provider, m.AccountNumber, m.AccountName, m.Instructions,
		m.QRImageURL, m.LogoURL, m.IsActive, m.SortOrder).Scan(&m.ID)
	return m, err
}

func deleteQRISMethod(ctx context.Context, p *platform.Platform, id int64) error {
	if id <= 0 {
		return compat.Validation("Invalid payment method id.")
	}
	_, err := db(ctx, p).Exec(ctx, `UPDATE qris_payment_methods SET deleted_at = now(), is_active = FALSE WHERE id = $1`, id)
	return err
}

func qrisCheckout(ctx context.Context, p *platform.Platform, itemType, itemID, coupon string) (map[string]any, error) {
	ac := actor.From(ctx)
	if ac.IsGuest() || ac.User == "" {
		return nil, compat.Permission("Please login to continue with payment.")
	}
	itemType = strings.ToLower(strings.TrimSpace(itemType))
	if itemType == "" {
		itemType = "course"
	}
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		if itemType == "batch" {
			return nil, compat.Validation("Batch is required.")
		}
		return nil, compat.Validation("Course is required.")
	}
	doctype := "LMS Course"
	redirectPath := "courses/" + itemID
	switch itemType {
	case "course":
		if exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE member = $1 AND course = $2`, ac.User, itemID) {
			return map[string]any{
				"enrolled": true,
				"redirect": common.LMSRoute(p, redirectPath),
			}, nil
		}
	case "batch":
		doctype = "LMS Batch"
		redirectPath = "batches/" + itemID
		if exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE member = $1 AND batch = $2`, ac.User, itemID) {
			return map[string]any{
				"enrolled": true,
				"redirect": common.LMSRoute(p, redirectPath),
			}, nil
		}
		if ok, msg := verifyBillingAccess(ctx, p, doctype, itemID, "batch", ac.User); !ok {
			return nil, compat.Validation("%s", msg)
		}
	default:
		return nil, compat.Validation("Unsupported checkout type.")
	}

	details, err := orderSummary(ctx, p, doctype, itemID, coupon, "")
	if err != nil {
		return nil, err
	}
	title := details.Str("title")
	currency := details.Str("currency")
	if currency == "" {
		currency = "IDR"
	}
	baseAmount := int64(math.Round(details.Float("total_amount")))
	if baseAmount <= 0 {
		if itemType == "batch" {
			if _, err := p.Model.Insert(asMember(ctx, ac.User), document.Doc{
				"doctype": "LMS Batch Enrollment", "member": ac.User, "batch": itemID,
			}); err != nil {
				return nil, err
			}
		} else {
			if _, err := p.Model.Insert(asMember(ctx, ac.User), document.Doc{
				"doctype": "LMS Enrollment", "member": ac.User, "course": itemID,
			}); err != nil {
				return nil, err
			}
		}
		return map[string]any{
			"enrolled": true,
			"redirect": common.LMSRoute(p, redirectPath),
		}, nil
	}

	methods, err := listQRISMethods(ctx, p, true)
	if err != nil {
		return nil, err
	}
	order, err := ensureQRISOrder(ctx, p, ac.User, itemType, itemID, title, baseAmount, currency)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"enrolled":        false,
		"item_type":       itemType,
		"item_title":      title,
		"course_title":    title,
		"order":           order,
		"payment_methods": methods,
	}
	if itemType == "batch" {
		out["batch_title"] = title
	}
	return out, nil
}

func ensureQRISOrder(ctx context.Context, p *platform.Platform, member, itemType, itemID, itemTitle string, baseAmount int64, currency string) (QRISOrder, error) {
	var o QRISOrder
	itemCond := "o.course = $3"
	if itemType == "batch" {
		itemCond = "o.batch = $3"
	}
	err := scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+`
		WHERE o.member = $1 AND coalesce(nullif(o.item_type,''),'course') = $2 AND `+itemCond+` AND o.status = 'pending'
		  AND (o.expires_at IS NULL OR o.expires_at > now())
		ORDER BY o.created_at DESC LIMIT 1`, member, itemType, itemID), &o)
	if err == nil && o.BaseAmount == baseAmount {
		o.CourseTitle = itemTitle
		if itemType == "batch" {
			o.BatchTitle = itemTitle
		}
		return o, nil
	}

	code, err := generateQRISUniqueCode(ctx, p)
	if err != nil {
		return o, err
	}
	short := strings.ReplaceAll(itemID, " ", "")
	if len(short) > 8 {
		short = short[:8]
	}
	prefix := "COURSE"
	courseCol, batchCol := itemID, ""
	if itemType == "batch" {
		prefix = "BATCH"
		courseCol, batchCol = "", itemID
	}
	orderID := fmt.Sprintf("%s-%s-%d", prefix, strings.ToUpper(short), time.Now().UnixMilli())
	amount := baseAmount + int64(code)
	expires := time.Now().Add(24 * time.Hour)

	err = db(ctx, p).QueryRow(ctx, `INSERT INTO qris_course_orders
		(order_id, member, item_type, course, batch, base_amount, unique_code, amount, currency, status, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10)
		RETURNING id, created_at`,
		orderID, member, itemType, courseCol, batchCol, baseAmount, code, amount, currency, expires).Scan(&o.ID, &o.CreatedAt)
	if err != nil {
		return o, err
	}
	o.OrderID = orderID
	o.Member = member
	o.ItemType = itemType
	o.Course = courseCol
	o.Batch = batchCol
	o.CourseTitle = itemTitle
	if itemType == "batch" {
		o.BatchTitle = itemTitle
	}
	o.BaseAmount = baseAmount
	o.UniqueCode = code
	o.Amount = amount
	o.Currency = currency
	o.Status = "pending"
	o.ExpiresAt = &expires
	return o, nil
}

// generateQRISUniqueCode picks a random 1..555 code not used by active pending or paid orders (matching DAK).
func generateQRISUniqueCode(ctx context.Context, p *platform.Platform) (int, error) {
	rows, err := db(ctx, p).Query(ctx, `SELECT DISTINCT unique_code FROM qris_course_orders
		WHERE status = 'paid' OR (status = 'pending' AND (expires_at IS NULL OR expires_at > now()))`)
	if err != nil {
		return 0, err
	}
	used := make(map[int]bool)
	for rows.Next() {
		var c int
		if err := rows.Scan(&c); err == nil {
			used[c] = true
		}
	}
	rows.Close()

	avail := make([]int, 0, 555)
	for i := 1; i <= 555; i++ {
		if !used[i] {
			avail = append(avail, i)
		}
	}
	if len(avail) == 0 {
		return 0, compat.Validation("Kode unik pembayaran sedang penuh, silakan coba beberapa saat lagi.")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(avail))))
	if err != nil {
		return avail[0], nil
	}
	return avail[n.Int64()], nil
}

const qrisOrderSelect = `SELECT o.id, o.order_id, o.member, coalesce(u.full_name, o.member),
	coalesce(nullif(o.item_type,''),'course'), coalesce(o.course,''), coalesce(o.batch,''),
	CASE
	  WHEN coalesce(nullif(o.item_type,''),'course') = 'batch' THEN coalesce(b.title, o.batch)
	  ELSE coalesce(c.title, o.course)
	END,
	coalesce(b.title, o.batch, ''),
	o.payment_method_id, coalesce(pm.name, ''),
	o.base_amount, o.unique_code, o.amount, o.currency, o.status, o.proof_url, o.proof_uploaded_at,
	o.verified_by, o.verified_at, o.admin_note, o.merchant_reference, o.paid_at, o.expires_at, o.created_at
	FROM qris_course_orders o
	LEFT JOIN "user" u ON u.name = o.member
	LEFT JOIN lms_course c ON c.name = o.course
	LEFT JOIN lms_batch b ON b.name = o.batch
	LEFT JOIN qris_payment_methods pm ON pm.id = o.payment_method_id`

func scanQRISOrder(row pgx.Row, o *QRISOrder) error {
	return row.Scan(&o.ID, &o.OrderID, &o.Member, &o.MemberName,
		&o.ItemType, &o.Course, &o.Batch, &o.CourseTitle, &o.BatchTitle,
		&o.PaymentMethodID, &o.PaymentMethodName,
		&o.BaseAmount, &o.UniqueCode, &o.Amount, &o.Currency, &o.Status, &o.ProofURL, &o.ProofUploadedAt,
		&o.VerifiedBy, &o.VerifiedAt, &o.AdminNote, &o.MerchantReference, &o.PaidAt, &o.ExpiresAt, &o.CreatedAt)
}

func qrisOrderStatus(ctx context.Context, p *platform.Platform, orderID string) (map[string]any, error) {
	ac := actor.From(ctx)
	if ac.IsGuest() {
		return nil, compat.Permission("Login required.")
	}
	var o QRISOrder
	if err := scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1`, orderID), &o); err != nil {
		return nil, compat.NotFound("Order not found.")
	}
	if o.Member != ac.User && !ac.HasAnyRole("System Manager", common.RoleModerator) {
		return nil, compat.Permission("Not permitted.")
	}
	var enrolled bool
	if o.ItemType == "batch" {
		enrolled = exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE member = $1 AND batch = $2`, o.Member, o.Batch)
	} else {
		enrolled = exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE member = $1 AND course = $2`, o.Member, o.Course)
	}
	return map[string]any{"order": o, "enrolled": enrolled}, nil
}

func qrisSubmitProof(ctx context.Context, p *platform.Platform, orderID string, methodID int64, proofURL string) (QRISOrder, error) {
	ac := actor.From(ctx)
	var o QRISOrder
	if ac.IsGuest() {
		return o, compat.Permission("Login required.")
	}
	proofURL = strings.TrimSpace(proofURL)
	if proofURL == "" {
		return o, compat.Validation("Bukti pembayaran wajib diunggah.")
	}
	if err := scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1`, orderID), &o); err != nil {
		return o, compat.NotFound("Order tidak ditemukan.")
	}
	if o.Member != ac.User {
		return o, compat.Permission("Not permitted.")
	}
	if o.Status != "pending" {
		return o, compat.Validation("Status order tidak lagi menunggu pembayaran.")
	}
	var mID *int64
	if methodID > 0 {
		mID = &methodID
	}
	_, err := db(ctx, p).Exec(ctx, `UPDATE qris_course_orders
		SET payment_method_id = $2, proof_url = $3, proof_uploaded_at = now(), updated_at = now()
		WHERE order_id = $1`, orderID, mID, proofURL)
	if err != nil {
		return o, err
	}
	_ = scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1`, orderID), &o)
	return o, nil
}

func listQRISOrders(ctx context.Context, p *platform.Platform, status, q string) ([]QRISOrder, error) {
	where := []string{"1=1"}
	args := []any{}
	if s := strings.TrimSpace(status); s != "" && s != "all" {
		args = append(args, s)
		where = append(where, fmt.Sprintf("o.status = $%d", len(args)))
	}
	if qs := strings.TrimSpace(q); qs != "" {
		args = append(args, "%"+strings.ToLower(qs)+"%")
		where = append(where, fmt.Sprintf("(lower(o.order_id) LIKE $%d OR lower(o.member) LIKE $%d OR lower(coalesce(u.full_name,'')) LIKE $%d OR lower(coalesce(c.title,'')) LIKE $%d OR lower(coalesce(b.title,'')) LIKE $%d)", len(args), len(args), len(args), len(args), len(args)))
	}
	rows, err := db(ctx, p).Query(ctx, qrisOrderSelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY o.created_at DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QRISOrder{}
	for rows.Next() {
		var o QRISOrder
		if err := scanQRISOrder(rows, &o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func verifyQRISOrder(ctx context.Context, p *platform.Platform, orderID, action, note string) (QRISOrder, error) {
	ac := actor.From(ctx)
	switch action {
	case "approve", "paid":
		return MarkQRISOrderPaid(ctx, p, orderID, ac.User, note, "")
	case "reject":
		var o QRISOrder
		_, err := db(ctx, p).Exec(ctx, `UPDATE qris_course_orders
			SET status = 'rejected', verified_by = $2, verified_at = now(), admin_note = $3, updated_at = now()
			WHERE order_id = $1 AND status = 'pending'`, orderID, ac.User, note)
		if err != nil {
			return o, err
		}
		_ = scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1`, orderID), &o)
		return o, nil
	default:
		return QRISOrder{}, compat.Validation("Action must be approve or reject.")
	}
}

// MarkQRISOrderPaid marks a QRIS order as paid, records LMS Payment, and enrolls the learner.
func MarkQRISOrderPaid(ctx context.Context, p *platform.Platform, orderID, verifiedBy, note, merchantRef string) (QRISOrder, error) {
	var o QRISOrder
	err := p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := scanQRISOrder(tx.QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1 FOR UPDATE OF o`, orderID), &o); err != nil {
			return ErrQRISOrderNotFound
		}
		if o.Status == "paid" {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE qris_course_orders
			SET status = 'paid', verified_by = $2, verified_at = now(), admin_note = $3,
				merchant_reference = coalesce(nullif($4,''), merchant_reference), paid_at = now(), updated_at = now()
			WHERE id = $1`, o.ID, verifiedBy, note, merchantRef); err != nil {
			return err
		}
		addr, err := saveAddress(ctx, p, o.Member, map[string]any{
			"address_line1": "QRIS Checkout",
			"city":          "-",
			"country":       "Indonesia",
		})
		if err != nil {
			return err
		}
		var src string
		if err := tx.QueryRow(ctx, `SELECT name FROM lms_source LIMIT 1`).Scan(&src); err != nil {
			sdoc, serr := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "LMS Source", "source": "QRIS"})
			if serr != nil {
				return serr
			}
			src = sdoc.Name()
		}
		payForType, payForDoc := "LMS Course", o.Course
		if o.ItemType == "batch" {
			payForType, payForDoc = "LMS Batch", o.Batch
		}
		payDoc, err := p.Model.Insert(model.Sudo(ctx), document.Doc{
			"doctype":                   "LMS Payment",
			"member":                    o.Member,
			"billing_name":              o.MemberName,
			"address":                   addr,
			"source":                    src,
			"amount":                    float64(o.Amount),
			"currency":                  o.Currency,
			"payment_for_document_type": payForType,
			"payment_for_document":      payForDoc,
			"order_id":                  o.OrderID,
			"payment_id":                merchantRef,
			"payment_received":          1,
			"member_consent":            1,
		})
		if err != nil {
			return err
		}
		if o.ItemType == "batch" {
			if !exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE member = $1 AND batch = $2`, o.Member, o.Batch) {
				if err := completeEnrollment(ctx, p, o.Member, payDoc.Name(), "LMS Batch", o.Batch); err != nil {
					return err
				}
			}
		} else if !exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE member = $1 AND course = $2`, o.Member, o.Course) {
			if err := completeEnrollment(ctx, p, o.Member, payDoc.Name(), "LMS Course", o.Course); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return o, err
	}
	_ = scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1`, orderID), &o)
	return o, nil
}

// ProcessQRISPaymentHook matches an incoming payment notification by order_id or unique amount (DAK pattern).
func ProcessQRISPaymentHook(ctx context.Context, p *platform.Platform, orderID string, amount *int64, status, merchantRef, note string) (QRISOrder, error) {
	orderID = strings.TrimSpace(orderID)
	if orderID != "" {
		if status == "" || status == "paid" {
			return MarkQRISOrderPaid(ctx, p, orderID, "payment-hook", note, merchantRef)
		}
	}
	if amount == nil || *amount <= 0 {
		return QRISOrder{}, ErrQRISOrderNotFound
	}
	rows, err := db(ctx, p).Query(ctx, `SELECT order_id FROM qris_course_orders
		WHERE status = 'pending' AND amount = $1 AND (expires_at IS NULL OR expires_at > now())`, *amount)
	if err != nil {
		return QRISOrder{}, err
	}
	var matches []string
	for rows.Next() {
		var oid string
		if err := rows.Scan(&oid); err == nil {
			matches = append(matches, oid)
		}
	}
	rows.Close()
	if len(matches) == 0 {
		return QRISOrder{}, ErrQRISOrderNotFound
	}
	if len(matches) > 1 {
		return QRISOrder{}, ErrQRISAmountAmbiguous
	}
	return MarkQRISOrderPaid(ctx, p, matches[0], "payment-hook", note, merchantRef)
}

func mountQRIS(p *platform.Platform, e *echo.Echo, f *files.Files) {
	e.POST("/api/lms/qris/orders/:orderId/proof", handleQRISProofUpload(p, f))
	e.GET("/api/lms/qris/orders/:orderId/proof", handleQRISProofServe(p))
}

var allowedProofExts = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
	".pdf":  "application/pdf",
}

func handleQRISProofUpload(p *platform.Platform, f *files.Files) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ctx := common.Ctx(c)
		ac := actor.From(ctx)
		if ac.IsGuest() || ac.User == "" {
			return compat.Permission("Login required.")
		}
		orderID := c.Param("orderId")
		var o QRISOrder
		if err := scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1`, orderID), &o); err != nil {
			return compat.NotFound("Order tidak ditemukan.")
		}
		if o.Member != ac.User {
			return compat.Permission("Not permitted.")
		}
		if o.Status != "pending" {
			return compat.Validation("Status order tidak lagi menunggu pembayaran.")
		}
		fh, err := c.FormFile("file")
		if err != nil {
			return compat.Validation("File bukti pembayaran wajib dipilih.")
		}
		const maxProofBytes = 5 << 20
		if fh.Size > maxProofBytes {
			return compat.Validation("Ukuran file maksimal 5 MB.")
		}
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		ct, ok := allowedProofExts[ext]
		if !ok {
			return compat.Validation("Format file harus JPG, PNG, WebP, atau PDF.")
		}
		src, err := fh.Open()
		if err != nil {
			return err
		}
		defer src.Close()

		var methodID *int64
		if raw := strings.TrimSpace(c.FormValue("payment_method_id")); raw != "" {
			if id, perr := strconv.ParseInt(raw, 10, 64); perr == nil && id > 0 {
				methodID = &id
			}
		}

		var proofURL, proofKey string
		if s3Store := files.NewS3(p.Cfg); s3Store != nil {
			proofKey = fmt.Sprintf("lms/qris-proofs/%s-%d%s", o.OrderID, time.Now().UnixMilli(), ext)
			if err := s3Store.Put(ctx, proofKey, src, fh.Size, ct); err != nil {
				return err
			}
			proofURL = "/api/lms/qris/orders/" + url.PathEscape(o.OrderID) + "/proof"
		} else {
			saved, err := f.Save(ctx, filepath.Base(fh.Filename), src, true, nil)
			if err != nil {
				return err
			}
			proofURL = saved.Str("file_url")
		}

		_, err = db(ctx, p).Exec(ctx, `UPDATE qris_course_orders
			SET payment_method_id = $2, proof_url = $3, proof_s3_key = $4, proof_uploaded_at = now(), updated_at = now()
			WHERE order_id = $1`, o.OrderID, methodID, proofURL, proofKey)
		if err != nil {
			return err
		}
		_ = scanQRISOrder(db(ctx, p).QueryRow(ctx, qrisOrderSelect+` WHERE o.order_id = $1`, o.OrderID), &o)
		return c.JSON(http.StatusOK, map[string]any{"message": o})
	}
}

func handleQRISProofServe(p *platform.Platform) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ctx := common.Ctx(c)
		ac := actor.From(ctx)
		if ac.IsGuest() || ac.User == "" {
			return compat.Permission("Login required.")
		}
		orderID := c.Param("orderId")
		var member, s3Key string
		if err := db(ctx, p).QueryRow(ctx, `SELECT member, coalesce(proof_s3_key, '') FROM qris_course_orders WHERE order_id = $1`, orderID).Scan(&member, &s3Key); err != nil {
			return compat.NotFound("Order tidak ditemukan.")
		}
		if member != ac.User && !ac.HasAnyRole("System Manager", common.RoleModerator) {
			return compat.Permission("Not permitted.")
		}
		if s3Key == "" {
			return compat.NotFound("Bukti pembayaran tidak ditemukan.")
		}
		s3Store := files.NewS3(p.Cfg)
		if s3Store == nil {
			return compat.NotFound("S3 storage belum dikonfigurasi.")
		}
		body, ct, err := s3Store.Get(ctx, s3Key)
		if err != nil {
			return err
		}
		defer body.Close()
		if ct == "" {
			ct = "application/octet-stream"
		}
		c.Response().Header().Set("Cache-Control", "private, max-age=60")
		c.Response().Header().Set("Content-Type", ct)
		c.Response().WriteHeader(http.StatusOK)
		_, err = io.Copy(c.Response(), body)
		return err
	}
}
