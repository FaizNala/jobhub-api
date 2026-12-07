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
			"is_active":                   true,
			"created_at":                  now,
			"updated_at":                  now,
		},
		db.Values{
			"slug":                        "pro",
			"name":                        "Pro",
			"monthly_allowance_micro_usd": int64(5_000_000),
			"max_context_tokens":          64000,
			"is_active":                   true,
			"created_at":                  now,
			"updated_at":                  now,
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
