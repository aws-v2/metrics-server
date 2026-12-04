package postgres

// Schema defines the invoice table used by the billing service.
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
`
