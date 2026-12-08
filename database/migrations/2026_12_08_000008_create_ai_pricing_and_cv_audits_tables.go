package migrations

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createAIPricingAndCVAuditsTables(ctx context.Context) error {
	if err := schema.Create(ctx, "ai_model_pricing", func(table *schema.Blueprint) {
		table.ID()
		table.String("slug").Unique()
		table.String("model_id")
		table.JSONB("fallback_models").Default("[]")
		table.String("display_name")
		table.String("tier").Default("standard")
		table.String("min_plan_slug").Default("free")
		table.BigInteger("input_micro_usd_per_1m")
		table.BigInteger("cached_input_micro_usd_per_1m").Default(0)
		table.BigInteger("output_micro_usd_per_1m")
		table.Integer("max_context_tokens")
		table.Integer("max_output_tokens").Default(1500)
		table.Integer("markup_bps").Default(2500)
		table.Boolean("supports_json_schema").Default(true)
		table.Boolean("is_active").Default(true)
		table.Timestamps()

		table.Index("tier", "is_active")
	}); err != nil {
		return err
	}

	now := time.Now().UTC()
	seedModels := []db.Values{
		{
			"slug":                          "standard-audit",
			"model_id":                      "openai/gpt-4o-mini",
			"fallback_models":               db.NewJSON([]string{"google/gemini-2.5-flash"}),
			"display_name":                  "Standard AI Review",
			"tier":                          "standard",
			"min_plan_slug":                 "free",
			"input_micro_usd_per_1m":        int64(150_000),
			"cached_input_micro_usd_per_1m": int64(75_000),
			"output_micro_usd_per_1m":       int64(600_000),
			"max_context_tokens":            128000,
			"max_output_tokens":             1500,
			"markup_bps":                    2500,
			"supports_json_schema":          true,
			"is_active":                     true,
			"created_at":                    now,
			"updated_at":                    now,
		},
		{
			"slug":                          "deep-audit",
			"model_id":                      "anthropic/claude-3.5-sonnet",
			"fallback_models":               db.NewJSON([]string{"openai/gpt-4o"}),
			"display_name":                  "Deep Pro AI Review",
			"tier":                          "deep",
			"min_plan_slug":                 "pro",
			"input_micro_usd_per_1m":        int64(3_000_000),
			"cached_input_micro_usd_per_1m": int64(300_000),
			"output_micro_usd_per_1m":       int64(15_000_000),
			"max_context_tokens":            200000,
			"max_output_tokens":             2000,
			"markup_bps":                    2500,
			"supports_json_schema":          true,
			"is_active":                     true,
			"created_at":                    now,
			"updated_at":                    now,
		},
	}

	for _, row := range seedModels {
		if err := db.Table("ai_model_pricing").Insert(ctx, row); err != nil {
			return err
		}
	}

	return schema.Create(ctx, "cv_audits", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("vacancy_id").Nullable().References("vacancies").NullOnDelete()
		table.BigInteger("hold_id").Nullable()
		table.String("tier")
		table.String("model_used")
		table.String("idempotency_key").Nullable()
		table.JSONB("result")
		table.BigInteger("prompt_tokens").Default(0)
		table.BigInteger("completion_tokens").Default(0)
		table.BigInteger("cached_tokens").Default(0)
		table.BigInteger("cost_micro_usd").Default(0)
		table.Timestamps()

		table.Unique("user_id", "idempotency_key")
		table.Index("user_id", "id")
	})
}
