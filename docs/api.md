# REST API

Base path: `/api/v1`. All responses are JSON. Authenticate with a session cookie (browser) or a personal access token created under **Settings → API tokens**:

```
Authorization: Bearer pi_xxxxxxxx
# or
X-API-Key: pi_xxxxxxxx
```

Everything is per person: a token or session only ever sees and changes the records of the account it belongs to (clients, invoices, payments, expenses, time, products, tax rates, templates, documents, webhooks, settings). Another person's id answers `404`, exactly like an id that does not exist. Admins manage the server (users, currencies and exchange rates, system info, database backup, the scheduler; `403` for members) but get no extra access to anyone's records.

Errors: `{"error": "message"}` with a 4xx/5xx status. Dates are `YYYY-MM-DD`; timestamps RFC 3339 (UTC). Amounts are JSON numbers in the document's currency.

For a ready-made client, [Pocket Homelab](https://pockethomelab.com/) (iPhone, iPad, Mac, Android) uses this API with a token: the dashboard, invoices, payments, the timer and recurring profiles. See the README's [Companion app](../README.md#companion-app-pocket-homelab) section.

**Pocket Core app links.** With Pocket Core on the box, another Pocket app may act for a person with a five-minute `pcx_` token from Core (see `docs/links.md` in pocket-homelab-core). It sees exactly that person's records, and only these routes; everything else answers `403`:

| Scope | Routes |
|---|---|
| any | `GET /auth/me` |
| `invoices:read` | `GET /invoices`, `GET /invoices/{id}`, `GET /invoices/{id}/pdf`, `GET /payments` (same filters as with a personal token) |
| `invoices:write` | `GET /clients` (`?q=` to search), `POST /clients`, `POST /invoices` — the invoice is always a **draft** (`status: sent` is ignored, no time or expenses are attached) and its activity says which app started it. Nothing can be sent, changed, paid or deleted. Pocket CRM uses it when a deal is won. |
| `worklog:read` / `worklog:write` | the worklog below (Pocket Time) |
| `pocket:search` / `pocket:day` / `pocket:widget` | one route each, below (Pocket Search, Pocket Day, Pocket Hub) |

**Search, day and widget** (`docs/capabilities.md` in pocket-homelab-core). The manifest says what Invoicing can do (category `Work`), and Pocket Search, Pocket Day and Pocket Hub find it on their own. Each route also works with your own session or token, reads only and shows only your own things. Nothing can be kept here from a quick line (no `pocket:capture`): an invoice needs a client, lines and a number.

| Route | Answers |
|---|---|
| `GET /pocket/search?q=&limit=` | clients whose name has every word, then invoices and quotes whose number, client, PO number, notes or a line has every word, newest first. Ids `client:7`, `invoice:12`, `quote:3`; the snippet is client · total · where it stands ("paid", "overdue 12 days", "sent") · issue date; `url` is `/clients/{id}`, `/invoices/{id}` or `/quotes/{id}`. Bangs `!invoice`, `!invoices`, `!quote`. |
| `GET /pocket/day/{YYYY-MM-DD}?tz=` | the invoices issued that day (not drafts), the payments received, the invoices that fell due and the quotes sent or accepted, with a summary like "Received 1,200.00 EUR from Acme; 1 invoice sent". Only payments carry `amount` (minor units of the payment's currency), so adding up the day gives the money that came in, never what was billed. Quotes are placed by the moment they were sent or accepted in `tz`, else the time zone in your Settings. |
| `GET /pocket/widget` | unpaid invoices that are late (the longest late first), then those due in the next two weeks, as client · "12 days late" · amount left; the dashboard's numbers as metrics (Invoiced and Received this month, Outstanding, in the base currency); a line like "2 overdue, 3,400.00 EUR outstanding". Empty when nothing is billed, paid or owed. |

## Auth
| Method | Path | Notes |
|---|---|---|
| GET | `/auth/status` | `{needs_setup, authenticated, auth_mode, user, version}` |
| POST | `/auth/setup` | First user `{email, password, name, company_name, base_currency}` |
| POST | `/auth/login` | `{email, password}` → sets cookie |
| POST | `/auth/logout` | |
| GET/PUT | `/auth/me` | Profile; PUT `{name, email, current_password, new_password}` |
| GET/POST/DELETE | `/tokens`, `/tokens/{id}` | API tokens (plaintext returned once on create) |
| GET/POST/PUT/DELETE | `/users`, `/users/{id}` | User management (admins). Roles `admin` / `member`; new and auto-provisioned accounts are members. Deleting someone who still owns records answers `409`. |

## Clients
| Method | Path |
|---|---|
| GET | `/clients?q=&archived=1` |
| POST | `/clients` |
| GET | `/clients/{id}` → `{client, invoices, recurring, unbilled_minutes}` |
| PUT | `/clients/{id}` |
| DELETE | `/clients/{id}` (archives if it has invoices) |

Client fields: `name, contact_name, email, phone, address1, address2, city, state, postal_code, country, tax_id, registration_no, website, currency, billing_mode (hourly|daily|monthly|fixed), default_rate, payment_terms_days, template_id, email_subject, email_body, email_cc, notes, archived`.

`email_subject` / `email_body` (per client, and the global ones in settings) accept the placeholders `{number} {number_short} {client} {contact} {first_name} {company} {total} {balance} {due_date} {issue_date} {month} {year} {period} {link}`. `{month}`/`{year}` come from the service period start (or the issue date), `{first_name}` is the first word of the contact name, `{number_short}` drops an alphabetic prefix (`INV-005-2026` → `005-2026`).

## Invoices
| Method | Path | Notes |
|---|---|---|
| GET | `/invoices?status=&client_id=&q=&from=&to=&limit=&offset=` | `status`: draft, sent, viewed, partial, paid, overdue, cancelled, `open` (any unpaid) |
| POST | `/invoices` | see body below |
| GET | `/invoices/next-number` | |
| GET | `/invoices/check-number?number=&client_id=&exclude=` | `{same_client, other_clients[]}` — numbers are unique per client |
| POST | `/invoices/from-time` | `{client_id, from, to, entry_ids[], group_by: entry|day|project|total, billing_mode: hourly|daily, rate, include_expenses}` |
| GET | `/invoices/{id}` | includes `items[]`, `payments[]` |
| PUT | `/invoices/{id}` | same body as POST; recalculates totals |
| DELETE | `/invoices/{id}` | |
| POST | `/invoices/{id}/status` | `{status: draft|sent|paid|cancelled}` ("paid" records the remaining balance as a payment) |
| POST | `/invoices/{id}/send` | `{to?, subject?, body?}` — emails PDF, marks sent |
| POST | `/invoices/{id}/duplicate` | new draft |
| GET | `/invoices/{id}/pdf?download=1` | |
| POST | `/invoices/{id}/sign` | Get it signed through Pocket Sign: `{name?, email?, message?}` (default: the client's contact and email) → `{document_id, status, url, name, email, emailed, link?, note?}`. Needs Settings → Pocket Sign (Pocket Core link `signing:write`, or a URL + `psg_` token); `GET /pocket-sign/status` says whether it is connected |
| GET | `/invoices/{id}/html` | |
| GET | `/invoices/{id}/emails` | email log |

Create/update body:
```json
{
  "client_id": 1,
  "number": "",                      // blank = auto
  "status": "draft",                 // or "sent"
  "issue_date": "2026-10-01",
  "due_date": "",                    // blank = client terms
  "currency": "USD",                 // blank = client currency
  "exchange_rate": 0,                // 0 = stored rate to base currency
  "billing_mode": "hourly",
  "period_start": "2026-09-01", "period_end": "2026-09-30",
  "po_number": "PO-42",
  "discount_type": "percent", "discount_value": 5,
  "notes": "", "terms": "", "footer": "",
  "template_id": null,
  "items": [
    {"description": "Consulting", "unit": "hour", "quantity": 10, "unit_price": 95, "tax_rate": 20, "discount": 0}
  ],
  "time_entry_ids": [12, 13]         // optional: link entries
}
```

## Quotes
| Method | Path | Notes |
|---|---|---|
| GET | `/quotes?status=&client_id=&q=&limit=&offset=` | `status`: draft, sent, viewed, accepted, declined, expired, invoiced, `open` (sent or viewed) |
| POST | `/quotes` | body like an invoice's: `{client_id, number?, issue_date?, valid_until?, currency?, billing_mode?, po_number?, discount_type?, discount_value?, notes?, terms?, footer?, template_id?, items[]}`; blank number = next `quote_number_format`, blank valid_until = date + `quote_valid_days` |
| GET | `/quotes/next-number` | |
| GET | `/quotes/{id}` | includes `items[]`, `invoice_id` / `invoice_number` once invoiced |
| PUT | `/quotes/{id}` | same body; 409 once accepted. A sent/viewed quote gets `revision + 1`; a declined/expired one also goes back to draft |
| DELETE | `/quotes/{id}` | an invoice made from it stays |
| POST | `/quotes/{id}/status` | `{status: sent}` (draft → sent without email), `{status: draft}`, `{status: declined, reason?}` |
| POST | `/quotes/{id}/send` | `{to?, subject?, body?}` — emails the PDF and the link, marks sent |
| POST | `/quotes/{id}/convert` | marks it accepted (when it isn't yet) and makes the draft invoice → `{quote, invoice}`; 409 when already invoiced |
| POST | `/quotes/{id}/duplicate` | new draft |
| GET | `/quotes/{id}/pdf?download=1` | |

The client's side is public: `GET /q/{token}` (HTML with Accept / Decline; drafts are 404), `GET /q/{token}/pdf`, and the form posts `POST /q/{token}/accept` (`name`, `agree`, `po?`) and `POST /q/{token}/decline` (`reason?`). Accepting makes the draft invoice right away and emails the owner.

## Payments
| Method | Path | Notes |
|---|---|---|
| GET | `/payments?invoice_id=&client_id=&from=&to=` | |
| POST | `/payments` | `{invoice_id, amount, currency?, exchange_rate?, date?, method?, reference?, notes?}` — currency may differ from the invoice |
| DELETE | `/payments/{id}` | |

## Recurring
`GET /recurring`, `POST /recurring`, `GET/PUT/DELETE /recurring/{id}`, `POST /recurring/{id}/run` (generate now).

Body: `{name, client_id, status: active|paused, frequency: daily|weekly|biweekly|monthly|quarterly|yearly, interval, start_date, end_date, next_run, max_occurrences, due_days, currency, billing_mode, items[], discount_type, discount_value, notes, terms, auto_send, template_id}`. Item descriptions may contain `{month}`, `{year}`, `{period}`.

## Time tracking
| Method | Path | Notes |
|---|---|---|
| GET | `/time?client_id=&unbilled=1&from=&to=` | |
| POST | `/time` | `{client_id, project, description, started_at, duration_minutes | ended_at, billable, rate}` |
| PUT/DELETE | `/time/{id}` | |
| GET | `/time/running` | `{running, shared, time_error?}`; with Pocket Time connected `running` may be a timer there (`shared`, `time_id`, `ours` = for a client here, `started_in`) |
| POST | `/time/start` | `{client_id, project, description, rate?, switch?}`. Here: stops any running timer. With Pocket Time: starts your one timer there; another one running → `409 {error, running}` unless `switch: true` |
| POST | `/time/stop` | `{time_id?}`; rounds to the configured block. With Pocket Time `time_id` = the timer you saw (a different one running → 409); the finished time comes back through the worklog |

Entries carry `source` (`app`, or `time` for what Pocket Time wrote) and `external_id` (`time:<id>`); both are read-only here.

### Worklog (Pocket Time)
Pocket Time's worklog contract (`docs/worklog.md` in pocket-homelab-time), offered to Core links as `worklog:read` / `worklog:write`; your own API token works too.

| Method | Path | Notes |
|---|---|---|
| GET | `/worklog?from=&to=` | finished entries by local date: `{entries: [{id, title, started_at, ended_at, date, duration_s, ref: "client:<id>", label, url, source, external_id}]}` (no rates or amounts) |
| GET | `/worklog/items?q=` | active clients, most recent time first: `{items: [{ref, label, detail, url}]}` |
| POST | `/worklog` | `{ref, title, started_at \| date, ended_at?, duration_s, billable?, project?, external_id}` → `{id, url}`. The same `external_id` updates; unknown client → 400; invoiced → 409. Rounded like the timer |
| DELETE | `/worklog/{id}` | only entries written through the worklog (a link: by its own app); invoiced → 409 |

## Expenses
`GET /expenses?client_id=&unbilled=1`, `POST /expenses`, `PUT/DELETE /expenses/{id}` — `{client_id, date, category, description, amount, currency, exchange_rate, billable}`.

## Settings & catalog
| Path | Notes |
|---|---|
| `GET/PUT /settings` | whole settings object; `smtp_password` is write-only (blank keeps current) |
| `POST /settings/logo` (multipart `logo`), `DELETE /settings/logo` | |
| `POST /settings/test-email` `{to}` | |
| `GET /settings/system` | runtime info |
| `GET /currencies?enabled=1`, `PUT /currencies/{code}` | `{name, symbol, decimals, enabled}` |
| `GET /rates?base=`, `PUT /rates` `{quote, rate}`, `DELETE /rates/{quote}`, `POST /rates/refresh`, `GET /rates/convert?from=&to=&amount=` | |
| `GET/POST/PUT/DELETE /tax-rates` | |
| `GET/POST/PUT/DELETE /products` | |
| `GET/POST/PUT/DELETE /templates`, `GET /templates/{id}/preview[.pdf]?layout=&accent=&invoice_id=`, `GET /templates/default-html` | |
| `POST /templates/docx` (multipart `file`, `name`, `is_default`), `POST /templates/{id}/docx` (replace file), `GET /templates/{id}/docx`, `GET /templates/placeholders` | Word templates |
| `GET /invoices/{id}/docx[?template_id=]` | filled Word document |
| `GET/POST/PUT/DELETE /webhooks`, `POST /webhooks/test` | |

## Reports
All accept `from`, `to` (default: last 12 months) and return base-currency figures.

`GET /dashboard` · `/reports/revenue` · `/reports/clients` · `/reports/aging` · `/reports/tax` · `/reports/currencies` · `/reports/time` · `/reports/export.csv?type=invoices|items|payments|time|expenses&from=&to=`

## Month-end, calendar, accountant package

| Method | Path | Notes |
|---|---|---|
| GET | `/month-end?month=YYYY-MM` | Proposed invoice per client for the month, existing invoices, working days, counter suggestions for custom fields |
| POST | `/month-end` | `{month, issue_date, rows:[{client_id, recurring_id, template_id, currency, billing_mode, items, custom_fields, time_entry_ids, due_date, notes, terms}]}` → `{invoices, errors}`; creates drafts and advances the recurring profiles |
| GET | `/calendar/working-days?month=YYYY-MM` or `?from=&to=` | Working days, weekdays, skipped holidays (`holidays` on work days, `all_holidays`), hours, `work_week` |
| GET | `/calendar/presets[?set=rs&year=2026]` | Holiday presets (`rs`, `fbih`, `rs-orthodox`) |
| GET | `/reports/accountant-package.zip?year=2026[&drafts=1][&pdf=both]` | ZIP with invoice PDFs, uploaded files, CSVs, income-tax estimate and SUMMARY.md |

See [month-end.md](month-end.md).

## Ops
| Path | Notes |
|---|---|
| `GET /healthz` | liveness (no auth) |
| `GET /readyz` | DB ping (no auth) |
| `GET /metrics` | Prometheus text format (no auth; disable with `METRICS_ENABLED=false`) |
| `GET /api/v1/backup` | download a consistent `.db` |
| `GET /api/v1/export.json` | everything as JSON |
| `GET /api/v1/pocket/portable` | what Pocket Move may copy out (the export above, under the link scope `move:export`) |
| `GET /api/v1/pocket/changes?since=<cursor>` / `?full=1` | only what changed in your export since a cursor, deletions included (`docs/changes.md` in pocket-homelab-core): kinds `client`, `invoice` (its items, payments and attachments inside), `payment`, `time_entry`, each record exactly the export's element; meta `version`, `exported_at` and `settings.base_currency` only. Same link scope as the export, `move:export` |
| `POST /api/v1/scheduler/run` | run background jobs now |
| `GET /api/v1/activity?entity_type=&entity_id=` | audit log |

## Public (no auth)
`GET /i/{token}` (HTML), `GET /i/{token}/pdf`, `GET /api/public/invoices/{token}` (JSON). Opening a link marks a *sent* invoice as *viewed*. Quotes: `GET /q/{token}`, `GET /q/{token}/pdf`, `POST /q/{token}/accept|decline` (see Quotes).

## Webhooks
Configured under Settings → Webhooks. Each delivery is `POST` with:

```json
{"event": "invoice.paid", "timestamp": "2026-10-08T12:00:00Z", "data": { ...invoice... }}
```
Headers: `X-Webhook-Event`, `X-Webhook-Signature: sha256=<hex HMAC-SHA256 of body with your secret>`.

Events: `invoice.created`, `invoice.updated`, `invoice.sent`, `invoice.viewed`, `invoice.partial`, `invoice.paid`, `invoice.overdue`, `invoice.cancelled`, `invoice.draft`, `invoice.deleted`, `payment.created`, `client.created`, `client.updated`, `quote.created`, `quote.updated`, `quote.sent`, `quote.viewed`, `quote.accepted`, `quote.declined`, `quote.expired`, `quote.invoiced`, `quote.draft`, `quote.deleted`, `test`. Subscribe with `*`, a comma-separated list, or a prefix like `invoice.*`.

### Example: n8n / Home Assistant
```yaml
# Home Assistant webhook trigger → notify when an invoice is paid
automation:
  - trigger:
      platform: webhook
      webhook_id: pocket-invoicing
    condition: "{{ trigger.json.event == 'invoice.paid' }}"
    action:
      service: notify.mobile_app
      data:
        message: "💸 {{ trigger.json.data.client_name }} paid {{ trigger.json.data.number }}"
```

## Documents and Pocket Documents

See [pocket-documents.md](pocket-documents.md) for the document store endpoints (`/api/v1/documents…`) and the Pocket Documents endpoints (`/api/v1/pocket-documents/…`, `POST /api/v1/invoices/{id}/pocket-documents` …).
