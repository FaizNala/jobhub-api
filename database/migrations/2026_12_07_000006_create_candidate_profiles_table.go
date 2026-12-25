package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createCandidateProfilesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "candidate_profiles", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Unique().Constrained().CascadeOnDelete()
		table.String("full_name").Default("")
		table.String("location").Default("")
		table.JSONB("contact").Nullable()
		table.JSONB("preferences").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "cv_documents", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("kind").Default("base")
		table.String("title").Default("")
		table.String("target_role").Default("")
		table.String("seniority").Nullable()
		table.BigInteger("salary_min_override").Nullable()
		table.JSONB("workplace_types_override").Nullable()
		table.Boolean("is_primary").Default(false)
		table.Boolean("include_in_matching").Default(true)
		table.String("template_id").Default("classic_ats")
		table.JSONB("contact_override").Nullable()
		table.ForeignID("target_vacancy_id").Nullable().References("vacancies").NullOnDelete()
		table.String("target_vacancy_title").Nullable()
		table.String("target_company").Nullable()
		table.ForeignID("source_cv_id").Nullable().References("cv_documents").NullOnDelete()
		table.Integer("source_cv_version").Nullable()
		table.Timestamp("tailored_at").Nullable()
		table.JSONB("last_tailor_report").Nullable()
		table.Integer("version").Default(1)
		table.Timestamp("archived_at").Nullable()
		table.String("headline").Default("")
		table.Text("summary").Default("")
		table.JSONB("skills").Default("[]")
		table.JSONB("hard_skills").Default("[]")
		table.JSONB("soft_skills").Default("[]")
		table.JSONB("experiences").Default("[]")
		table.JSONB("projects").Default("[]")
		table.JSONB("organizations").Default("[]")
		table.JSONB("education").Default("[]")
		table.JSONB("certifications").Default("[]")
		table.Timestamps()

		table.Index("user_id", "kind", "archived_at")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "cv_snapshots", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("cv_document_id").Nullable().References("cv_documents").NullOnDelete()
		table.Integer("cv_version")
		table.String("title")
		table.String("template_id")
		table.String("content_hash")
		table.JSONB("snapshot")
		table.Timestamp("created_at").UseCurrent()

		table.Unique("user_id", "content_hash")
	}); err != nil {
		return err
	}

	statements := []string{
		`CREATE UNIQUE INDEX cv_documents_one_primary_per_user ON cv_documents (user_id) WHERE is_primary = true AND archived_at IS NULL`,
		`CREATE UNIQUE INDEX cv_documents_one_tailored_per_vacancy ON cv_documents (user_id, target_vacancy_id) WHERE kind = 'tailored' AND archived_at IS NULL`,
		`ALTER TABLE cv_documents ADD CONSTRAINT cv_documents_kind_check CHECK (kind IN ('base', 'tailored'))`,
		`ALTER TABLE cv_documents ADD CONSTRAINT cv_documents_primary_not_archived_check CHECK (NOT (is_primary AND archived_at IS NOT NULL))`,
		// Allow ON DELETE SET NULL on hard-deleted vacancies/sources while still forbidding tailored CVs in matching.
		`ALTER TABLE cv_documents ADD CONSTRAINT cv_documents_tailored_integrity_check CHECK (kind = 'base' OR include_in_matching = false)`,
		`ALTER TABLE pipeline_items ADD CONSTRAINT pipeline_items_cv_document_id_fkey FOREIGN KEY (cv_document_id) REFERENCES cv_documents(id) ON DELETE SET NULL`,
		`ALTER TABLE pipeline_items ADD CONSTRAINT pipeline_items_applied_cv_snapshot_id_fkey FOREIGN KEY (applied_cv_snapshot_id) REFERENCES cv_snapshots(id) ON DELETE SET NULL`,
	}
	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}
