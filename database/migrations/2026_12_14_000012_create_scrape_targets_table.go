package migrations

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createScrapeTargetsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "scrape_targets", func(table *schema.Blueprint) {
		table.ID()
		table.String("query")
		table.String("location").Default("")
		table.String("country_code").Nullable()
		table.String("workplace_type").Nullable()
		table.String("category").Nullable()
		table.String("target_key").Unique()
		table.Boolean("is_baseline").Default(false)
		table.Integer("demand_count").Default(1)
		table.Integer("cooldown_hours").Default(12)
		table.String("status").Default("active")
		table.Timestamp("last_requested_at")
		table.Timestamp("last_synced_at").Nullable()
		table.Timestamp("next_sync_at").Nullable()
		table.Text("last_error").Nullable()
		table.Timestamps()

		table.Index("status", "next_sync_at")
	}); err != nil {
		return err
	}

	now := time.Now().UTC()
	sources := []db.Values{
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
	}

	for _, row := range sources {
		exists, err := db.Table("vacancy_sources").
			WhereEq("provider", row["provider"]).
			WhereEq("board_slug", row["board_slug"]).
			Exists(ctx)
		if err != nil {
			return err
		}
		if !exists {
			if err := db.Table("vacancy_sources").Insert(ctx, row); err != nil {
				return err
			}
		}
	}

	baselines := []db.Values{
		{
			"query":             "software engineer",
			"location":          "Indonesia",
			"country_code":      "ID",
			"category":          "tech",
			"target_key":        "software engineer|ID||tech",
			"is_baseline":       true,
			"demand_count":      1,
			"cooldown_hours":    12,
			"status":            "paused",
			"last_requested_at": now,
			"created_at":        now,
			"updated_at":        now,
		},
		{
			"query":             "marketing",
			"location":          "Jakarta",
			"country_code":      "ID",
			"category":          "marketing",
			"target_key":        "marketing|ID||marketing",
			"is_baseline":       true,
			"demand_count":      1,
			"cooldown_hours":    12,
			"status":            "paused",
			"last_requested_at": now,
			"created_at":        now,
			"updated_at":        now,
		},
		{
			"query":             "finance",
			"location":          "Jakarta",
			"country_code":      "ID",
			"category":          "finance",
			"target_key":        "finance|ID||finance",
			"is_baseline":       true,
			"demand_count":      1,
			"cooldown_hours":    12,
			"status":            "paused",
			"last_requested_at": now,
			"created_at":        now,
			"updated_at":        now,
		},
		{
			"query":             "remote",
			"location":          "Worldwide",
			"workplace_type":    "Remote",
			"category":          "general",
			"target_key":        "remote||Remote|general",
			"is_baseline":       true,
			"demand_count":      1,
			"cooldown_hours":    12,
			"status":            "paused",
			"last_requested_at": now,
			"created_at":        now,
			"updated_at":        now,
		},
	}

	for _, row := range baselines {
		if err := db.Table("scrape_targets").Insert(ctx, row); err != nil {
			return err
		}
	}

	return nil
}
