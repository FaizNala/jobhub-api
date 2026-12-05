package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createJobsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "jobs", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("company_id")
		table.String("title")
		table.Text("description").Nullable()
		table.String("location").Nullable()
		table.String("work_model").Nullable()
		table.BigInteger("salary_min").Nullable()
		table.BigInteger("salary_max").Nullable()
		table.String("currency").Nullable()
		table.String("seniority").Nullable()
		table.String("apply_url").Nullable()
		table.String("source").Nullable()
		table.String("source_url").Nullable()
		table.String("external_id").Nullable()
		table.String("content_hash").Nullable()
		table.String("status").Default("active")
		table.Timestamp("posted_at").Nullable()
		table.Timestamp("expires_at").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign key and composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE jobs
		ADD CONSTRAINT fk_jobs_company_id FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
		ADD CONSTRAINT uk_jobs_source_external_id UNIQUE (source, external_id)
	`); err != nil {
		return err
	}

	// Add text[] array and JSONB columns via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE jobs
		ADD COLUMN tags text[] DEFAULT '{}',
		ADD COLUMN interview_stages jsonb DEFAULT 'null'::jsonb
	`); err != nil {
		return err
	}

	// Add vector column for embeddings (pgvector type)
	if _, err := db.Exec(ctx, `
		ALTER TABLE jobs ADD COLUMN embedding vector(1024)
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "jobs", "posted_at", "expires_at", "created_at", "updated_at"); err != nil {
		return err
	}

	// Create indexes
	if _, err := db.Exec(ctx, `CREATE INDEX idx_jobs_content_hash ON jobs(content_hash)`); err != nil {
		return err
	}

	// Partial index for active jobs
	if _, err := db.Exec(ctx, `CREATE INDEX idx_jobs_status_active ON jobs(status) WHERE status = 'active'`); err != nil {
		return err
	}

	// GIN index for tags array
	if _, err := db.Exec(ctx, `CREATE INDEX idx_jobs_tags_gin ON jobs USING GIN(tags)`); err != nil {
		return err
	}

	// HNSW index for vector similarity search (cosine distance)
	if _, err := db.Exec(ctx, `CREATE INDEX idx_jobs_embedding_hnsw ON jobs USING hnsw(embedding vector_cosine_ops)`); err != nil {
		return err
	}

	return nil
}
