package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createVacanciesTable(ctx context.Context) error {
	return schema.Create(ctx, "vacancies", func(table *schema.Blueprint) {
		table.ID()
		table.String("title")
		table.String("company")
		table.String("company_initial").Default("")
		table.String("location")
		table.String("workplace_type")
		table.String("employment_type")
		table.String("salary")
		table.String("category")
		table.JSONB("tags").Default("[]")
		table.String("card_variant").Default("default")
		table.String("brand_color").Nullable()
		table.Boolean("is_featured").Default(false)
		table.JSONB("interview_stages").Default("[]")
		table.Text("description").Nullable()
		table.JSONB("requirements").Default("[]")
		table.String("posted_at").Nullable()
		table.String("source_provider").Default("manual")
		table.String("external_id").Nullable()
		table.Text("raw_url").Nullable()
		table.String("country_code").Nullable()
		table.BigInteger("salary_min").Nullable()
		table.BigInteger("salary_max").Nullable()
		table.String("salary_currency").Nullable()
		table.String("salary_period").Nullable()
		table.String("apply_email").Nullable()
		table.String("dedupe_hash").Nullable()
		table.Timestamp("last_seen_at").Nullable()
		table.Integer("hydration_attempts").Default(0)
		table.Timestamp("hydration_next_at").Nullable()
		table.Boolean("is_active").Default(true)
		table.Timestamps()

		table.Index("is_active", "category", "id")
		table.Index("workplace_type")
		table.Index("country_code")
		table.Index("dedupe_hash")
		table.Index("last_seen_at")
		table.Index("hydration_attempts", "hydration_next_at")
		table.Unique("source_provider", "external_id")
		table.FullText("title", "company", "location")
	})
}
