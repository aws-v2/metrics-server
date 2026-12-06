package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"metrics-gateway/application"
	"metrics-gateway/internal/billing"
	"metrics-gateway/internal/usage"
)

// ListInvoices returns a user's invoices, newest first.
func (r *PostgresRepository) ListInvoices(ctx context.Context, userID string) ([]application.InvoiceResponse, error) {
	invoices := make([]application.InvoiceResponse, 0)
	query := `
		SELECT id, number, TO_CHAR(date, 'YYYY-MM-DD') AS date, amount_minor, currency,
		       status, pdf_url, hosted_url
		FROM invoices
		WHERE user_id = $1
		ORDER BY date DESC, number DESC`
	err := r.db.SelectContext(ctx, &invoices, query, userID)
	return invoices, err
}

// GetInvoice returns an invoice only when it belongs to the requesting user.
func (r *PostgresRepository) GetInvoice(ctx context.Context, userID, invoiceID string) (application.InvoiceResponse, error) {
	var invoice application.InvoiceResponse
	query := `
		SELECT id, number, TO_CHAR(date, 'YYYY-MM-DD') AS date, amount_minor, currency,
		       status, pdf_url, hosted_url
		FROM invoices
		WHERE user_id = $1 AND id = $2`
	err := r.db.GetContext(ctx, &invoice, query, userID, invoiceID)
	return invoice, err
}

func (r *PostgresRepository) LoadUsageForPeriod(ctx context.Context, tenantID string, start, end time.Time) ([]usage.Record, error) {
	records := make([]usage.Record, 0)
	err := r.db.SelectContext(ctx, &records, `
		SELECT event_id, owner_id, resource_id, occurred_at, service, metric,
		       billable_quantity, billable_unit, source_event
		FROM usage_records
		WHERE owner_id = $1 AND occurred_at >= $2 AND occurred_at < $3
		ORDER BY occurred_at, event_id`,
		tenantID, start, end,
	)
	return records, err
}

func (r *PostgresRepository) FindCompletedBillingRun(ctx context.Context, tenantID string, start, end time.Time) (string, bool, error) {
	var runID string
	err := r.db.GetContext(ctx, &runID, `
		SELECT id FROM billing_runs
		WHERE tenant_id = $1 AND period_start = $2::date
		  AND period_end = $3::date AND status = 'completed'`,
		tenantID, start, end,
	)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return runID, true, nil
}

func (r *PostgresRepository) LoadPricingRules(ctx context.Context, start, end time.Time) ([]billing.PricingRule, error) {
	rules := make([]billing.PricingRule, 0)
	err := r.db.SelectContext(ctx, &rules, `
		SELECT id, service, metric, unit, unit_price::text AS unit_price,
		       btrim(currency) AS currency, effective_at, expires_at,
		       dimension_filters::text AS dimension_filters_json
		FROM pricing_rules
		WHERE enabled AND effective_at < $2
		  AND (expires_at IS NULL OR expires_at > $1)
		ORDER BY service, metric, unit, effective_at`,
		start, end,
	)
	return rules, err
}

func (r *PostgresRepository) LoadChargesForRun(ctx context.Context, runID string) ([]billing.Charge, error) {
	charges := make([]billing.Charge, 0)
	err := r.db.SelectContext(ctx, &charges, `
		SELECT id, tenant_id, resource_id, service, metric, quantity::double precision AS quantity,
		       unit, unit_price::text AS unit_price, btrim(currency) AS currency,
		       amount_minor, pricing_rule_id, description
		FROM charges
		WHERE billing_run_id = $1
		ORDER BY currency, resource_id, service, metric, id`,
		runID,
	)
	return charges, err
}

func (r *PostgresRepository) CreateOrGetInvoice(
	ctx context.Context,
	invoice application.InvoiceDocument,
	charges []billing.Charge,
) (application.InvoiceDocument, error) {
	for _, charge := range charges {
		if charge.TenantID != invoice.TenantID || charge.Currency != invoice.Currency {
			return application.InvoiceDocument{}, fmt.Errorf("invoice charge tenant or currency does not match")
		}
	}
	var existingID string
	err := r.db.GetContext(ctx, &existingID, `
		SELECT id FROM invoices
		WHERE user_id = $1 AND billing_period_start = $2::date
		  AND billing_period_end = $3::date AND currency = $4`,
		invoice.TenantID, invoice.PeriodStart, invoice.PeriodEnd, invoice.Currency,
	)
	if err == nil {
		return r.loadInvoiceDocument(ctx, existingID)
	}
	if err != sql.ErrNoRows {
		return application.InvoiceDocument{}, fmt.Errorf("check existing invoice: %w", err)
	}

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("begin invoice transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var sequence int64
	if err := tx.GetContext(ctx, &sequence, `SELECT nextval('invoice_number_seq')`); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("allocate invoice number: %w", err)
	}
	now := time.Now().UTC()
	number := fmt.Sprintf("INV-%04d-%03d", now.Year(), sequence)
	dueDate := any(nil)
	if invoice.DueDate != nil {
		dueDate = invoice.DueDate
	}
	var invoiceID string
	err = tx.GetContext(ctx, &invoiceID, `
		INSERT INTO invoices (
			user_id, number, date, amount_minor, currency, status,
			billing_period_start, billing_period_end, subtotal_minor, tax_minor,
			total_due_minor, tax_rate_basis_points, due_date, finalized_at
		) VALUES (
			$1, $2, $3::date, $4, $5, 'finalized',
			$6::date, $7::date, $8, 0, $4, 0, $9::date, $10
		)
		ON CONFLICT (user_id, billing_period_start, billing_period_end, currency)
			WHERE billing_period_start IS NOT NULL AND billing_period_end IS NOT NULL
		DO NOTHING
		RETURNING id`,
		invoice.TenantID, number, now, invoice.TotalDueMinor, invoice.Currency,
		invoice.PeriodStart, invoice.PeriodEnd, invoice.SubtotalMinor, dueDate, now,
	)
	if err == sql.ErrNoRows {
		if err := tx.Commit(); err != nil {
			return application.InvoiceDocument{}, fmt.Errorf("commit duplicate invoice lookup: %w", err)
		}
		if err := r.db.GetContext(ctx, &existingID, `
			SELECT id FROM invoices
			WHERE user_id = $1 AND billing_period_start = $2::date
			  AND billing_period_end = $3::date AND currency = $4`,
			invoice.TenantID, invoice.PeriodStart, invoice.PeriodEnd, invoice.Currency,
		); err != nil {
			return application.InvoiceDocument{}, fmt.Errorf("load concurrently created invoice: %w", err)
		}
		return r.loadInvoiceDocument(ctx, existingID)
	}
	if err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("create invoice: %w", err)
	}

	for _, charge := range charges {
		quantity := strconv.FormatFloat(charge.Quantity, 'f', 12, 64)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO invoice_items (
				invoice_id, charge_id, description, quantity, unit, unit_price,
				currency, amount_minor
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			invoiceID, charge.ID, charge.Description, quantity, charge.Unit,
			charge.UnitPrice, charge.Currency, charge.AmountMinor,
		); err != nil {
			return application.InvoiceDocument{}, fmt.Errorf("insert invoice item for charge %s: %w", charge.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("commit invoice: %w", err)
	}
	return r.loadInvoiceDocument(ctx, invoiceID)
}

func (r *PostgresRepository) loadInvoiceDocument(ctx context.Context, invoiceID string) (application.InvoiceDocument, error) {
	var row struct {
		ID             string         `db:"id"`
		Number         string         `db:"number"`
		TenantID       string         `db:"tenant_id"`
		PeriodStart    string         `db:"period_start"`
		PeriodEnd      string         `db:"period_end"`
		IssueDate      string         `db:"issue_date"`
		DueDate        sql.NullString `db:"due_date"`
		Currency       string         `db:"currency"`
		Status         string         `db:"status"`
		DeliveryStatus string         `db:"delivery_status"`
		SubtotalMinor  int64          `db:"subtotal_minor"`
		TaxMinor       int64          `db:"tax_minor"`
		TotalDueMinor  int64          `db:"total_due_minor"`
	}
	err := r.db.GetContext(ctx, &row, `
		SELECT id, number, user_id AS tenant_id,
		       to_char(billing_period_start, 'YYYY-MM-DD') AS period_start,
		       to_char(billing_period_end, 'YYYY-MM-DD') AS period_end,
		       to_char(date, 'YYYY-MM-DD') AS issue_date,
		       to_char(due_date, 'YYYY-MM-DD') AS due_date,
		       btrim(currency) AS currency, status, delivery_status,
		       subtotal_minor, tax_minor, total_due_minor
		FROM invoices WHERE id = $1`,
		invoiceID,
	)
	if err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("load invoice %s: %w", invoiceID, err)
	}
	invoice := application.InvoiceDocument{
		ID: row.ID, Number: row.Number, TenantID: row.TenantID,
		Currency: row.Currency, Status: row.Status, DeliveryStatus: row.DeliveryStatus,
		SubtotalMinor: row.SubtotalMinor, TaxMinor: row.TaxMinor, TotalDueMinor: row.TotalDueMinor,
	}
	if invoice.PeriodStart, err = time.Parse("2006-01-02", row.PeriodStart); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("parse invoice period start: %w", err)
	}
	if invoice.PeriodEnd, err = time.Parse("2006-01-02", row.PeriodEnd); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("parse invoice period end: %w", err)
	}
	if invoice.IssueDate, err = time.Parse("2006-01-02", row.IssueDate); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("parse invoice issue date: %w", err)
	}
	if row.DueDate.Valid {
		dueDate, parseErr := time.Parse("2006-01-02", row.DueDate.String)
		if parseErr != nil {
			return application.InvoiceDocument{}, fmt.Errorf("parse invoice due date: %w", parseErr)
		}
		invoice.DueDate = &dueDate
	}
	invoice.Items = make([]application.InvoiceItem, 0)
	if err := r.db.SelectContext(ctx, &invoice.Items, `
		SELECT description, quantity::double precision AS quantity, unit,
		       unit_price::text AS unit_price, btrim(currency) AS currency, amount_minor
		FROM invoice_items WHERE invoice_id = $1 ORDER BY id`,
		invoiceID,
	); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("load invoice items: %w", err)
	}
	return invoice, nil
}

func (r *PostgresRepository) RecordInvoiceDelivery(
	ctx context.Context,
	tenantID, invoiceID string,
	success bool,
	deliveryError string,
) (application.InvoiceDocument, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("begin invoice delivery transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var invoiceStatus, deliveryStatus string
	if err := tx.QueryRowxContext(ctx, `
		SELECT status, delivery_status FROM invoices
		WHERE user_id = $1 AND id = $2
		FOR UPDATE`,
		tenantID, invoiceID,
	).Scan(&invoiceStatus, &deliveryStatus); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("load invoice for delivery receipt: %w", err)
	}
	if invoiceStatus == "void" {
		return application.InvoiceDocument{}, fmt.Errorf("cannot record delivery for a void invoice")
	}
	if invoiceStatus != "paid" && deliveryStatus != "delivered" {
		if success {
			if _, err := tx.ExecContext(ctx, `
				UPDATE invoices
				SET status = CASE WHEN status = 'finalized' THEN 'pending_payment' ELSE status END,
				    delivery_status = 'delivered',
				    delivery_attempted_at = now(),
				    delivered_at = COALESCE(delivered_at, now()),
				    delivery_error = ''
				WHERE id = $1`,
				invoiceID,
			); err != nil {
				return application.InvoiceDocument{}, fmt.Errorf("mark invoice delivered: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO payment_attempts (invoice_id, amount_minor, currency, status)
				SELECT id, total_due_minor, currency, 'pending'
				FROM invoices WHERE id = $1 AND status = 'pending_payment'
				ON CONFLICT (invoice_id) WHERE status IN ('pending', 'processing') DO NOTHING`,
				invoiceID,
			); err != nil {
				return application.InvoiceDocument{}, fmt.Errorf("create pending payment attempt: %w", err)
			}
		} else {
			if _, err := tx.ExecContext(ctx, `
				UPDATE invoices
				SET delivery_status = 'failed',
				    delivery_attempted_at = now(),
				    delivery_error = $2
				WHERE id = $1`,
				invoiceID, deliveryError,
			); err != nil {
				return application.InvoiceDocument{}, fmt.Errorf("record failed invoice delivery: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return application.InvoiceDocument{}, fmt.Errorf("commit invoice delivery receipt: %w", err)
	}
	return r.loadInvoiceDocument(ctx, invoiceID)
}

func (r *PostgresRepository) PersistBillingRun(
	ctx context.Context,
	tenantID string,
	start, end time.Time,
	charges []billing.Charge,
) (string, bool, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return "", false, fmt.Errorf("begin billing transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `
		INSERT INTO billing_runs (tenant_id, period_start, period_end, status)
		VALUES ($1, $2::date, $3::date, 'processing')
		ON CONFLICT (tenant_id, period_start, period_end) DO NOTHING`,
		tenantID, start, end,
	)
	if err != nil {
		return "", false, fmt.Errorf("create billing run: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return "", false, fmt.Errorf("check billing run insert: %w", err)
	}
	if inserted == 0 {
		var existing struct {
			ID     string `db:"id"`
			Status string `db:"status"`
		}
		if err := tx.GetContext(ctx, &existing, `
			SELECT id, status FROM billing_runs
			WHERE tenant_id = $1 AND period_start = $2::date AND period_end = $3::date`,
			tenantID, start, end,
		); err != nil {
			return "", false, fmt.Errorf("load existing billing run: %w", err)
		}
		if existing.Status != "completed" {
			return "", false, fmt.Errorf("existing billing run %s is %s", existing.ID, existing.Status)
		}
		if err := tx.Commit(); err != nil {
			return "", false, fmt.Errorf("commit duplicate billing run check: %w", err)
		}
		return existing.ID, false, nil
	}

	var runID string
	if err := tx.GetContext(ctx, &runID, `
		SELECT id FROM billing_runs
		WHERE tenant_id = $1 AND period_start = $2::date AND period_end = $3::date`,
		tenantID, start, end,
	); err != nil {
		return "", false, fmt.Errorf("load billing run ID: %w", err)
	}
	for _, charge := range charges {
		quantity := strconv.FormatFloat(charge.Quantity, 'f', 12, 64)
		dimensionsJSON, err := json.Marshal(charge.PricingDimensions)
		if err != nil {
			return "", false, fmt.Errorf("encode charge pricing dimensions: %w", err)
		}
		var chargeID string
		if err := tx.GetContext(ctx, &chargeID, `
			INSERT INTO charges (
				billing_run_id, tenant_id, resource_id, service, metric, quantity,
				unit, unit_price, currency, amount_minor, pricing_rule_id, pricing_dimensions, description
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13)
			RETURNING id`,
			runID, charge.TenantID, charge.ResourceID, charge.Service, charge.Metric,
			quantity, charge.Unit, charge.UnitPrice, charge.Currency, charge.AmountMinor,
			charge.PricingRuleID, string(dimensionsJSON), charge.Description,
		); err != nil {
			return "", false, fmt.Errorf("insert charge for %s/%s: %w", charge.Service, charge.Metric, err)
		}
		for _, eventID := range charge.UsageEventIDs {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO charge_usage (event_id, charge_id, quantity)
				SELECT event_id, $2, billable_quantity
				FROM usage_records WHERE event_id = $1`,
				eventID, chargeID,
			); err != nil {
				return "", false, fmt.Errorf("link usage event %s to charge: %w", eventID, err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE billing_runs SET status = 'completed', completed_at = now() WHERE id = $1`,
		runID,
	); err != nil {
		return "", false, fmt.Errorf("complete billing run: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", false, fmt.Errorf("commit billing run: %w", err)
	}
	return runID, true, nil
}
