package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPipelineItemsTable(ctx context.Context) error {
	return schema.Create(ctx, "pipeline_items", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("vacancy_id").References("vacancies").CascadeOnDelete()
		table.String("stage").Default("shortlisted")
		table.String("applied_date").Nullable()
		table.String("next_interview_date").Nullable()
		table.JSONB("notes").Default("[]")
		table.Integer("ats_score").Nullable()
		table.JSONB("email_draft").Nullable()
		table.Timestamps()

		table.Unique("user_id", "vacancy_id")
		table.Index("user_id", "stage", "updated_at")
	})
}
