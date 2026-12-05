package migrations

import (
	"context"

	"go.laravel.com/db"
)

func enablePostgresExtensions(ctx context.Context) error {
	// Create pgcrypto extension for gen_random_uuid()
	if _, err := db.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pgcrypto`); err != nil {
		return err
	}

	// Create pgvector extension for vector column type
	if _, err := db.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		return err
	}

	return nil
}
