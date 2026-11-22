package postgres

// Schema defines the initial database tables for the metrics-gateway service.
// It is executed via database.Migrate on startup.
const Schema = `
-- ── EC2 Metrics ─────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS ec2_metrics (
    id            BIGSERIAL        PRIMARY KEY,
    instance_id   TEXT             NOT NULL,
    cpu_percent   DOUBLE PRECISION NOT NULL DEFAULT 0,
    mem_total_mb  BIGINT           NOT NULL DEFAULT 0,
    mem_used_mb   BIGINT           NOT NULL DEFAULT 0,
    mem_percent   DOUBLE PRECISION NOT NULL DEFAULT 0,
    disk_total_gb BIGINT           NOT NULL DEFAULT 0,
    disk_used_gb  BIGINT           NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ec2_metrics_instance_id ON ec2_metrics (instance_id);
CREATE INDEX IF NOT EXISTS idx_ec2_metrics_created_at  ON ec2_metrics (created_at);

-- ── EC2 Scaling Policies ────────────────────────────────────────────────────
DROP TABLE IF EXISTS ec2_scaling_policies;
CREATE TABLE IF NOT EXISTS ec2_scaling_policies (
    id                 TEXT             PRIMARY KEY DEFAULT gen_random_uuid()::text,
    tenant_id          TEXT             NOT NULL,
    target_type        TEXT             NOT NULL,
    target_id          TEXT             NOT NULL,
    metric_name        TEXT             NOT NULL,
    target_value       DOUBLE PRECISION NOT NULL,
    scale_down_value   DOUBLE PRECISION NOT NULL DEFAULT 0,
    max_instances      BIGINT           NOT NULL DEFAULT 5,
    scale_out_cooldown BIGINT           NOT NULL DEFAULT 300,
    scale_in_cooldown  BIGINT           NOT NULL DEFAULT 300,
    created_at         TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    UNIQUE(target_id, metric_name)
);

CREATE INDEX IF NOT EXISTS idx_ec2_scaling_policies_tenant_id ON ec2_scaling_policies (tenant_id);

-- ── RDS Metrics ─────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS rds_metrics (
    id               BIGSERIAL        PRIMARY KEY,
    instance_id      TEXT             NOT NULL,
    cpu_percent      DOUBLE PRECISION NOT NULL DEFAULT 0,
    mem_used_mb      BIGINT           NOT NULL DEFAULT 0,
    mem_percent      DOUBLE PRECISION NOT NULL DEFAULT 0,
    storage_used_gb  BIGINT           NOT NULL DEFAULT 0,
    storage_total_gb BIGINT           NOT NULL DEFAULT 0,
    connections      BIGINT           NOT NULL DEFAULT 0,
    iops             BIGINT           NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_rds_metrics_instance_id ON rds_metrics (instance_id);
CREATE INDEX IF NOT EXISTS idx_rds_metrics_created_at  ON rds_metrics (created_at);

-- ── Lambda Metrics ──────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS lambda_metrics (
    id               BIGSERIAL        PRIMARY KEY,
    function_id      TEXT             NOT NULL,
    invocations      BIGINT           NOT NULL DEFAULT 0,
    errors           BIGINT           NOT NULL DEFAULT 0,
    throttles        BIGINT           NOT NULL DEFAULT 0,
    duration_avg_ms  DOUBLE PRECISION NOT NULL DEFAULT 0,
    duration_max_ms  DOUBLE PRECISION NOT NULL DEFAULT 0,
    mem_used_mb      BIGINT           NOT NULL DEFAULT 0,
    mem_allocated_mb BIGINT           NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_lambda_metrics_function_id ON lambda_metrics (function_id);
CREATE INDEX IF NOT EXISTS idx_lambda_metrics_created_at  ON lambda_metrics (created_at);

-- ── S3 Metrics ──────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS s3_metrics (
    id                 BIGSERIAL   PRIMARY KEY,
    bucket_id          TEXT        NOT NULL,
    storage_used_bytes BIGINT      NOT NULL DEFAULT 0,
    object_count       BIGINT      NOT NULL DEFAULT 0,
    get_requests       BIGINT      NOT NULL DEFAULT 0,
    put_requests       BIGINT      NOT NULL DEFAULT 0,
    bytes_downloaded   BIGINT      NOT NULL DEFAULT 0,
    bytes_uploaded     BIGINT      NOT NULL DEFAULT 0,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_s3_metrics_bucket_id   ON s3_metrics (bucket_id);
CREATE INDEX IF NOT EXISTS idx_s3_metrics_created_at  ON s3_metrics (created_at);

-- ── SageMaker Metrics ───────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS sagemaker_metrics (
    id               BIGSERIAL        PRIMARY KEY,
    endpoint_id      TEXT             NOT NULL,
    invocations      BIGINT           NOT NULL DEFAULT 0,
    model_latency_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
    cpu_percent      DOUBLE PRECISION NOT NULL DEFAULT 0,
    endpoint_name      TEXT NOT NULL DEFAULT '',
    mem_percent      DOUBLE PRECISION NOT NULL DEFAULT 0,
    gpu_percent      DOUBLE PRECISION NOT NULL DEFAULT 0,
    gpu_mem_percent  DOUBLE PRECISION NOT NULL DEFAULT 0,
    errors_4xx       BIGINT           NOT NULL DEFAULT 0,
    errors_5xx       BIGINT           NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_sagemaker_metrics_endpoint_id ON sagemaker_metrics (endpoint_id);
CREATE INDEX IF NOT EXISTS idx_sagemaker_metrics_created_at  ON sagemaker_metrics (created_at);

-- ── GameLift Metrics ────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS gamelift_metrics (
    id                     BIGSERIAL        PRIMARY KEY,
    fleet_id               TEXT             NOT NULL,
    active_sessions        BIGINT           NOT NULL DEFAULT 0,
    active_players         BIGINT           NOT NULL DEFAULT 0,
    available_sessions     BIGINT           NOT NULL DEFAULT 0,
    percent_idle_instances DOUBLE PRECISION NOT NULL DEFAULT 0,
    current_instances      BIGINT           NOT NULL DEFAULT 0,
    desired_instances      BIGINT           NOT NULL DEFAULT 0,
    created_at             TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_gamelift_metrics_fleet_id   ON gamelift_metrics (fleet_id);
CREATE INDEX IF NOT EXISTS idx_gamelift_metrics_created_at ON gamelift_metrics (created_at);

-- ── RDS Scaling Policies ────────────────────────────────────────────────────
DROP TABLE IF EXISTS rds_scaling_policies;
CREATE TABLE IF NOT EXISTS rds_scaling_policies (
    id                 TEXT             PRIMARY KEY DEFAULT gen_random_uuid()::text,
    tenant_id          TEXT             NOT NULL,
    instance_id        TEXT             NOT NULL,
    metric_name        TEXT             NOT NULL, -- CPUUtilization, MemoryUtilization
    scale_up_threshold DOUBLE PRECISION NOT NULL,
    scale_down_threshold DOUBLE PRECISION NOT NULL,
    max_limit          DOUBLE PRECISION NOT NULL, -- e.g. 4.0 (CPU) or 8192 (MB)
    min_limit          DOUBLE PRECISION NOT NULL,
    scale_step         DOUBLE PRECISION NOT NULL DEFAULT 1.0,
    cooldown_seconds   BIGINT           NOT NULL DEFAULT 300,
    created_at         TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    UNIQUE(instance_id, metric_name)
);

CREATE INDEX IF NOT EXISTS idx_rds_scaling_policies_tenant_id ON rds_scaling_policies (tenant_id);

-- ── Lambda Scaling Policies ─────────────────────────────────────────────────
DROP TABLE IF EXISTS lambda_scaling_policies;
CREATE TABLE IF NOT EXISTS lambda_scaling_policies (
    id                     TEXT             PRIMARY KEY DEFAULT gen_random_uuid()::text,
    tenant_id              TEXT             NOT NULL,
    function_id            TEXT             NOT NULL,
    metric_name            TEXT             NOT NULL,
    scale_up_threshold     DOUBLE PRECISION NOT NULL,
    scale_down_threshold   DOUBLE PRECISION NOT NULL,
    max_concurrency_limit  BIGINT           NOT NULL,
    min_concurrency_limit  BIGINT           NOT NULL,
    scale_step             BIGINT           NOT NULL DEFAULT 10,
    cooldown_seconds       BIGINT           NOT NULL DEFAULT 60,
    created_at             TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    UNIQUE(function_id, metric_name)
);

CREATE INDEX IF NOT EXISTS idx_lambda_scaling_policies_tenant_id ON lambda_scaling_policies (tenant_id);



























 


CREATE TABLE IF NOT EXISTS usage_events (
  id           bigserial,
  event_id     text        NOT NULL,
  service      text        NOT NULL,          -- s3, ec2, lambda, rds
  tenant_id    uuid        NOT NULL,
  resource_id  text        NOT NULL,
  metric       text        NOT NULL,
  kind         text        NOT NULL,          -- event, interval
  quantity     bigint      NOT NULL CHECK (quantity >= 0),
  unit         text        NOT NULL,
  window_start timestamptz NOT NULL,
  window_end   timestamptz NOT NULL,
  produced_at  timestamptz NOT NULL,
  received_at  timestamptz NOT NULL DEFAULT now(),
  producer_id  text        NOT NULL,
  trace_id     text,
  usage        jsonb,                         -- service-specific dimensions
  PRIMARY KEY (event_id, window_start)        -- duplicates are rejected here
) PARTITION BY RANGE (window_start);
CREATE INDEX IF NOT EXISTS usage_events_tenant_time ON usage_events (tenant_id, window_start);
CREATE INDEX IF NOT EXISTS  usage_events_received ON usage_events (received_at);

CREATE TABLE IF NOT EXISTS usage_aggregates (
  tenant_id    uuid        NOT NULL,
  service      text        NOT NULL,
  resource_id  text        NOT NULL,
  metric       text        NOT NULL,
  bucket_start timestamptz NOT NULL,          -- one row per hour
  quantity     numeric     NOT NULL,
  PRIMARY KEY (tenant_id, service, resource_id, metric, bucket_start)
);

CREATE TABLE IF NOT EXISTS producer_watermarks (
  producer_id     text        NOT NULL,
  service         text        NOT NULL,
  metric          text        NOT NULL,
  last_window_end timestamptz NOT NULL,
  last_event_at   timestamptz NOT NULL,
  PRIMARY KEY (producer_id, metric)
);

CREATE TABLE IF NOT EXISTS known_gaps (
  id              bigserial PRIMARY KEY,
  producer_id     text        NOT NULL,
  service         text        NOT NULL,
  gap_start       timestamptz NOT NULL,
  gap_end         timestamptz NOT NULL,
  policy          text        NOT NULL,       -- backfill, estimate, write_off
  acknowledged_by text,
  note            text,
  created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS dead_letters (
  id             bigserial PRIMARY KEY,
  received_at    timestamptz NOT NULL DEFAULT now(),
  subject        text        NOT NULL,
  reason_code    text        NOT NULL,        -- bad_json, subject_mismatch, unknown_service, ...
  reason         text        NOT NULL,
  delivery_count int         NOT NULL DEFAULT 1,
  raw            bytea       NOT NULL,        -- the original message, untouched
  status         text        NOT NULL DEFAULT 'open',   -- open, republished, discarded
  handled_by     text,
  handled_at     timestamptz
);






CREATE TABLE IF NOT EXISTS rate_cards (
  id             uuid PRIMARY KEY,
  name           text        NOT NULL,
  currency       text        NOT NULL,
  effective_from timestamptz NOT NULL,
  created_by     text        NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS rate_card_items (
  rate_card_id   uuid    NOT NULL REFERENCES rate_cards(id),
  service        text    NOT NULL,
  metric         text    NOT NULL,
  unit_divisor   numeric NOT NULL,            -- base units per billing unit
  price_per_unit numeric NOT NULL,
  billing_unit   text    NOT NULL,            -- GB, GB-hour, vm-second, ...
  PRIMARY KEY (rate_card_id, service, metric)
);







CREATE TABLE  IF NOT EXISTS billing_periods (
  id           uuid PRIMARY KEY,
  tenant_id    uuid        NOT NULL,
  period_start timestamptz NOT NULL,
  period_end   timestamptz NOT NULL,
  state        text        NOT NULL DEFAULT 'open',   -- open, invoiced
  closed_at    timestamptz,
  UNIQUE (tenant_id, period_start)
);

CREATE TABLE IF NOT EXISTS  invoices (
  id           uuid PRIMARY KEY,
  tenant_id    uuid        NOT NULL,
  period_id    uuid        NOT NULL UNIQUE REFERENCES billing_periods(id),
  number       text        NOT NULL UNIQUE,
  status       text        NOT NULL,   -- draft, finalised, sent, paid, payment_failed, void
  currency     text        NOT NULL,
  total        numeric(20,2) NOT NULL,
  due_at       timestamptz NOT NULL,
  finalised_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS  invoice_lines (
  id          bigserial PRIMARY KEY,
  invoice_id  uuid    NOT NULL REFERENCES invoices(id),
  line_no     int     NOT NULL,
  service     text    NOT NULL,
  description text    NOT NULL,
  quantity    numeric NOT NULL,       -- billing units
  unit        text    NOT NULL,
  unit_price  numeric NOT NULL,
  amount      numeric NOT NULL,       -- full precision; only the invoice total is rounded
  UNIQUE (invoice_id, line_no)
);

CREATE TABLE IF NOT EXISTS  invoice_adjustments (
  id                bigserial PRIMARY KEY,
  tenant_id         uuid    NOT NULL,
  source_period_id  uuid    NOT NULL REFERENCES billing_periods(id),
  kind              text    NOT NULL CHECK (kind IN ('credit', 'debit')),
  service           text,
  description       text    NOT NULL,
  amount            numeric NOT NULL,
  reason            text    NOT NULL,        -- late_data, rating_correction, goodwill
  applied_invoice_id uuid   REFERENCES invoices(id),   -- null until it is applied
  created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS  invoice_status_history (
  id         bigserial PRIMARY KEY,
  invoice_id uuid        NOT NULL REFERENCES invoices(id),
  from_status text,
  to_status  text        NOT NULL,
  at         timestamptz NOT NULL DEFAULT now(),
  actor      text        NOT NULL,
  trace_id   text
);

CREATE SEQUENCE IF NOT EXISTS invoice_number_seq;   -- invoice numbers; gaps are possible and acceptable


`
