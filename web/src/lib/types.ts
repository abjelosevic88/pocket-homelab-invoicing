export interface User { id: number; email: string; name: string; role: string; created_at: string }
export interface Currency { code: string; name: string; symbol: string; decimals: number; enabled: boolean }
export interface ExchangeRate { base: string; quote: string; rate: number; source: string; fetched_at: string }
export interface TaxRate { id: number; name: string; rate: number; is_default: boolean }
export interface Client {
  id: number; name: string; contact_name: string; email: string; phone: string; address1: string; address2: string; city: string; state: string; postal_code: string; country: string; tax_id: string; registration_no: string; website: string;
  currency: string; billing_mode: string; default_rate: number; payment_terms_days: number; payment_method?: string; template_id: number | null; email_subject: string; email_body: string; email_cc: string; documents_correspondent: string; notes: string; archived: boolean; created_at: string; updated_at: string;
  invoice_count?: number; outstanding: number; total_billed: number;
}
export interface Product { id: number; name: string; description: string; unit: string; unit_price: number; currency: string; tax_rate: number; archived: boolean }
export interface TemplateOptions { hide_rate: boolean; hide_unit: boolean; show_quantity_total: boolean; signature_label: string; hide_logo: boolean }
export interface InvoiceTemplate { id: number; name: string; layout: string; accent_color: string; labels: Record<string, string>; options: TemplateOptions; html: string; is_default: boolean; kind: 'design' | 'docx'; docx_path: string; docx_name: string }
/** A local record filed in Pocket Documents; documents_id 0 = the last attempt failed (error says why). */
export interface DocsLink { kind: string; ref_id: number; documents_id: number; title: string; error?: string; url?: string; created_at: string; updated_at: string }
export interface Attachment { id: number; invoice_id: number; filename: string; content_type: string; size: number; created_at: string; pocket_documents?: DocsLink }
export interface Document { id: number; title: string; category: string; client_id: number | null; client_name: string; doc_date: string; expires_at: string; notes: string; filename: string; content_type: string; size: number; created_at: string; updated_at: string; pocket_documents?: DocsLink }
export interface PocketDoc { id: number; title: string; created: string; added: string; modified: string; correspondent: string; correspondent_id: number; document_type: string; tags: string[]; original_file_name: string; asn: number | null; page_count: number; status: string; url: string }
export interface DocsEntry { id: number; name: string }
export interface DocsStatus { configured: boolean; mode?: ConnMode; via?: string; detail?: string; ok?: boolean; error?: string; document_count?: number; url?: string; archive_mode?: string }
export interface DocsPage { count: number; page: number; pages: number; results: PocketDoc[]; linked: Record<number, DocsLink>; url?: string; correspondent?: string; correspondent_id?: number }
export interface CustomFieldDef { key: string; label: string; show_on_pdf: boolean; fill?: '' | 'copy' | 'increment' }
export interface InvoiceItem { id?: number; description: string; unit: string; quantity: number; unit_price: number; tax_rate: number; discount: number; line_total?: number }
export interface Payment { id: number; invoice_id: number; invoice_number?: string; client_name?: string; date: string; amount: number; currency: string; exchange_rate: number; applied_amount: number; method: string; reference: string; notes: string; created_at: string }
export interface Invoice {
  id: number; number: string; client_id: number; client_name: string; status: string; issue_date: string; due_date: string; currency: string; exchange_rate: number; billing_mode: string;
  period_start: string | null; period_end: string | null; po_number: string; discount_type: string; discount_value: number; subtotal: number; discount_total: number; tax_total: number; total: number; amount_paid: number; balance: number;
  worked_days: string[];
  notes: string; terms: string; footer: string; template_id: number | null; recurring_id: number | null; public_token: string; sent_at: string | null; viewed_at: string | null; paid_at: string | null; created_at: string; updated_at: string;
  custom_fields: Record<string, string>;
  items?: InvoiceItem[]; payments?: Payment[]; attachments?: Attachment[]; pocket_documents?: DocsLink;
  from_quote?: { id: number; number: string };
}
export type QuoteStatus = 'draft' | 'sent' | 'viewed' | 'accepted' | 'declined' | 'expired' | 'invoiced'
export interface Quote {
  id: number; number: string; client_id: number; client_name: string; status: QuoteStatus; issue_date: string; valid_until: string; currency: string; billing_mode: string; po_number: string;
  discount_type: string; discount_value: number; subtotal: number; discount_total: number; tax_total: number; total: number; notes: string; terms: string; footer: string; template_id: number | null;
  public_token: string; revision: number; sent_at: string | null; viewed_at: string | null; accepted_at: string | null; accepted_name: string; accepted_ip: string; declined_at: string | null; decline_reason: string;
  invoice_id: number | null; invoice_number: string; created_at: string; updated_at: string; items?: InvoiceItem[];
}
export interface Holiday { date: string; name: string; yearly: boolean }
export interface WorkingDays { from: string; to: string; working_days: number; week_days: number; holidays: { date: string; name: string; weekday: string }[]; all_holidays: { date: string; name: string; weekday: string }[]; hours_per_day: number; working_hours: number; work_week: string }
export interface RecurringItem { description: string; unit: string; quantity: number; unit_price: number; tax_rate: number; discount: number }
export interface Recurring {
  id: number; name: string; client_id: number; client_name: string; status: string; frequency: string; interval: number; start_date: string; end_date: string | null; next_run: string; last_run: string | null; occurrences: number; max_occurrences: number; due_days: number; currency: string; billing_mode: string; items: RecurringItem[]; discount_type: string; discount_value: number; notes: string; terms: string; auto_send: boolean; template_id: number | null; quantity_mode: string; period_mode: string; discount_once: boolean; draft_ahead: boolean;
}
export interface TimeEntry { id: number; client_id: number; client_name: string; project: string; description: string; started_at: string; ended_at: string | null; duration_minutes: number; billable: boolean; rate: number | null; invoice_id: number | null; source?: string; external_id?: string
  /** running timer only: it runs in Pocket Time (time_id = its id there); ours = for a client here; started_in = the app it was started in */
  shared?: boolean; time_id?: number; ours?: boolean; started_in?: string }
export interface Expense { id: number; client_id: number | null; client_name: string; date: string; category: string; description: string; amount: number; currency: string; exchange_rate: number; billable: boolean; invoice_id: number | null }
export interface Webhook { id: number; url: string; events: string; secret: string; enabled: boolean }
export interface APIToken { id: number; name: string; prefix: string; last_used_at: string | null; created_at: string }
export interface Activity { id: number; entity_type: string; entity_id: number; action: string; message: string; created_at: string }
export interface Settings {
  company_name: string; brand_name: string; company_email: string; company_phone: string; company_website: string; address1: string; address2: string; city: string; state: string; postal_code: string; country: string; tax_id: string; vat_id: string; issue_place: string; default_payment_method: string; logo_path: string;
  base_currency: string; exchange_rate_provider: string; locale: string; date_format: string; timezone: string; invoice_number_format: string; invoice_next_seq: number; invoice_seq_reset_yearly: boolean; invoice_seq_year: number; default_due_days: number;
  quote_number_format: string; quote_next_seq: number; quote_seq_year: number; quote_valid_days: number; quote_terms: string; quote_email_subject: string; quote_email_body: string; default_notes: string; default_terms: string; default_footer: string; default_billing_mode: string;
  default_hourly_rate: number; default_daily_rate: number; default_monthly_rate: number; default_tax_rate: number; hours_per_day: number; time_rounding_minutes: number; show_tax_column: boolean; always_show_tax: boolean; payment_details: string;
  payment_details_by_currency: Record<string, string> | null; number_format: string; custom_fields: CustomFieldDef[] | null; show_base_total: boolean; base_total_note: string; email_attachment_mode: string;
  income_tax_rate: number; income_tax_basis: string; income_tax_by_payment_date: boolean; income_tax_min_yearly: number; income_tax_deduction: number; contributions_monthly: number; income_tax_label: string;
  work_week: string; holidays: Holiday[] | null;
  smtp_host: string; smtp_port: number; smtp_user: string; smtp_password: string; smtp_password_set?: boolean; smtp_from: string; smtp_from_name: string; smtp_tls: string; smtp_bcc: string; email_subject: string; email_body: string; reminder_days: string; reminders_enabled: boolean; setup_complete: boolean;
  documents_url: string; documents_public_url: string; documents_token: string; documents_token_set?: boolean; documents_clear_token?: boolean; documents_tags: string; documents_invoice_type: string; documents_create_correspondents: boolean; documents_archive_invoices: string; documents_category_as_type: boolean;
  documents_mode: ConnMode; documents_via?: string; documents_detail?: string; core_configured?: boolean; core_registered?: boolean;
  time_mode: ConnMode; time_url: string; time_token: string; time_token_set?: boolean; time_clear_token?: boolean; time_via?: string; time_detail?: string;
  sign_mode: ConnMode; sign_url: string; sign_token: string; sign_token_set?: boolean; sign_clear_token?: boolean; sign_via?: string; sign_detail?: string;
}
export type ConnMode = 'core' | 'direct' | 'off'
export interface DashboardStats { outstanding: number; outstanding_count: number; overdue: number; overdue_count: number; paid_this_month: number; paid_this_year: number; invoiced_this_year: number; draft_count: number; unbilled_minutes: number; unbilled_expenses: number; active_clients: number }
export interface MonthlyRevenue { month: string; invoiced: number; paid: number; expenses: number; count: number }
export interface YearRevenue { year: string; invoiced: number; paid: number; expenses: number; count: number }
export interface Lifetime { paid_total: number; invoiced_total: number; invoice_count: number; paid_count: number; first_invoice: string; paid_by_currency: Record<string, number>; months_active: number }
export interface ClientRevenue { client_id: number; client_name: string; currency: string; invoiced: number; paid: number; outstanding: number; count: number }

export interface MonthEndRow {
  client_id: number; client_name: string; client_email: string; currency: string; billing_mode: string; recurring_id: number | null; recurring_name: string; template_id: number | null;
  include: boolean; items: InvoiceItem[]; quantity_source: string; unbilled_minutes: number; time_entry_ids: number[]; existing: Invoice[];
  custom_fields: Record<string, string>; custom_fields_last: Record<string, string>; due_date: string; notes: string; terms: string; discount_type: string; discount_value: number; hint: string
}
export interface MonthEndPlan {
  month: string; month_label: string; period_start: string; period_end: string; issue_date: string; hours_per_day: number; smtp_configured: boolean;
  calendar: { from: string; to: string; working_days: number; week_days: number; holidays: { date: string; name: string; weekday: string }[] };
  all_holidays: { date: string; name: string; weekday: string }[]; work_week: string;
  custom_fields: CustomFieldDef[]; rows: MonthEndRow[]; invoices: Invoice[]
}
