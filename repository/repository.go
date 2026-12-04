package repository

import "github.com/jmoiron/sqlx"

// PostgresRepository provides invoice persistence.
type PostgresRepository struct {
	db *sqlx.DB
}

// NewPostgresRepository creates a repository backed by PostgreSQL.
func NewPostgresRepository(db *sqlx.DB) *PostgresRepository {
	return &PostgresRepository{db: db}
}
