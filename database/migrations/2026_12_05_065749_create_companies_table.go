package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createCompaniesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "companies", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.String("name")
		table.String("domain").Unique().Nullable()
		table.String("logo_url").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "companies", "created_at", "updated_at"); err != nil {
		return err
	}

	return nil
}
