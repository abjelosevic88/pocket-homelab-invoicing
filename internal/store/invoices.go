package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"sort"
	"strings"
)

const invoiceCols = `i.id, i.number, i.client_id, c.name, i.status, i.issue_date, i.due_date, i.currency, i.exchange_rate, i.billing_mode, i.period_start, i.period_end, i.po_number, i.discount_type, i.discount_value, i.subtotal, i.discount_total, i.tax_total, i.total, i.amount_paid, i.notes, i.terms, i.footer, i.template_id, i.recurring_id, i.public_token, i.sent_at, i.viewed_at, i.paid_at, i.created_at, i.updated_at, i.custom_fields, i.worked_days, COALESCE(i.user_id, 0)`

func scanInvoice(row interface{ Scan(...any) error }) (*Invoice, error) {
	var inv Invoice
	var cf, wd string
	if err := row.Scan(&inv.ID, &inv.Number, &inv.ClientID, &inv.ClientName, &inv.Status, &inv.IssueDate, &inv.DueDate, &inv.Currency, &inv.ExchangeRate, &inv.BillingMode, &inv.PeriodStart, &inv.PeriodEnd, &inv.PONumber, &inv.DiscountType, &inv.DiscountValue, &inv.Subtotal, &inv.DiscountTotal, &inv.TaxTotal, &inv.Total, &inv.AmountPaid, &inv.Notes, &inv.Terms, &inv.Footer, &inv.TemplateID, &inv.RecurringID, &inv.PublicToken, &inv.SentAt, &inv.ViewedAt, &inv.PaidAt, &inv.CreatedAt, &inv.UpdatedAt, &cf, &wd, &inv.UserID); err != nil {
		return nil, err
	}
	inv.CustomFields = map[string]string{}
	_ = json.Unmarshal([]byte(cf), &inv.CustomFields)
	inv.WorkedDays = []string{}
	_ = json.Unmarshal([]byte(wd), &inv.WorkedDays)
	inv.Balance = inv.Total - inv.AmountPaid
	if inv.Balance < 0.000001 && inv.Balance > -0.000001 {
		inv.Balance = 0
	}
	return &inv, nil
}

// InvoiceFilter narrows ListInvoices.
type InvoiceFilter struct {
	Status   string
	ClientID int64
	Search   string
	From     string // issue_date >=
	To       string // issue_date <=
	Limit    int
	Offset   int
	IDs      []int64 // only these (nil = any)
}

// ListInvoices returns invoices matching the filter (no items).
func (s *Store) ListInvoices(ctx context.Context, uid int64, f InvoiceFilter) ([]Invoice, int, error) {
	where := ` FROM invoices i JOIN clients c ON c.id = i.client_id WHERE i.user_id = ?`
	args := []any{uid}
	if f.Status != "" && f.Status != "all" {
		switch f.Status {
		case "open", "outstanding":
			where += ` AND i.status IN ('sent','viewed','partial','overdue')`
		case "overdue":
			where += ` AND i.status IN ('sent','viewed','partial','overdue') AND i.due_date < ?`
			args = append(args, Today())
		default:
			where += ` AND i.status = ?`
			args = append(args, f.Status)
		}
	}
	if f.ClientID > 0 {
		where += ` AND i.client_id = ?`
		args = append(args, f.ClientID)
	}
	if f.Search = strings.TrimSpace(f.Search); f.Search != "" {
		where += ` AND (i.number LIKE ? OR c.name LIKE ? OR i.po_number LIKE ?)`
		like := "%" + f.Search + "%"
		args = append(args, like, like, like)
	}
	if f.From != "" {
		where += ` AND i.issue_date >= ?`
		args = append(args, f.From)
	}
	if f.To != "" {
		where += ` AND i.issue_date <= ?`
		args = append(args, f.To)
	}
	if f.IDs != nil {
		in, a := inIDs("i.id", f.IDs)
		where += in
		args = append(args, a...)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1)`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + invoiceCols + where + ` ORDER BY i.issue_date DESC, i.id DESC`
	if f.Limit > 0 {
		q += fmt.Sprintf(` LIMIT %d OFFSET %d`, f.Limit, f.Offset)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Invoice{}
	for rows.Next() {
		inv, err := scanInvoice(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *inv)
	}
	return out, total, rows.Err()
}

// GetInvoice loads an invoice with items and payments.
func (s *Store) GetInvoice(ctx context.Context, uid, id int64) (*Invoice, error) {
	inv, err := scanInvoice(s.DB.QueryRowContext(ctx, `SELECT `+invoiceCols+` FROM invoices i JOIN clients c ON c.id = i.client_id WHERE i.id = ? AND i.user_id = ?`, id, uid))
	if err != nil {
		return nil, err
	}
	return s.hydrateInvoice(ctx, inv)
}

// GetInvoiceByToken loads an invoice via its public token (any owner; UserID tells whose it is).
func (s *Store) GetInvoiceByToken(ctx context.Context, token string) (*Invoice, error) {
	inv, err := scanInvoice(s.DB.QueryRowContext(ctx, `SELECT `+invoiceCols+` FROM invoices i JOIN clients c ON c.id = i.client_id WHERE i.public_token = ?`, token))
	if err != nil {
		return nil, err
	}
	return s.hydrateInvoice(ctx, inv)
}

func (s *Store) hydrateInvoice(ctx context.Context, inv *Invoice) (*Invoice, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, invoice_id, position, description, unit, quantity, unit_price, tax_rate, discount, line_total FROM invoice_items WHERE invoice_id = ? ORDER BY position, id`, inv.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	inv.Items = []InvoiceItem{}
	for rows.Next() {
		var it InvoiceItem
		if err := rows.Scan(&it.ID, &it.InvoiceID, &it.Position, &it.Description, &it.Unit, &it.Quantity, &it.UnitPrice, &it.TaxRate, &it.Discount, &it.LineTotal); err != nil {
			return nil, err
		}
		inv.Items = append(inv.Items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	inv.Payments, err = s.ListPayments(ctx, inv.UserID, PaymentFilter{InvoiceID: inv.ID})
	if err != nil {
		return nil, err
	}
	inv.Attachments, err = s.ListAttachments(ctx, inv.UserID, inv.ID)
	return inv, err
}

// marshalDays stores the picked dates as a sorted JSON array.
func marshalDays(d []string) string {
	if len(d) == 0 {
		return "[]"
	}
	cp := append([]string{}, d...)
	sort.Strings(cp)
	b, _ := json.Marshal(cp)
	return string(b)
}

func marshalCF(m map[string]string) string {
	if m == nil {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// CreateInvoice inserts an invoice and its items.
func (s *Store) CreateInvoice(ctx context.Context, uid int64, inv *Invoice, after ...core.CommitHook) error {
	inv.UserID = uid
	if inv.PublicToken == "" {
		inv.PublicToken = RandomToken(16)
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO invoices (user_id, number, client_id, status, issue_date, due_date, currency, exchange_rate, billing_mode, period_start, period_end, po_number, discount_type, discount_value, subtotal, discount_total, tax_total, total, amount_paid, notes, terms, footer, template_id, recurring_id, public_token, sent_at, paid_at, custom_fields, worked_days)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			NullInt(uid), inv.Number, inv.ClientID, inv.Status, inv.IssueDate, inv.DueDate, inv.Currency, inv.ExchangeRate, inv.BillingMode, inv.PeriodStart, inv.PeriodEnd, inv.PONumber, inv.DiscountType, inv.DiscountValue, inv.Subtotal, inv.DiscountTotal, inv.TaxTotal, inv.Total, inv.AmountPaid, inv.Notes, inv.Terms, inv.Footer, inv.TemplateID, inv.RecurringID, inv.PublicToken, inv.SentAt, inv.PaidAt, marshalCF(inv.CustomFields), marshalDays(inv.WorkedDays))
		if err != nil {
			return err
		}
		inv.ID, _ = res.LastInsertId()
		if err := insertItems(ctx, tx, inv); err != nil {
			return err
		}
		for _, hook := range after {
			if hook != nil {
				if err := hook(tx); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func insertItems(ctx context.Context, tx *sql.Tx, inv *Invoice) error {
	for i := range inv.Items {
		it := &inv.Items[i]
		it.InvoiceID = inv.ID
		it.Position = i
		res, err := tx.ExecContext(ctx, `INSERT INTO invoice_items (invoice_id, position, description, unit, quantity, unit_price, tax_rate, discount, line_total) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			inv.ID, i, it.Description, it.Unit, it.Quantity, it.UnitPrice, it.TaxRate, it.Discount, it.LineTotal)
		if err != nil {
			return err
		}
		it.ID, _ = res.LastInsertId()
	}
	return nil
}

// UpdateInvoice replaces an invoice and its items.
func (s *Store) UpdateInvoice(ctx context.Context, uid int64, inv *Invoice) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE invoices SET number=?, client_id=?, status=?, issue_date=?, due_date=?, currency=?, exchange_rate=?, billing_mode=?, period_start=?, period_end=?, po_number=?, discount_type=?, discount_value=?, subtotal=?, discount_total=?, tax_total=?, total=?, amount_paid=?, notes=?, terms=?, footer=?, template_id=?, sent_at=?, viewed_at=?, paid_at=?, custom_fields=?, worked_days=?, updated_at=? WHERE id=? AND user_id=?`,
			inv.Number, inv.ClientID, inv.Status, inv.IssueDate, inv.DueDate, inv.Currency, inv.ExchangeRate, inv.BillingMode, inv.PeriodStart, inv.PeriodEnd, inv.PONumber, inv.DiscountType, inv.DiscountValue, inv.Subtotal, inv.DiscountTotal, inv.TaxTotal, inv.Total, inv.AmountPaid, inv.Notes, inv.Terms, inv.Footer, inv.TemplateID, inv.SentAt, inv.ViewedAt, inv.PaidAt, marshalCF(inv.CustomFields), marshalDays(inv.WorkedDays), Now(), inv.ID, uid)
		if err := notFoundIfNone(res, err); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM invoice_items WHERE invoice_id = ?`, inv.ID); err != nil {
			return err
		}
		return insertItems(ctx, tx, inv)
	})
}

// UpdateInvoiceStatus sets status and timestamps.
func (s *Store) UpdateInvoiceStatus(ctx context.Context, uid, id int64, status string, sentAt, viewedAt, paidAt *string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE invoices SET status=?, sent_at=COALESCE(?, sent_at), viewed_at=COALESCE(?, viewed_at), paid_at=COALESCE(?, paid_at), updated_at=? WHERE id=? AND user_id=?`, status, sentAt, viewedAt, paidAt, Now(), id, uid)
	return notFoundIfNone(res, err)
}

// DeleteInvoice removes an invoice (and unlinks time entries).
func (s *Store) DeleteInvoice(ctx context.Context, uid, id int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM invoices WHERE id = ? AND user_id = ?`, id, uid).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `UPDATE time_entries SET invoice_id = NULL WHERE invoice_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE expenses SET invoice_id = NULL WHERE invoice_id = ?`, id); err != nil {
			return err
		}
		// A quote this invoice was made from goes back to accepted, so it can be invoiced again.
		if _, err := tx.ExecContext(ctx, `UPDATE quotes SET status = 'accepted', invoice_id = NULL, updated_at = ? WHERE invoice_id = ? AND user_id = ?`, Now(), id, uid); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM invoices WHERE id = ? AND user_id = ?`, id, uid)
		return err
	})
}

// RecalcAmountPaid recomputes amount_paid from payments and updates status.
func (s *Store) RecalcAmountPaid(ctx context.Context, uid, id int64) (*Invoice, error) {
	err := s.Tx(ctx, func(tx *sql.Tx) error { _, err := recalcAmountPaid(ctx, tx, uid, id); return err })
	if err != nil {
		return nil, err
	}
	return s.GetInvoice(ctx, uid, id)
}

// InvoiceSnapshot reads the event fields using the caller's transaction.
func InvoiceSnapshot(ctx context.Context, tx *sql.Tx, uid, id int64) (*Invoice, error) {
	return scanInvoice(tx.QueryRowContext(ctx, `SELECT `+invoiceCols+` FROM invoices i JOIN clients c ON c.id=i.client_id WHERE i.id=? AND i.user_id=?`, id, uid))
}
func recalcAmountPaid(ctx context.Context, tx *sql.Tx, uid, id int64) (*Invoice, error) {
	inv, err := InvoiceSnapshot(ctx, tx, uid, id)
	if err != nil {
		return nil, err
	}
	var paid float64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(applied_amount), 0) FROM payments WHERE invoice_id = ?`, id).Scan(&paid); err != nil {
		return nil, err
	}
	inv.AmountPaid = paid
	status := inv.Status
	var paidAt *string
	switch {
	case inv.Status == StatusCancelled || inv.Status == StatusDraft:
		// leave as is
	case paid >= inv.Total-0.005 && inv.Total > 0:
		status = StatusPaid
		now := Now()
		paidAt = &now
	case paid > 0:
		status = StatusPartial
		if inv.DueDate < Today() {
			status = StatusOverdue
		}
	default:
		if inv.Status == StatusPaid || inv.Status == StatusPartial {
			status = StatusSent
		}
		if status == StatusOverdue && inv.DueDate >= Today() { // due date moved out again
			status = StatusSent
			if inv.ViewedAt != nil {
				status = StatusViewed
			}
		}
		if inv.DueDate < Today() && status != StatusDraft {
			status = StatusOverdue
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE invoices SET amount_paid = ?, status = ?, paid_at = ?, updated_at = ? WHERE id = ? AND user_id = ?`, paid, status, paidAt, Now(), id, uid); err != nil {
		return nil, err
	}
	return InvoiceSnapshot(ctx, tx, uid, id)
}

// MarkOverdue flips open invoices past their due date to overdue. Returns ids changed.
func (s *Store) MarkOverdue(ctx context.Context, uid int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM invoices WHERE user_id = ? AND status IN ('sent','viewed','partial') AND due_date < ?`, uid, Today())
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if _, err := s.DB.ExecContext(ctx, `UPDATE invoices SET status = 'overdue', updated_at = ? WHERE id = ? AND user_id = ?`, Now(), id, uid); err != nil {
			return ids, err
		}
	}
	return ids, nil
}

// FollowDefaultText moves the user's drafts that still carry the old default
// notes/terms/footer onto the new default, so a Settings edit reaches drafts
// that were created before it. Drafts with their own text are left alone.
func (s *Store) FollowDefaultText(ctx context.Context, uid int64, column, prev, next string) (int64, error) {
	switch column {
	case "notes", "terms", "footer":
	default:
		return 0, fmt.Errorf("unknown text column %q", column)
	}
	if strings.TrimSpace(prev) == "" || prev == next {
		return 0, nil // empty drafts already follow the default when rendered
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE invoices SET `+column+` = ?, updated_at = ? WHERE user_id = ? AND status = 'draft' AND trim(`+column+`) = ?`,
		next, Now(), uid, strings.TrimSpace(prev))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// NumberExists checks whether one of the user's invoices (any client) already uses a number
// (used by auto-numbering; each user has their own sequence).
func (s *Store) NumberExists(ctx context.Context, uid int64, number string, excludeID int64) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM invoices WHERE user_id = ? AND number = ? AND id != ?`, uid, number, excludeID).Scan(&n)
	return n > 0, err
}

// NumberUsage reports who uses a number: the same client (a hard conflict) or other clients (a warning).
func (s *Store) NumberUsage(ctx context.Context, uid int64, number string, clientID, excludeID int64) (sameClient bool, others []string, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT i.client_id, c.name FROM invoices i JOIN clients c ON c.id = i.client_id WHERE i.user_id = ? AND i.number = ? AND i.id != ?`, uid, number, excludeID)
	if err != nil {
		return false, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int64
		var name string
		if err := rows.Scan(&cid, &name); err != nil {
			return false, nil, err
		}
		if cid == clientID {
			sameClient = true
		} else {
			others = append(others, name)
		}
	}
	return sameClient, others, rows.Err()
}

// LinkTimeEntries attaches the user's time entries to one of the user's invoices; ids of
// other people's entries are ignored.
func (s *Store) LinkTimeEntries(ctx context.Context, uid, invoiceID int64, entryIDs []int64) error {
	if !s.ownsInvoice(ctx, uid, invoiceID) {
		return ErrNotFound
	}
	for _, id := range entryIDs {
		if _, err := s.DB.ExecContext(ctx, `UPDATE time_entries SET invoice_id = ? WHERE id = ? AND user_id = ?`, invoiceID, id, uid); err != nil {
			return err
		}
	}
	return nil
}

// LinkExpenses attaches the user's expenses to one of the user's invoices.
func (s *Store) LinkExpenses(ctx context.Context, uid, invoiceID int64, ids []int64) error {
	if !s.ownsInvoice(ctx, uid, invoiceID) {
		return ErrNotFound
	}
	for _, id := range ids {
		if _, err := s.DB.ExecContext(ctx, `UPDATE expenses SET invoice_id = ? WHERE id = ? AND user_id = ?`, invoiceID, id, uid); err != nil {
			return err
		}
	}
	return nil
}

// InvoicesDueForReminder returns overdue invoices whose days-overdue matches one of `days`.
func (s *Store) InvoicesDueForReminder(ctx context.Context, uid int64, days []int) ([]Invoice, error) {
	if len(days) == 0 {
		return nil, nil
	}
	q := `SELECT ` + invoiceCols + ` FROM invoices i JOIN clients c ON c.id = i.client_id WHERE i.user_id = ? AND i.status IN ('sent','viewed','partial','overdue') AND (`
	args := []any{uid}
	for idx, d := range days {
		if idx > 0 {
			q += ` OR `
		}
		q += `i.due_date = date(?, ?)`
		args = append(args, Today(), fmt.Sprintf("-%d days", d))
	}
	q += `)`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Invoice
	for rows.Next() {
		inv, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *inv)
	}
	return out, rows.Err()
}

// InvoicesForPeriod returns a client's invoices whose service period starts inside
// [from, to], or (when no period is recorded) whose issue date falls inside it.
func (s *Store) InvoicesForPeriod(ctx context.Context, uid, clientID int64, from, to string) ([]Invoice, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+invoiceCols+` FROM invoices i JOIN clients c ON c.id = i.client_id
		WHERE i.user_id = ? AND i.client_id = ? AND ((i.period_start IS NOT NULL AND i.period_start >= ? AND i.period_start <= ?)
		   OR (i.period_start IS NULL AND i.issue_date >= ? AND i.issue_date <= ?))
		ORDER BY i.issue_date DESC, i.id DESC`, uid, clientID, from, to, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invoice{}
	for rows.Next() {
		inv, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *inv)
	}
	return out, rows.Err()
}

// LatestCustomFields returns, per custom field key, the most recent non-empty
// value used on one of the client's invoices (newest issue date first).
func (s *Store) LatestCustomFields(ctx context.Context, uid, clientID int64, excludeDrafts bool) (map[string]string, error) {
	q := `SELECT custom_fields FROM invoices WHERE user_id = ? AND client_id = ? AND custom_fields <> '{}'`
	if excludeDrafts {
		q += ` AND status NOT IN ('draft','cancelled')`
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY issue_date DESC, id DESC LIMIT 50`, uid, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		m := map[string]string{}
		_ = json.Unmarshal([]byte(raw), &m)
		for k, v := range m {
			if _, seen := out[k]; !seen && strings.TrimSpace(v) != "" {
				out[k] = v
			}
		}
	}
	return out, rows.Err()
}

// ownsInvoice reports whether the invoice exists and belongs to uid.
func (s *Store) ownsInvoice(ctx context.Context, uid, id int64) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM invoices WHERE id = ? AND user_id = ?`, id, uid).Scan(&n)
	return n > 0
}

// OwnsInvoice is the exported form, for handlers validating references in request bodies.
func (s *Store) OwnsInvoice(ctx context.Context, uid, id int64) bool {
	return s.ownsInvoice(ctx, uid, id)
}
