# Metrics Gateway

The service answers invoice queries over NATS and ingests normalized usage
events from NATS or HTTP into PostgreSQL. Usage records are append-only and
idempotent by `event_id`. Ingestion validates and interprets metrics; it does
not treat each incoming metric as an already billable usage record.

## NATS request/reply

Subjects use the configured `NATS_PREFIX`:

| Subject | Request JSON | Success response |
|---|---|---|
| `<NATS_PREFIX>.auth.billing.all_invoices` | `{"user_id":"<user UUID>"}` | Array of invoices (`[]` when none exist) |
| `<NATS_PREFIX>.auth.billing.invoice` | `{"user_id":"<user UUID>","invoice_id":"<invoice ID>"}` | One invoice |

Replies are sent to the request message's reply subject. Invoice responses
contain `id`, `number`, `date` (`YYYY-MM-DD`), `amountMinor`, `amount`,
`currency`, `status`, `pdfUrl`, and `hostedUrl`. Querying always scopes records
by `user_id`. Invalid requests and lookup failures are logged and reply with
JSON `null`, which the auth service's current null checks treat as a billing
error.

The service creates the invoice tables on startup. Invoice query records remain
scoped by `user_id` (the billing tenant ID).

## Usage ingestion

The NATS listener consumes `<NATS_PREFIX>.usage.metrics`. The fallback endpoint
is `POST /api/v1/metrics/usage` on `HTTP_ADDR` (default `:8040`) and requires
`Authorization: Bearer $USAGE_INGEST_TOKEN`. Both transports use the same event
validation, normalization, and deduplication path. NATS retries its connection
indefinitely; the HTTP endpoint remains available if NATS is disconnected. An
unset token disables HTTP ingestion. Serve the HTTP endpoint over TLS or behind
a trusted TLS-terminating proxy.

The version 1.0 envelope is:

```json
{
  "schema_version": "1.0",
  "service": "s3",
  "source_service": "storage-worker",
  "owner_id": "user-123",
  "event_id": "event-123",
  "timestamp": "2026-12-06T12:00:00Z",
  "data": {
    "metric": "storage_bytes",
    "quantity": 1073741824,
    "unit": "bytes",
    "interval_seconds": 60,
    "resource_id": "bucket/archive",
    "bucket": "archive"
  }
}
```

`data` is service-specific JSON. Its required fields are `metric`, non-negative
`quantity`, and `unit`; optional `interval_seconds` is required for gauges.
Lambda `compute_duration` additionally requires `memory_mb` so it can normalize
to `gigabyte_seconds`.
Other fields such as dimensions are retained in the immutable source event.
Include `resource_id` when charges should be separated per resource; when
omitted, usage is aggregated at the tenant/service/metric level.
`source_service`, `owner_id`, and `event_id` must be non-empty identifiers. The
service validates owner ID format but does not check it against an account
directory because this service has no owner registry.

Supported metric semantics and billable units:

| Service | Metric | Input type/unit | Required interpretation | Billable unit |
|---|---|---|---|---|
| `ec2` | `instance_runtime` | interval / seconds | seconds ÷ 3600 | `instance_hours` |
| `s3` | `storage_bytes` | gauge / bytes | bytes × seconds ÷ 3,600,000,000,000 | `gigabyte_hours` |
| `s3` | `request_count` | counter delta / count | preserve delta | `requests` |
| `rds` | `instance_runtime` | interval / seconds | seconds ÷ 3600 | `instance_hours` |
| `rds` | `storage_bytes` | gauge / bytes | bytes × seconds ÷ 3,600,000,000,000 | `gigabyte_hours` |
| `lambda` | `invocations` | counter delta / count | preserve delta | `invocations` |
| `lambda` | `compute_duration` | interval / milliseconds + `memory_mb` | milliseconds ÷ 1000 × memory GB | `gigabyte_seconds` |
| `sagemaker` | `instance_runtime` | interval / seconds | seconds ÷ 3600 | `instance_hours` |
| `api-gateway` | `request_count` | counter delta / count | preserve delta | `requests` |
| `api-gateway` | `data_transfer_bytes` | counter delta / bytes | bytes ÷ 1,000,000,000 | `gigabytes` |

Counters must contain a whole-number delta, not a cumulative total. Gauges are
integrated over the explicitly supplied interval ending at `timestamp`.
Duplicate event IDs with identical JSON are accepted as duplicates; reuse of
an ID for different JSON is rejected.
Invalid HTTP events return `400`, ID conflicts `409`, new records `201`, and
duplicate records `200`. The `usage_records` table protects rows from updates
and deletes.

## Billing pipeline

The billing backbone is `usage_records` → `billing_runs` → immutable `charges`
→ `invoices` / `invoice_items` → `payment_attempts`. `application.BillingEngine`
can generate a tenant's charges for a UTC half-open period (`start` included,
`end` excluded); `MonthlyBillingPeriod` selects calendar months. Each usage
event is matched against exactly one effective pricing rule for its service,
metric, normalized unit, and event timestamp. Missing or overlapping rules fail
the whole run without persisting partial charges. Completed runs are idempotent.

Pricing rules must be configured in `pricing_rules`; no rates are invented or
seeded. For example, an EC2 rate of USD $0.05 per instance-hour can price 720
hours as USD $36.00. Configure rates as effective-dated rules, for example:

```sql
INSERT INTO pricing_rules (service, metric, unit, unit_price, currency, effective_at)
VALUES ('ec2', 'instance_runtime', 'instance_hours', 0.05, 'USD', '2026-01-01T00:00:00Z');
```

For instance-type or region-specific rates, set `dimension_filters` to a JSON
object such as `{"instance_type":"c6i.large","region":"us-east-1"}`. The most
specific matching rule takes precedence over a generic rule; equally specific
matches are rejected as ambiguous. `tenant_id` is also available for
tenant-specific pricing.

Charges retain tenant/resource/service/metric, aggregate
quantity and unit, unit price, currency, rounded minor-unit amount, and rule ID.
`charge_usage` links each immutable charge back to its source events. Monetary
rounding occurs once per aggregated charge using the currency's minor-unit
precision. Rules should not have equally specific overlapping matches for the
same service/metric/unit and effective timestamp; an ambiguous or missing price
aborts the whole run.
`BillingEngine.GenerateCharges` is the pipeline entry point, but scheduling
and an administrative pricing-rule API are intentionally not included yet.

The invoice schema supports draft/finalized/pending-payment/paid/overdue/void
lifecycles, with period, subtotal, tax, total due, due date, and invoice items.
`tax_rate_basis_points` defaults to zero because tax jurisdiction and policy
are not configured. Payment attempts have pending/processing/succeeded/failed
states. Auth-service customer lookup, Stripe settlement, payment-state updates,
and PDF rendering are later pipeline stages.

For a polished PDF, render only a finalized invoice snapshot: a restrained
midnight-blue masthead with a teal accent, clear invoice number and billing
period, tenant/billing details, a spacious description/amount table, then
right-aligned subtotal, tax, and prominent total-due rows. Keep the document
currency-consistent, include due date and payment instructions, and store the
generated artifact location in the existing `pdf_url` field.

## Invoice requests and delivery receipts

The auth service owns each user's weekly/monthly schedule. When a cycle closes,
it sends the billing service the exact tenant and UTC date range; no billing
scheduler or auth-profile lookup runs here. Periods are half-open, so a weekly
request ending `2026-12-08` includes usage through `2026-12-07`.

The billing service handles request/reply on
`<NATS_PREFIX>.auth.billing.create_invoice`:

```json
{
  "tenant_id": "tenant-001",
  "period_start": "2026-12-01",
  "period_end": "2026-12-08",
  "due_date": "2026-12-22"
}
```

The idempotent HTTP fallback is `POST /api/v1/billing/invoices`, authenticated
with `Authorization: Bearer $BILLING_HTTP_TOKEN` (which falls back to
`USAGE_INGEST_TOKEN`). Both paths return one `GeneratedInvoice` object when
there is one currency, or an array of `GeneratedInvoice` objects when charges
use multiple currencies. Each result contains the persisted invoice and an
escaped `html_template`; auth-service sends a separate email for each returned
invoice. New invoices are stored in
`finalized` state before delivery. Requests with no billable charges or
missing pricing rules fail rather than creating a zero/partial invoice.

After each email attempt, auth-service reports that invoice's outcome to
`<NATS_PREFIX>.auth.billing.invoice_reciept` with
`{"tenant_id":"tenant-001","invoice_id":"...","success":true}`. On success,
the invoice moves to `pending_payment` and one pending payment attempt is
created. On failure it remains `finalized`, records `delivery_status: failed`
and the error detail, and can be retried. Repeated or out-of-order receipts do
not downgrade a delivered invoice. The HTTP fallback is
`POST /api/v1/billing/invoices/receipt` with the same bearer token and payload.
Use NATS request/reply for delivery receipts when auth-service needs to know
whether the billing service persisted the outcome; success returns the updated
invoice, while persistence failures return an `error` field.

## Configuration

| Variable | Default | Description |
|---|---|---|
| `APP_PROFILE` | `dev` | Runtime profile |
| `NATS_URL` | `nats://localhost:6422` | NATS server URL |
| `NATS_USER` | empty | NATS username |
| `NATS_PASSWORD` | empty | NATS password |
| `NATS_PREFIX` | `dev.v1` | Prefix for invoice and usage subjects |
| `HTTP_ADDR` | `:8040` | Address for metrics and billing HTTP endpoints |
| `USAGE_INGEST_TOKEN` | empty | Bearer token required by the HTTP fallback |
| `BILLING_HTTP_TOKEN` | `USAGE_INGEST_TOKEN` | Bearer token for invoice and receipt HTTP endpoints |
| `DB_HOST` | `localhost` | PostgreSQL host |
| `DB_PORT` | `5432` | PostgreSQL port |
| `DB_USER` | `root` | PostgreSQL user |
| `DB_PASSWORD` | `root` | PostgreSQL password |
| `DB_NAME` | `metrics_db` | PostgreSQL database |
| `DB_SSLMODE` | `disable` | PostgreSQL SSL mode |

Deployments set `NATS_PREFIX` to `staging.v1` or `prod.v1` for those
environments.

## Run

```bash
go run ./cmd/api
```

The process runs until it receives an interrupt or termination signal.
