-- draft_ahead = 1: keep the next cycle's draft invoice pre-created (one billing cycle
-- ahead of today) so it can be reviewed and edited before its run date.
-- Ignored (and defaulted off) when auto_send = 1.
ALTER TABLE recurring_invoices ADD COLUMN draft_ahead INTEGER NOT NULL DEFAULT 1;
UPDATE recurring_invoices SET draft_ahead = 0 WHERE auto_send = 1;
