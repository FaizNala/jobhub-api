package migrations

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createBillingLedgerAndPaymentsTables(ctx context.Context) error {
	if err := schema.Alter(ctx, "plans", func(table *schema.Blueprint) {
		table.BigInteger("price_cents").Default(0)
		table.String("currency").Default("USD")
		table.Text("description").Nullable()
		table.JSONB("features").Default("[]")
	}); err != nil {
		return err
	}

	now := time.Now().UTC()
	if _, err := db.Table("plans").WhereEq("slug", "free").Update(ctx, db.Values{
		"price_cents": int64(0),
		"currency":    "USD",
		"description": "Core job discovery, application pipeline tracker, and deterministic ATS score.",
		"features":    db.NewJSON([]string{"Unlimited curated jobs feed", "Kanban pipeline tracker", "CV Studio & free ATS match"}),
		"updated_at":  now,
	}); err != nil {
		return err
	}
	if _, err := db.Table("plans").WhereEq("slug", "pro").Update(ctx, db.Values{
		"price_cents": int64(1900),
		"currency":    "USD",
		"description": "Full platform-managed AI credits, deep resume tailoring, and autonomous Hunter scouting.",
		"features":    db.NewJSON([]string{"$5 monthly AI credit allowance", "64k context window", "Deep CV AI audit & Hunter copilot"}),
		"updated_at":  now,
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "credit_holds", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("wallet_id").References("credit_wallets").CascadeOnDelete()
		table.String("reference_type")
		table.String("reference_id")
		table.BigInteger("held_micro_usd")
		table.BigInteger("settled_micro_usd").Default(0)
		table.String("status").Default("held")
		table.Timestamp("expires_at")
		table.Timestamps()

		table.Index("status", "expires_at")
		table.Index("user_id", "created_at")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "credit_ledger", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("wallet_id").References("credit_wallets").CascadeOnDelete()
		table.String("bucket")
		table.BigInteger("delta_micro_usd")
		table.BigInteger("balance_after_micro_usd")
		table.String("entry_type")
		table.String("reference_type")
		table.String("reference_id")
		table.JSONB("metadata").Default("{}")
		table.Timestamp("created_at").UseCurrent()

		table.Index("user_id", "id")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "topup_packages", func(table *schema.Blueprint) {
		table.ID()
		table.String("slug").Unique()
		table.String("name")
		table.Text("description").Nullable()
		table.BigInteger("price_cents")
		table.String("currency").Default("USD")
		table.BigInteger("credit_micro_usd")
		table.Boolean("is_active").Default(true)
		table.Integer("sort_order").Default(0)
		table.Timestamps()
	}); err != nil {
		return err
	}

	if err := db.Table("topup_packages").Insert(ctx,
		db.Values{
			"slug":             "starter-pack",
			"name":             "Starter Pack",
			"description":      "5,000 non-expiring AI credits ($5.00 value) for deep CV audits.",
			"price_cents":      int64(500),
			"currency":         "USD",
			"credit_micro_usd": int64(5_000_000),
			"is_active":        true,
			"sort_order":       1,
			"created_at":       now,
			"updated_at":       now,
		},
		db.Values{
			"slug":             "growth-pack",
			"name":             "Growth Pack",
			"description":      "15,000 non-expiring AI credits ($15.00 value) for active interview loops.",
			"price_cents":      int64(1200),
			"currency":         "USD",
			"credit_micro_usd": int64(15_000_000),
			"is_active":        true,
			"sort_order":       2,
			"created_at":       now,
			"updated_at":       now,
		},
		db.Values{
			"slug":             "scale-pack",
			"name":             "Scale Pack",
			"description":      "50,000 non-expiring AI credits ($50.00 value) for heavy autonomous hunting.",
			"price_cents":      int64(3500),
			"currency":         "USD",
			"credit_micro_usd": int64(50_000_000),
			"is_active":        true,
			"sort_order":       3,
			"created_at":       now,
			"updated_at":       now,
		},
	); err != nil {
		return err
	}

	return schema.Create(ctx, "payment_transactions", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("kind")
		table.BigInteger("target_id")
		table.String("provider")
		table.String("external_order_id").Unique()
		table.String("idempotency_key").Unique()
		table.BigInteger("amount_cents")
		table.String("currency").Default("USD")
		table.String("status").Default("pending")
		table.Text("checkout_url").Nullable()
		table.JSONB("raw_payload").Default("{}")
		table.Timestamp("paid_at").Nullable()
		table.Timestamps()

		table.Index("user_id", "created_at")
	})
}
