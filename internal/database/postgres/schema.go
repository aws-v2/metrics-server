package postgres

// Schema defines the invoice and immutable usage tables used by the service.
const Schema = `
CREATE TABLE IF NOT EXISTS invoices (
    id           TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    user_id      TEXT NOT NULL,
    number       TEXT NOT NULL,
    date         DATE NOT NULL,
    amount_minor BIGINT NOT NULL,
    currency     CHAR(3) NOT NULL,
    status       TEXT NOT NULL CHECK (status IN ('paid', 'open', 'draft', 'void', 'uncollectible')),
    pdf_url      TEXT NOT NULL DEFAULT '',
    hosted_url   TEXT NOT NULL DEFAULT '',
    UNIQUE (user_id, number)
);

CREATE INDEX IF NOT EXISTS idx_invoices_user_date ON invoices (user_id, date DESC);

CREATE TABLE IF NOT EXISTS usage_records (
    event_id         TEXT PRIMARY KEY,
    schema_version   TEXT NOT NULL,
    service          TEXT NOT NULL,
    source_service   TEXT NOT NULL,
    owner_id         TEXT NOT NULL,
    occurred_at      TIMESTAMPTZ NOT NULL,
    metric           TEXT NOT NULL,
    metric_type      TEXT NOT NULL CHECK (metric_type IN ('counter', 'gauge', 'interval')),
    source_quantity  DOUBLE PRECISION NOT NULL CHECK (source_quantity >= 0),
    source_unit      TEXT NOT NULL,
    billable_quantity DOUBLE PRECISION NOT NULL CHECK (billable_quantity >= 0),
    billable_unit    TEXT NOT NULL,
    source_event     JSONB NOT NULL,
    recorded_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_usage_records_owner_time
    ON usage_records (owner_id, occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_records_service_metric
    ON usage_records (service, metric, occurred_at DESC);
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS resource_id TEXT NOT NULL DEFAULT '';

CREATE OR REPLACE FUNCTION prevent_usage_record_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'usage records are immutable';
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_trigger
        WHERE tgname = 'usage_records_immutable'
          AND tgrelid = 'usage_records'::regclass
    ) THEN
        EXECUTE 'CREATE TRIGGER usage_records_immutable
            BEFORE UPDATE OR DELETE ON usage_records
            FOR EACH ROW EXECUTE FUNCTION prevent_usage_record_mutation()';
    END IF;
END;
$$;

CREATE TABLE IF NOT EXISTS billing_runs (
    id            TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    tenant_id     TEXT NOT NULL,
    period_start  DATE NOT NULL,
    period_end    DATE NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('draft', 'processing', 'completed', 'failed')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at  TIMESTAMPTZ,
    CHECK (period_start < period_end),
    UNIQUE (tenant_id, period_start, period_end)
);

CREATE TABLE IF NOT EXISTS pricing_rules (
    id             TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    service        TEXT NOT NULL,
    metric         TEXT NOT NULL,
    unit           TEXT NOT NULL,
    unit_price     NUMERIC(18, 8) NOT NULL CHECK (unit_price >= 0),
    currency       CHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    effective_at   TIMESTAMPTZ NOT NULL,
    expires_at     TIMESTAMPTZ,
    dimension_filters JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(dimension_filters) = 'object'),
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (expires_at IS NULL OR effective_at < expires_at)
);

CREATE INDEX IF NOT EXISTS idx_pricing_rules_match
    ON pricing_rules (service, metric, unit, enabled, effective_at, expires_at);

CREATE TABLE IF NOT EXISTS charges (
    id               TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    billing_run_id   TEXT NOT NULL REFERENCES billing_runs(id),
    tenant_id        TEXT NOT NULL,
    resource_id      TEXT NOT NULL DEFAULT '',
    service          TEXT NOT NULL,
    metric           TEXT NOT NULL,
    quantity         NUMERIC(30, 12) NOT NULL CHECK (quantity >= 0),
    unit             TEXT NOT NULL,
    unit_price       NUMERIC(18, 8) NOT NULL CHECK (unit_price >= 0),
    currency         CHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount_minor     BIGINT NOT NULL CHECK (amount_minor >= 0),
    pricing_rule_id  TEXT NOT NULL REFERENCES pricing_rules(id),
    pricing_dimensions JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(pricing_dimensions) = 'object'),
    description      TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (billing_run_id, resource_id, service, metric, unit, pricing_rule_id)
);

CREATE INDEX IF NOT EXISTS idx_charges_tenant_period
    ON charges (tenant_id, billing_run_id);

CREATE TABLE IF NOT EXISTS charge_usage (
    event_id       TEXT PRIMARY KEY REFERENCES usage_records(event_id),
    charge_id      TEXT NOT NULL REFERENCES charges(id),
    quantity       NUMERIC(30, 12) NOT NULL CHECK (quantity >= 0),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_charge_usage_charge ON charge_usage (charge_id);

CREATE OR REPLACE FUNCTION prevent_charge_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'charge records are immutable';
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_trigger
        WHERE tgname = 'charge_usage_immutable'
          AND tgrelid = 'charge_usage'::regclass
    ) THEN
        EXECUTE 'CREATE TRIGGER charge_usage_immutable
            BEFORE UPDATE OR DELETE ON charge_usage
            FOR EACH ROW EXECUTE FUNCTION prevent_charge_mutation()';
    END IF;
END;
$$;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_trigger
        WHERE tgname = 'charges_immutable'
          AND tgrelid = 'charges'::regclass
    ) THEN
        EXECUTE 'CREATE TRIGGER charges_immutable
            BEFORE UPDATE OR DELETE ON charges
            FOR EACH ROW EXECUTE FUNCTION prevent_charge_mutation()';
    END IF;
END;
$$;

ALTER TABLE invoices DROP CONSTRAINT IF EXISTS invoices_status_check;
ALTER TABLE invoices ADD CONSTRAINT invoices_status_check
    CHECK (status IN ('draft', 'finalized', 'open', 'pending_payment', 'paid', 'overdue', 'void', 'uncollectible'));
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS billing_period_start DATE;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS billing_period_end DATE;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS subtotal_minor BIGINT NOT NULL DEFAULT 0;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS tax_minor BIGINT NOT NULL DEFAULT 0;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS total_due_minor BIGINT NOT NULL DEFAULT 0;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS tax_rate_basis_points INTEGER NOT NULL DEFAULT 0;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS due_date DATE;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS finalized_at TIMESTAMPTZ;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS delivery_status TEXT NOT NULL DEFAULT 'pending';
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS delivery_attempted_at TIMESTAMPTZ;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS delivered_at TIMESTAMPTZ;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS delivery_error TEXT NOT NULL DEFAULT '';
ALTER TABLE invoices DROP CONSTRAINT IF EXISTS invoices_delivery_status_check;
ALTER TABLE invoices ADD CONSTRAINT invoices_delivery_status_check
    CHECK (delivery_status IN ('pending', 'delivered', 'failed'));

CREATE SEQUENCE IF NOT EXISTS invoice_number_seq;
CREATE UNIQUE INDEX IF NOT EXISTS idx_invoices_billing_period
    ON invoices (user_id, billing_period_start, billing_period_end, currency)
    WHERE billing_period_start IS NOT NULL AND billing_period_end IS NOT NULL;

CREATE TABLE IF NOT EXISTS invoice_items (
    id            TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    invoice_id    TEXT NOT NULL REFERENCES invoices(id),
    charge_id     TEXT NOT NULL UNIQUE REFERENCES charges(id),
    description   TEXT NOT NULL,
    quantity      NUMERIC(30, 12) NOT NULL CHECK (quantity >= 0),
    unit          TEXT NOT NULL,
    unit_price    NUMERIC(18, 8) NOT NULL CHECK (unit_price >= 0),
    currency      CHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount_minor  BIGINT NOT NULL CHECK (amount_minor >= 0),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_invoice_items_invoice ON invoice_items (invoice_id);

CREATE TABLE IF NOT EXISTS payment_attempts (
    id                 TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    invoice_id         TEXT NOT NULL REFERENCES invoices(id),
    amount_minor       BIGINT NOT NULL CHECK (amount_minor >= 0),
    currency           CHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    status             TEXT NOT NULL CHECK (status IN ('pending', 'processing', 'succeeded', 'failed')),
    provider           TEXT NOT NULL DEFAULT 'stripe',
    provider_reference TEXT NOT NULL DEFAULT '',
    failure_reason     TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_payment_attempts_invoice
    ON payment_attempts (invoice_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_payment_attempts_one_active_per_invoice
    ON payment_attempts (invoice_id)
    WHERE status IN ('pending', 'processing');
`
