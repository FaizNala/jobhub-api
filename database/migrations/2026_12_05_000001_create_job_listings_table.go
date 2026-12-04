package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createJobListingsTable(ctx context.Context) error {
	return schema.Create(ctx, "job_listings", func(table *schema.Blueprint) {
		table.ID()
		table.String("title")
		table.String("company")
		table.String("location")
		table.String("employment_type").Default("full_time")
		table.String("status").Default("open")
		table.Text("description").Nullable()
		table.Integer("salary_min").Nullable()
		table.Integer("salary_max").Nullable()
		table.Boolean("is_remote").Default(false)
		table.Timestamps()

		table.Index("status", "created_at")
	})
}
