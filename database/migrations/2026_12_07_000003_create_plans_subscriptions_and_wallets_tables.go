package migrations

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createPlansSubscriptionsAndWalletsTables(ctx context.Context) error {
	if err := schema.Create(ctx, "plans", func(table *schema.Blueprint) {
		table.ID()
		table.String("slug").Unique()
		table.String("name")
		table.BigInteger("monthly_allowance_micro_usd").Default(0)
		table.Integer("max_context_tokens").Default(16000)
		table.BigInteger("price_cents").Default(0)
		table.String("currency").Default("USD")
		table.Text("description").Nullable()
		table.JSONB("features").Default("[]")
		table.JSONB("entitlements").Default("{}")
		table.Boolean("is_active").Default(true)
		table.Timestamps()
	}); err != nil {
		return err
	}

	now := time.Now().UTC()
	if err := db.Table("plans").Insert(ctx,
		db.Values{
			"slug":                        "free",
			"name":                        "Free",
			"monthly_allowance_micro_usd": int64(0),
			"max_context_tokens":          16000,
			"price_cents":                 int64(0),
			"currency":                    "USD",
			"description":                 "Core job discovery, application pipeline tracker, and deterministic ATS score.",
			"features":                    db.NewJSON([]string{"10 curated Match Deck roles/day", "Kanban pipeline tracker", "CV Studio & free ATS match"}),
			"entitlements": db.NewJSON(map[string]any{
				"max_base_cvs":      1,
				"allowed_templates": []string{"classic_ats"},
				"multi_cv_matching": false,
				"daily_deck_limit":  10,
			}),
			"is_active":  true,
			"created_at": now,
			"updated_at": now,
		},
		db.Values{
			"slug":                        "pro",
			"name":                        "Pro",
			"monthly_allowance_micro_usd": int64(5_000_000),
			"max_context_tokens":          64000,
			"price_cents":                 int64(1900),
			"currency":                    "USD",
			"description":                 "Full platform-managed AI credits, deep resume tailoring, and autonomous Hunter scouting.",
			"features":                    db.NewJSON([]string{"$5 monthly AI credit allowance", "50 curated Match Deck roles/day across 5 CVs", "64k context window", "Deep CV AI audit & Hunter copilot"}),
			"entitlements": db.NewJSON(map[string]any{
				"max_base_cvs":      5,
				"allowed_templates": []string{"classic_ats", "modern_executive", "compact_technical", "editorial_clean"},
				"multi_cv_matching": true,
				"daily_deck_limit":  50,
			}),
			"is_active":  true,
			"created_at": now,
			"updated_at": now,
		},
	); err != nil {
		return err
	}

	if err := schema.Create(ctx, "user_subscriptions", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("plan_id").Constrained()
		table.String("status").Default("active")
		table.Timestamp("current_period_start")
		table.Timestamp("current_period_end")
		table.Timestamps()

		table.Unique("user_id")
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "credit_wallets", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.BigInteger("monthly_allowance_micro_usd").Default(0)
		table.BigInteger("topup_balance_micro_usd").Default(0)
		table.BigInteger("reserved_micro_usd").Default(0)
		table.Timestamps()

		table.Unique("user_id")
	})
}
