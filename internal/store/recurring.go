package store

import (
	"context"
	"encoding/json"
)

const recurringCols = `r.id, r.name, r.client_id, c.name, r.status, r.frequency, r.interval, r.start_date, r.end_date, r.next_run, r.last_run, r.occurrences, r.max_occurrences, r.due_days, r.currency, r.billing_mode, r.items, r.discount_type, r.discount_value, r.notes, r.terms, r.auto_send, r.template_id, r.quantity_mode, r.period_mode, r.discount_once, r.draft_ahead, r.created_at, r.updated_at`

func scanRecurring(row interface{ Scan(...any) error }) (*RecurringInvoice, error) {
	var r RecurringInvoice
	var items string
	if err := row.Scan(&r.ID, &r.Name, &r.ClientID, &r.ClientName, &r.Status, &r.Frequency, &r.Interval, &r.StartDate, &r.EndDate, &r.NextRun, &r.LastRun, &r.Occurrences, &r.MaxOccurrences, &r.DueDays, &r.Currency, &r.BillingMode, &items, &r.DiscountType, &r.DiscountValue, &r.Notes, &r.Terms, &r.AutoSend, &r.TemplateID, &r.QuantityMode, &r.PeriodMode, &r.DiscountOnce, &r.DraftAhead, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	r.Items = []RecurringItem{}
	_ = json.Unmarshal([]byte(items), &r.Items)
	return &r, nil
}

// ListRecurring lists recurring profiles.
func (s *Store) ListRecurring(ctx context.Context, uid int64) ([]RecurringInvoice, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+recurringCols+` FROM recurring_invoices r JOIN clients c ON c.id = r.client_id WHERE r.user_id = ? ORDER BY r.status, r.next_run`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecurringInvoice{}
	for rows.Next() {
		r, err := scanRecurring(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// DueRecurring returns active profiles whose next_run <= today.
func (s *Store) DueRecurring(ctx context.Context, uid int64) ([]RecurringInvoice, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+recurringCols+` FROM recurring_invoices r JOIN clients c ON c.id = r.client_id WHERE r.user_id = ? AND r.status = 'active' AND r.next_run <= ? ORDER BY r.next_run`, uid, Today())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecurringInvoice
	for rows.Next() {
		r, err := scanRecurring(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// DraftAheadRecurring returns active non-auto-send profiles with draft_ahead enabled.
func (s *Store) DraftAheadRecurring(ctx context.Context, uid int64) ([]RecurringInvoice, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+recurringCols+` FROM recurring_invoices r JOIN clients c ON c.id = r.client_id WHERE r.user_id = ? AND r.status = 'active' AND r.draft_ahead = 1 AND r.auto_send = 0 ORDER BY r.next_run`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecurringInvoice
	for rows.Next() {
		r, err := scanRecurring(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// HasRecurringDraft reports whether a recurring profile already has an unsent draft invoice.
func (s *Store) HasRecurringDraft(ctx context.Context, uid, recurringID int64) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM invoices WHERE user_id = ? AND recurring_id = ? AND status = 'draft'`, uid, recurringID).Scan(&n)
	return n > 0, err
}

// GetRecurring returns one profile.
func (s *Store) GetRecurring(ctx context.Context, uid, id int64) (*RecurringInvoice, error) {
	return scanRecurring(s.DB.QueryRowContext(ctx, `SELECT `+recurringCols+` FROM recurring_invoices r JOIN clients c ON c.id = r.client_id WHERE r.id = ? AND r.user_id = ?`, id, uid))
}

// SaveRecurring creates or updates a profile.
func (s *Store) SaveRecurring(ctx context.Context, uid int64, r *RecurringInvoice) error {
	items, _ := json.Marshal(r.Items)
	if r.ID == 0 {
		res, err := s.DB.ExecContext(ctx, `INSERT INTO recurring_invoices (user_id, name, client_id, status, frequency, interval, start_date, end_date, next_run, last_run, occurrences, max_occurrences, due_days, currency, billing_mode, items, discount_type, discount_value, notes, terms, auto_send, template_id, quantity_mode, period_mode, discount_once, draft_ahead)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			NullInt(uid), r.Name, r.ClientID, r.Status, r.Frequency, r.Interval, r.StartDate, r.EndDate, r.NextRun, r.LastRun, r.Occurrences, r.MaxOccurrences, r.DueDays, r.Currency, r.BillingMode, string(items), r.DiscountType, r.DiscountValue, r.Notes, r.Terms, r.AutoSend, r.TemplateID, r.QuantityMode, r.PeriodMode, r.DiscountOnce, r.DraftAhead)
		if err != nil {
			return err
		}
		r.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE recurring_invoices SET name=?, client_id=?, status=?, frequency=?, interval=?, start_date=?, end_date=?, next_run=?, last_run=?, occurrences=?, max_occurrences=?, due_days=?, currency=?, billing_mode=?, items=?, discount_type=?, discount_value=?, notes=?, terms=?, auto_send=?, template_id=?, quantity_mode=?, period_mode=?, discount_once=?, draft_ahead=?, updated_at=? WHERE id=? AND user_id=?`,
		r.Name, r.ClientID, r.Status, r.Frequency, r.Interval, r.StartDate, r.EndDate, r.NextRun, r.LastRun, r.Occurrences, r.MaxOccurrences, r.DueDays, r.Currency, r.BillingMode, string(items), r.DiscountType, r.DiscountValue, r.Notes, r.Terms, r.AutoSend, r.TemplateID, r.QuantityMode, r.PeriodMode, r.DiscountOnce, r.DraftAhead, Now(), r.ID, uid)
	return notFoundIfNone(res, err)
}

// DeleteRecurring removes a profile (generated invoices are kept).
func (s *Store) DeleteRecurring(ctx context.Context, uid, id int64) error {
	if _, err := s.GetRecurring(ctx, uid, id); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE invoices SET recurring_id = NULL WHERE recurring_id = ? AND user_id = ?`, id, uid); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM recurring_invoices WHERE id = ? AND user_id = ?`, id, uid)
	return err
}
