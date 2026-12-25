package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createCVAuditsTable(ctx context.Context) error {
	return schema.Create(ctx, "cv_audits", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("vacancy_id").Nullable().References("vacancies").NullOnDelete()
		table.ForeignID("cv_document_id").Nullable().References("cv_documents").NullOnDelete()
		table.Integer("cv_version").Nullable()
		table.String("cv_title").Nullable()
		table.String("vacancy_title").Nullable()
		table.String("vacancy_company").Nullable()
		table.JSONB("applied_indices").Nullable()
		table.Integer("applied_cv_version").Nullable()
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
