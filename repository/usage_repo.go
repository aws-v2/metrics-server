package repository

import (
	"context"
	"fmt"

	"metrics-gateway/internal/usage"
)

// IngestUsage inserts a normalized usage record once. Existing event IDs are
// accepted only when they represent the same JSON event.
func (r *PostgresRepository) IngestUsage(ctx context.Context, record usage.Record) (bool, error) {
	result, err := r.db.ExecContext(ctx, `
		INSERT INTO usage_records (
			event_id, schema_version, service, source_service, owner_id, resource_id,
			occurred_at, metric, metric_type, source_quantity, source_unit,
			billable_quantity, billable_unit, source_event
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14::jsonb
		)
		ON CONFLICT (event_id) DO NOTHING`,
		record.EventID, record.SchemaVersion, record.Service, record.SourceService,
		record.OwnerID, record.ResourceID, record.OccurredAt, record.Metric, record.MetricType,
		record.SourceQuantity, record.SourceUnit, record.BillableQty,
		record.BillableUnit, string(record.SourceEvent),
	)
	if err != nil {
		return false, fmt.Errorf("insert usage record: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check usage insert result: %w", err)
	}
	if inserted == 1 {
		return true, nil
	}

	var sameEvent bool
	err = r.db.GetContext(ctx, &sameEvent, `
		SELECT source_event = $2::jsonb
		FROM usage_records
		WHERE event_id = $1`,
		record.EventID, string(record.SourceEvent),
	)
	if err != nil {
		return false, fmt.Errorf("check duplicate usage event: %w", err)
	}
	if !sameEvent {
		return false, usage.ErrEventIDConflict
	}
	return false, nil
}
