package migrations

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createVacancySourcesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "vacancy_sources", func(table *schema.Blueprint) {
		table.ID()
		table.String("provider")
		table.String("board_slug")
		table.String("company_name")
		table.String("default_category").Default("tech")
		table.Boolean("is_active").Default(true)
		table.Timestamp("last_synced_at").Nullable()
		table.Text("last_error").Nullable()
		table.Timestamps()

		table.Unique("provider", "board_slug")
		table.Index("is_active", "id")
	}); err != nil {
		return err
	}

	now := time.Now().UTC()
	defaults := []db.Values{
		{
			"provider":         "greenhouse",
			"board_slug":       "stripe",
			"company_name":     "Stripe",
			"default_category": "tech",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "lever",
			"board_slug":       "binance",
			"company_name":     "Binance",
			"default_category": "tech",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "ashby",
			"board_slug":       "linear",
			"company_name":     "Linear",
			"default_category": "tech",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
	}

	for _, row := range defaults {
		if err := db.Table("vacancy_sources").Insert(ctx, row); err != nil {
			return err
		}
	}

	return nil
}
