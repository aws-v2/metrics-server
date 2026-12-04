# Invoice Billing Service

This service listens for invoice queries over NATS and reads invoice records
from PostgreSQL. It does not expose an HTTP API, ingest metrics, or run scaling
workers.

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

The service creates the `invoices` table on startup. It does not create invoice
records; the billing workflow that owns invoice creation must populate them.

## Configuration

| Variable | Default | Description |
|---|---|---|
| `APP_PROFILE` | `dev` | Runtime profile |
| `NATS_URL` | `nats://localhost:6422` | NATS server URL |
| `NATS_USER` | empty | NATS username |
| `NATS_PASSWORD` | empty | NATS password |
| `NATS_PREFIX` | `dev.v1` | Prefix for invoice request subjects |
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
