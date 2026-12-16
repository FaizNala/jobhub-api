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
		{
			"provider":         "greenhouse",
			"board_slug":       "xendit",
			"company_name":     "Xendit",
			"default_category": "tech",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "remotive",
			"board_slug":       "all",
			"company_name":     "Remotive",
			"default_category": "general",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "himalayas",
			"board_slug":       "all",
			"company_name":     "Himalayas",
			"default_category": "general",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "greenhouse",
			"board_slug":       "flip",
			"company_name":     "Flip",
			"default_category": "tech",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "lever",
			"board_slug":       "ninjavan",
			"company_name":     "Ninja Van",
			"default_category": "operations",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "workable",
			"board_slug":       "amartha",
			"company_name":     "Amartha",
			"default_category": "finance",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "workable",
			"board_slug":       "ajaib",
			"company_name":     "Ajaib",
			"default_category": "finance",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "smartrecruiters",
			"board_slug":       "Grab:id",
			"company_name":     "Grab",
			"default_category": "tech",
			"is_active":        false,
			"created_at":       now,
			"updated_at":       now,
		},
		{
			"provider":         "smartrecruiters",
			"board_slug":       "BoschGroup:id",
			"company_name":     "Bosch Indonesia",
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
