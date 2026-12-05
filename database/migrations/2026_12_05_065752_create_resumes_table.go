package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createResumesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "resumes", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.String("kind")
		table.String("target_role").Nullable()
		table.UUID("job_id").Nullable()
		table.UUID("parent_id").Nullable()
		table.String("title")
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign keys via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE resumes
		ADD CONSTRAINT fk_resumes_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT fk_resumes_job_id FOREIGN KEY (job_id) REFERENCES jobs(id) ON DELETE SET NULL,
		ADD CONSTRAINT fk_resumes_parent_id FOREIGN KEY (parent_id) REFERENCES resumes(id) ON DELETE SET NULL
	`); err != nil {
		return err
	}

	// Add JSONB, text, vector, and other columns via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE resumes
		ADD COLUMN content jsonb DEFAULT 'null'::jsonb,
		ADD COLUMN source_file_key text,
		ADD COLUMN strength_score smallint,
		ADD COLUMN embedding vector(1024)
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "resumes", "created_at", "updated_at"); err != nil {
		return err
	}

	// Add constraints for kind validation
	if _, err := db.Exec(ctx, `
		ALTER TABLE resumes ADD CONSTRAINT check_resume_kind_role
		CHECK (kind != 'role' OR target_role IS NOT NULL)
	`); err != nil {
		return err
	}

	if _, err := db.Exec(ctx, `
		ALTER TABLE resumes ADD CONSTRAINT check_resume_kind_tailored
		CHECK (kind != 'tailored' OR job_id IS NOT NULL)
	`); err != nil {
		return err
	}

	// Partial unique index for master resume (one master per user)
	if _, err := db.Exec(ctx, `
		CREATE UNIQUE INDEX idx_resumes_master_per_user
		ON resumes(user_id) WHERE kind = 'master'
	`); err != nil {
		return err
	}

	// Index for user_id and kind queries
	if _, err := db.Exec(ctx, `CREATE INDEX idx_resumes_user_kind ON resumes(user_id, kind)`); err != nil {
		return err
	}

	// HNSW index for vector similarity
	if _, err := db.Exec(ctx, `CREATE INDEX idx_resumes_embedding_hnsw ON resumes USING hnsw(embedding vector_cosine_ops)`); err != nil {
		return err
	}

	return nil
}
