# Changelog

All notable changes to this project are documented here. Format follows [Keep a Changelog](https://keepachangelog.com/) and the project uses [Semantic Versioning](https://semver.org/).

## [0.19.0] - 2026-12-29

### Added
- **Draft ahead on recurring profiles** (*Keep next draft ready*, on by default for non-auto-send profiles): keeps the next cycle's invoice pre-created as an editable draft dated `next_run` (one billing cycle ahead of today) so you can adjust days, discounts, notes or fiscal numbers before it is due. Never creates a second draft while one is still open, skips profiles with *Auto-send* enabled, and automatically prepares the following cycle once the current draft is sent or marked paid. Field `draft_ahead` on recurring profiles.

### Migration
- `0020_recurring_draft_ahead`: `recurring_invoices.draft_ahead`, default `1` (set to `0` on profiles with `auto_send = 1`).

## [0.18.0] - 2026-12-01

### Added
- Only what changed: `GET /api/v1/pocket/changes` (Pocket Core change feed, `sdk/changes.go`) sends what changed in your export since the last cursor, deletions included, or everything with `?full=1`, so Pocket Insights no longer has to take the whole export every night. Kinds `client`, `invoice` (with its items, payments and attachments), `payment` and `time_entry`, each exactly as `export.json` writes it (the same code). SQLite triggers journal every change of clients, invoices, invoice lines, payments, attachments and time entries in the same transaction, including the names, totals and amounts shown elsewhere (a client renamed changes its invoices, payments and time; a payment changes its invoice's amount paid and its client's outstanding). Only your own records; the meta carry the version and the base currency, no other setting. Same link scope as the export (`move:export`), nothing else reaches it. The triggers are put back at every start after the migrations, and a migration that rebuilds a table takes them out first (a trigger naming the table would make the rebuild fail).

## [0.17.0] - 2026-11-27

### Added
- Pocket Search, Pocket Day and Pocket Hub find Invoicing on their own (Pocket Core 0.49 capabilities, category `Work`). Search finds your invoices and quotes by number, client, line or notes, and your clients by name (`!invoice`, `!invoices`, `!quote`). Day lists the invoices issued, the payments received, the invoices that fell due and the quotes sent or accepted that day; only payments carry an amount, so the day's total is the money that came in. Hub shows late invoices first, then those due in the next two weeks, with this month's invoiced, received and outstanding totals from the dashboard. New link scopes `pocket:search`, `pocket:day`, `pocket:widget`, each opening only its one read-only route (`GET /api/v1/pocket/search`, `/api/v1/pocket/day/{date}`, `/api/v1/pocket/widget`). Quotes are now readable through `pocket:search` and `pocket:day` only; no other link reaches them.

## [0.16.0] - 2026-11-20

### Added
- Pocket Move can copy your invoicing out (link scope `move:export`: `GET /api/v1/pocket/portable` and your own `GET /api/v1/export.json`, nothing else). There is no import to bring it back in yet.

## [0.15.0] - 2026-11-15

### Added
- **Quotes**: write a quote like an invoice (client, lines, discount, tax, notes, terms, template) and send it. The client opens its link (`/q/<token>`, no account), reads it, downloads the PDF and clicks **Accept** (typed name, optional PO / reference, a tick box) or **Decline** (optional reason). Accepting starts a **draft invoice** with the quote's lines, client, currency, discount and PO — never sent on its own — and emails you that it was accepted (with your own SMTP settings). "Accepted? Make invoice" does the same when the client said yes by phone or email.
- Quotes have their own numbering (`Q-{YYYY}-{SEQ:4}`, resets yearly with invoices), a valid-until date (default 30 days, Settings → Invoicing → Quotes), their own email text (Settings → Email → Quote email; `{valid_until}` and `{link}` placeholders) and default terms.
- Statuses: draft → sent → viewed → accepted / declined / expired → invoiced. Editing a quote that was already sent makes a new revision (the link shows it); a declined or expired quote goes back to draft when revised. Accepted quotes are locked. The nightly scheduler expires open quotes past their date, and an expired quote can't be accepted.
- Every design and Word template prints a quote without changes: **QUOTE**, **Quote #** and **Valid until** replace the invoice words (new labels `quote`, `quote_number`, `valid_until`, `quote_total`), and there is no balance due, payment details or base-currency total. Word templates also get `is_quote`, `valid_until` and `document_type`.
- An invoice made from a quote links back to it; deleting that invoice puts the quote back to accepted. Quotes stay out of invoice lists, reports, payments and overdue marking, and other Pocket apps' links can't reach them.
- Webhook events `quote.created`, `quote.updated`, `quote.sent`, `quote.viewed`, `quote.accepted`, `quote.declined`, `quote.expired`, `quote.invoiced`, `quote.draft`, `quote.deleted`.
- Quotes in the sidebar, the New menu, the client menu and page, the command palette and the `Q` shortcut.

## [0.14.0] - 2026-11-07

### Added
- **Draft invoices from Pocket CRM** (Core link offer `invoices:write`, "Make draft invoices"): another Pocket app — Pocket CRM when a deal is won — may find or add a client (`GET /clients?q=`, `POST /clients`) and start an invoice (`POST /invoices`). It is always a draft for you to check and send: `status: sent` is ignored, no time or expenses are attached, and it can never send, change, pay or delete anything. The invoice's activity says "started as a draft by Pocket CRM". New links arrive off in Pocket Core → Links.

## [0.12.1] - 2026-10-30

### Fixed
- Pocket Time over a direct connection (a `ptm_` token): the timer start now says it comes from Pocket Invoicing (`app`, `source`), so Pocket Time keeps the client it is for and shows it as started here (Pocket Time 0.1.1).

## [0.12.0] - 2026-10-30

### Added
- **Pocket Time.** Settings → *Pocket Time* (Pocket Core | Off, Direct under Advanced): connected, the timer on *Time tracking* is your one timer in Pocket Time. Starting it here starts it there for the client; a timer started anywhere else (Pocket Time, Pocket Guitar…) shows here with *Stop*; stopping in either place stops both. Only one timer runs: starting another asks "Stop it and start this". Not connected, the timer works here on its own as before.
- **Worklog for Pocket Time** (Core link offers `worklog:read` "See your time entries" and `worklog:write` "Add time to bill"): Pocket Time shows the time kept here and adds time tracked there for a client as an unbilled entry, ready to invoice — rounded like the timer, with the project and rate the timer was started with. It may change or remove only what it added, never invoiced time. `GET/POST /worklog`, `GET /worklog/items`, `DELETE /worklog/{id}`.
- Time entries show a *Pocket Time* badge when they came from there.

### Changed
- Link tokens must be meant for Pocket Invoicing (Core's audience) to be accepted.

### Migration
- `0018_time_worklog`: `time_entries.source` (default `app`) and `external_id` (unique per person when set); table `shared_timers`.

## [0.11.0] - 2026-10-25

### Added
- **Next-invoice-only discount on recurring profiles** (*Next invoice only*, on by default): the discount is used by the next generated invoice — scheduler, *Run now* or the month-end wizard — and then removed from the profile. Untick it to take the discount off every invoice. The profile list shows "−€20 next invoice only" under the amount. Field `discount_once` on recurring profiles.

### Migration
- `0017_recurring_discount_once`: `recurring_invoices.discount_once`, default 1.

## [0.10.0] - 2026-10-25

### Added
- **Discount on recurring profiles.** The profile form has a *Discount* field (*None | Fixed amount | Percent*), e.g. a fixed 20 off every invoice. Generated invoices and the month-end wizard carry it (the wizard used to drop it), the PDF shows the usual *Discount* line, and the form shows subtotal, discount and total.

### Removed
- 0.9.0's *Days off* on working-days profiles (a fixed amount was wanted, not fewer days), including `POST /recurring/preview`.

### Migration
- `0015_recurring_days_off` (0.9.0) added `recurring_invoices.days_off`; `0016_drop_recurring_days_off` drops it again.

## [0.7.1] - 2026-10-21

### Added
- **Payment method default.** Settings → Invoicing → Defaults for new invoices → *Payment method* (default *bank transfer*), and a per-client *Payment method* on the client form (*Default* = the Settings one). Record payment pre-selects it, a payment posted without `method` gets it, and **Mark fully paid** records with it. Settings `default_payment_method`, clients `payment_method` (`""` = default).

### Fixed
- **Mark fully paid** recorded its payment as *other*; it now uses the client's or the default payment method.

### Migration
- `0014_client_payment_method`: `clients.payment_method`, empty for existing clients.

## [0.7.0] - 2026-10-20

### Changed
- **Pocket Documents replaces Paperless-ngx.** Issued invoices (the PDF and/or the uploaded files) and company documents are filed in the person's own [Pocket Documents](https://github.com/abjelosevic88/pocket-homelab-documents) under the client as correspondent, with the invoice type and tags, and the external id `invoicing:invoice:<id>` (`…:attachment:…`, `…:document:…`) so filing again links the existing document instead of making a copy (Documents answers `409 duplicate_of`). Uploads answer at once, so there is no "consuming…" state or task polling any more. The client page lists the client's documents in Pocket Documents (thumbnails through Invoicing, the browser never gets a token), Documents has a Pocket Documents tab (search, open, download, import into Company documents), and the client form picks or creates the correspondent. See [docs/pocket-documents.md](docs/pocket-documents.md).
- Settings → **Pocket Documents** (was Settings → Paperless): **Pocket Core | Direct | Off** per person. Through Pocket Core it is an app link: the manifest now declares `uses: [{app: documents, scopes: [documents:read, documents:write]}]` and Invoicing acts as the person with a short-lived link token (`ActAs`) on every use; Direct is a URL (optional with Core or `DOCUMENTS_URL`) and the person's own `pd_` API token. The mode in effect is reported to Core as target `documents`. The manifest no longer lists the Paperless service (`services` is empty).
- API: `/api/v1/paperless/…` is now `/api/v1/pocket-documents/…` (`status`, `documents` with `?client_id=` for a client's documents, `documents/{pid}/file|thumb|import`, `correspondents`, `correspondents/sync`, `links/{id}`); `POST /invoices/{id}/paperless`, `/attachments/{aid}/paperless`, `/documents/{id}/paperless` are now `…/pocket-documents`; `POST /settings/test-paperless` is `/settings/test-documents`; records carry `pocket_documents: {documents_id, url, error?}` instead of `paperless`; settings `paperless_*` are `documents_*`; clients have `documents_correspondent` (a name) instead of `paperless_correspondent_id` / `paperless_correspondent`; the company document upload field is `pocket_documents=1`.

### Migration
- `0013_pocket_documents`: new `documents_links` table; each client's Paperless correspondent carries over **by name** to `documents_correspondent` (ids in Pocket Documents differ; it is looked up by name when needed); the archiving preferences (tags, invoice type, automatic filing, correspondent toggles) carry over to the `documents_*` settings. The Paperless URL, token and mode do not. `paperless_links` and the `paperless_correspondent*` columns stay for history.
- The scheduler links records filed in Paperless to the same document in Pocket Documents (its Paperless import keeps `paperless:<id>` as external id); one that is missing shows as "Not filed".

### Removed
- Paperless-ngx support, the `PAPERLESS_URL` / `PAPERLESS_TOKEN` environment variables (ignored; a warning is logged at startup while they are set). New: `DOCUMENTS_URL`, the default address for direct connections.

## [0.6.0] - 2026-10-20

### Added
- Settings → Business details: **VAT ID** next to the tax ID (e.g. PDV broj next to the JIB). Printed under the tax ID in the PDF header with the template label `vat_id` (default "VAT ID"), available to Word templates as `company.vat_id` and listed in the accountant package.
- Custom fields get an **Auto-fill** setting per field (Settings → Invoicing → Custom invoice fields): *No auto-fill* (default), *Copy previous* or *Increment previous* (`14/15ПП` → `15/16ПП`, `ELJA9MLH-ELJA9MLH-15` → `ELJA9MLH-ELJA9MLH-16`), taken from the client's latest sent or paid invoice. The invoice editor fills empty fields of new invoices and drafts and shows the previous value under each field; month-end and recurring drafts use the same values (not auto-sent ones). `GET /api/v1/invoices/next-custom-fields?client_id=` returns `last` and `next`.

- Clients: **Company reg. no.** (e.g. Luxembourg RCS B274410), printed under Bill to as "Reg. no. RCS B274410" (template label `registration_no`, no colon) and available to Word templates as `client.registration_no`.

- Settings → Company: **Place of issue** (e.g. Banja Luka), printed under the invoice date (label `issue_place`, Word: `issue_place`).
- Settings → Invoicing: **Always print the tax line** — the totals show "Tax 0% 0,00" when an invoice has no tax, for laws that require the VAT rate and amount on every invoice (BiH Zakon o PDV-u čl. 107).

### Changed
- Native PDF: the "INV-… · Page n" line is only printed when the invoice has more than one page, then as "Page 1 / 3".
- The client's tax number is now labelled **VAT ID** (template label `client_tax_id`) in the client form and under Bill to, separate from your own `tax_id` label, so a template that prints yours as "JIB" no longer prints the client's as "JIB" too.
- Counter suggestions now bump the last number of any value, not only `N`, `N/M` or `N/MПП`, so the month-end wizard also suggests the PFR number.
- Recurring profiles and the month-end wizard fall back to the default notes and terms in Settings when the profile has none of its own.

### Fixed
- Native PDF stays on one page when it can: text blocks only move to a new page when their title and first two lines do not fit (a fixed 20 mm reserve pushed the notes to page 2), and an invoice that still spills over by a little is re-rendered with tighter spacing (two steps) before a second page is accepted.
- The exchange rate in the sentence under the totals (and `exchange_rate` for Word templates, and the invoice page) is printed with every stored decimal: 1.95583 was shown as 1,9558, so the printed rate did not reproduce the BAM total.
- Native PDF: the signature line sits to the right of the last text block (notes/terms) instead of on its own row, so a full invoice keeps it on page 1.
- Card headers: when the title and its buttons do not fit on one line (e.g. Settings → Templates in a narrow column), the buttons wrap below the title instead of overlapping it.
- Tabs no longer show a vertical scrollbar (the active underline overflowed the strip) or a focus box after a click; tabs inside cards are a little tighter and the template editor tab is just "HTML", so all three fit.
- Settings → Invoicing reorganised: Numbering and Custom invoice fields stacked beside Defaults; one full-width "Text printed on invoices" card (sentence under the totals, notes, terms, footer, in PDF order); Working days & holidays full width (cards marked full width now really span both columns); a single sticky Save button that shows when there are unsaved changes.
- Changing the default Notes, Terms or Footer in Settings also updates drafts that still carry the previous default text; drafts with their own text and sent/paid invoices are untouched.
- Draft PDFs (and Word output) use the current default Notes, Terms and Footer from Settings when the draft's own field is empty, so Settings edits show up on open drafts without re-saving them. Sent and paid invoices keep their stored text.
- An overdue invoice whose due date is moved to today or later goes back to Sent (or Viewed) on save.
- Recurring profiles without their own due days use the client's current payment terms when the draft is created (they used to freeze the terms from when the profile was saved).
- Native PDF: the signature gets its own row below the last text block with room to sign by hand (as low as the footer allows, up to 30 mm under the text). When the page is too full for that, spacing is tightened (same steps as the one-page fit) before falling back to placing it beside the last block.
- Native PDF: the signature line only moves to a new page when it really does not fit (it reserved 4 mm too much, so one line of notes pushed it alone onto page 2).

## [0.5.0] - 2026-10-20

### Changed
- Core SDK v0.16.0. Paperless through Pocket Core reuses the person's credential for about a minute and rides out a Core restart; Test connection asks Core afresh.
- Settings → Paperless with a Pocket Core: **Pocket Core | Off**, Direct behind "Advanced: connect directly with a URL and key" (shown whenever it is the current mode, and normally without a Core).

### Added
- Connection modes on Core's map: every person's Paperless mode in effect is reported to Core (`service:paperless`) after registering, every 30 minutes and right after a switch or Disconnect.

## [0.2.1] - 2026-10-19

### Changed
- Every dropdown in the web UI (52 of them: client, currency, billing mode, template, tax, unit, filters, settings…) is now the searchable combobox used by Pocket Inventory: type to filter, arrow keys + Enter, hints shown in grey beside the label instead of crammed into parentheses. Line-item unit/tax pickers float above the scrolling items table so they are never clipped. Values, defaults and side effects are unchanged.

## [0.2.0] - 2026-10-19

### Changed
- Every person is their own business. Clients, invoices (with items, attachments, payments and the email log), recurring profiles, time entries, expenses, products, tax rates, templates (including Word files), company documents, webhooks, Paperless links and the activity log belong to exactly one account, and every query, report, CSV/JSON export, accountant package, search, month-end plan and public-link render is scoped to it. Another person's id answers 404, never 403.
- Settings are per person: company/sender profile, logo, invoice number format and sequence, defaults, custom fields, working-days calendar, income-tax settings, SMTP and email texts, reminders and Paperless credentials. The base currency, exchange-rate provider, enabled currencies and the rate table stay box-wide and only admins change them.
- Roles: the first account is the admin (box owner); accounts created later, including the ones auto-provisioned by Pocket Core / OIDC sign-in, Core device tokens, proxy or no-auth mode, are members. Admin-only: users, currencies and rates, system info, database backup, running the scheduler. Admins get no extra access to anyone's records.
- The scheduler runs per person (recurring invoices, overdue marking, reminders with that person's SMTP, Paperless follow-ups); webhooks only fire for the owner of the record; Core events carry `user_email`.
- `PAPERLESS_URL` / `PAPERLESS_TOKEN` environment defaults now only apply to the owner account.
- Invoice numbers stay unique per client (clients belong to one person, so no two people can collide) and each person has their own sequence.

### Migration
- `0011_per_user.sql` adds `user_id` to every content table (invoice items inherit through their invoice), backfills all existing rows to the owner (first admin), moves the personal settings into `user_settings` and demotes accounts that were admin only because they were auto-created (no local password).

## [0.1.1] – [0.1.2]

### Added
- Day calendar: in the month-end wizard and the invoice editor ("Days worked" card). Working days pre-selected, days toggle on/off, week numbers toggle a whole week; the selection drives the day (or hour) quantity. Picked dates are stored on the invoice (`worked_days`, migration 0010) and shown on the invoice page.
- Month-end wizard (sidebar → Month-end): proposes one invoice per client for a month from the recurring profile, tracked time or the working-days calendar, pre-fills counter-style custom fields (`14/15ПП` → `15/16ПП`), creates all drafts in one click and lists the month's invoices with upload / email / mark-sent actions. `GET|POST /api/v1/month-end`.
- Working-days calendar (Settings → Invoicing): configurable work week, yearly holidays and one-off days off, presets for Republika Srpska, Federation of BiH and Orthodox Easter, monthly preview. `GET /api/v1/calendar/working-days`, `/calendar/presets`.
- Recurring profiles: "Quantity: working days of the period" (days, or days × hours per day) and "Service period: previous period (in arrears)" so a run on the 1st bills the month that just ended.
- Accountant package: `GET /api/v1/reports/accountant-package.zip?year=` and a card under Reports → Income tax. One ZIP with every invoice PDF, uploaded originals, `invoices.csv` (with base-currency totals, custom fields and the exchange-rate sentence), `payments.csv`, `expenses.csv`, `exchange-rates.csv`, `income-tax.csv` and `SUMMARY.md`.
- `docs/homelab-integration.md`: backup (restic/Backrest, consistent SQLite snapshots), Uptime Kuma, Prometheus and Homepage customapi recipes.

### Fixed
- Exchange rates stored against a previous base currency (for example EUR-based ECB rows from before switching to BAM) lingered invisibly and could feed wrong cross rates. A migration removes them, and changing the base currency now prunes old rows and refreshes rates for the new base automatically.

### Changed
- Text labels replace the arrow icons on document, attachment and payment row actions (Open in Paperless, Download, Import, Edit, Replace, To Paperless, Delete).

### Added
- Documents: a company-wide file store (contracts, registration, tax, bank, certificates …) with categories, client link, document date, expiry warnings, search and a card on the client page.
- Clients can be linked to a Paperless correspondent (picker in the client form, name-based sync in Settings → Paperless); the client page lists that correspondent's documents and archived files are filed under it.
- Optional Paperless-ngx integration (Settings → Paperless): archive invoices manually or automatically when sent/paid, send company documents, browse and search the Paperless archive from Documents, copy documents back, consume-task tracking with links. Off unless a URL and token are configured; `PAPERLESS_URL` / `PAPERLESS_TOKEN` env defaults.
- Email placeholders `{first_name}`, `{month}`, `{year}` and `{number_short}`; the default invoice email is now a short personal note ("Here is my invoice for August").

### Changed
- Invoice numbers are now unique per client instead of globally (migration rebuilds the invoices table). The editor warns when another client already uses a number; auto-numbering still skips numbers used anywhere.

### Added
- Per-client email template (subject, message, always-CC) overriding the global one; new placeholders {contact} and {period}.
- Income tax estimate: configurable rate, base (gross or profit), cash/invoice basis, yearly minimum, allowance and fixed monthly contributions (Settings → Taxes); Reports → Income tax with per-month and per-year breakdown; year selector on Reports.
- Dashboard lifetime earnings, by-year and by-client views.
- Word (.docx) invoice templates: upload any number, assign per client or per invoice, global default; Mustache-style placeholders with table-row repetition; PDF via Gotenberg (LibreOffice) or a local `soffice`; download the filled .docx. Sample templates in docs/templates/.
- Invoice attachments: upload your own PDFs per invoice, download via the public link, and choose whether emails carry the generated PDF, the uploaded files, or both.
- Custom invoice fields (Settings → Invoicing), printed in the PDF header block (e.g. fiscal receipt numbers).
- Base-currency total on invoices in other currencies, with a configurable sentence (`{rate}`, `{currency_name}`, `{total_base}` …).
- Per-currency payment details (different IBAN for EUR and USD invoices).
- Number format setting (`1.234,56`, `1 234,56`, …) applied to PDFs and the UI.
- Template options: hide rate/unit columns, summed quantity in totals ("100 hours"), signature line, hide logo.
- Exchange-rate refresh falls back to EUR cross-rates when the provider does not know the base currency (BAM, RSD …).
- `scripts/import_invoiceninja.py` and docs/migrating-from-invoice-ninja.md.

### Changed
- Payment terms of 0 days are allowed (due on receipt).

## [0.1.0] - 2026-10-08

### Added
- Clients with per-client currency, billing mode (hourly / daily / monthly retainer / fixed), default rate and payment terms.
- Invoices with line-level units, discounts and tax, document-level discount, service period, PO number, configurable numbering (`INV-{YYYY}-{SEQ:4}`).
- Status workflow draft → sent → viewed → partial → paid / overdue / cancelled, automatic overdue marking.
- Payments (partial, multi-currency, several methods).
- Recurring invoice profiles (daily … yearly, interval, end date / max occurrences, auto-send, placeholders), catch-up after downtime.
- Time tracking with timer, rounding, manual entries, invoice-from-time (hours or days; grouped by entry / day / project / total).
- Expenses with re-billing.
- Multi-currency: 56 seeded currencies, ECB rates via frankfurter.app, manual rates, cross/inverse rate resolution, rate locked per invoice.
- PDF engines: native (pure Go, embedded DejaVu fonts, three layouts), Chromium, Gotenberg; HTML template customisation; label overrides for localisation.
- Public invoice links with web view, PDF download and view tracking.
- SMTP email with PDF attachment, test email, automatic payment reminders.
- Reports: revenue by month, by client, aging, tax by rate, by currency, time; CSV exports.
- Dashboard with KPIs and revenue chart.
- Auth: local login with sessions, reverse-proxy header mode, no-auth mode, API tokens.
- Outgoing webhooks with HMAC signatures.
- Prometheus metrics, health/readiness endpoints, structured logging.
- Backups (`VACUUM INTO`) via UI, API and CLI; JSON export.
- Docker image (amd64/arm64/armv7), docker-compose with optional Gotenberg profile, Unraid template, Kubernetes manifest, systemd unit, reverse-proxy examples.
