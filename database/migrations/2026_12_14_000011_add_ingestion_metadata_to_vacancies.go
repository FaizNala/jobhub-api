package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIngestionMetadataToVacancies(ctx context.Context) error {
	return schema.Alter(ctx, "vacancies", func(table *schema.Blueprint) {
		table.String("country_code").Nullable()
		table.BigInteger("salary_min").Nullable()
		table.BigInteger("salary_max").Nullable()
		table.String("salary_currency").Nullable()
		table.String("salary_period").Nullable()
		table.String("apply_email").Nullable()
		table.String("dedupe_hash").Nullable()
		table.Timestamp("last_seen_at").Nullable()

		table.Index("country_code")
		table.Index("dedupe_hash")
		table.Index("last_seen_at")
	})
}
