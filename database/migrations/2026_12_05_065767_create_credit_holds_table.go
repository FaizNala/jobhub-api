package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createCreditHoldsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "credit_holds", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.String("idempotency_key").Unique()
		table.String("feature")
		table.UUID("model_id")
		table.BigInteger("estimated_units")
		table.String("status").Default("held")
		table.Timestamp("expires_at")
		table.UUID("usage_id").Nullable()
		table.Timestamps()
		table.Timestamp("settled_at").Nullable()
	}); err != nil {
		return err
	}

	// Add foreign keys via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE credit_holds
		ADD CONSTRAINT fk_credit_holds_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		ADD CONSTRAINT fk_credit_holds_model_id FOREIGN KEY (model_id) REFERENCES ai_models(id) ON DELETE RESTRICT,
		ADD CONSTRAINT fk_credit_holds_usage_id FOREIGN KEY (usage_id) REFERENCES llm_usage(id) ON DELETE SET NULL
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "credit_holds", "expires_at", "created_at", "updated_at", "settled_at"); err != nil {
		return err
	}

	// Add constraint: estimated_units must be positive
	if _, err := db.Exec(ctx, `
		ALTER TABLE credit_holds ADD CONSTRAINT check_estimated_units_positive
		CHECK (estimated_units > 0)
	`); err != nil {
		return err
	}

	// Index for user and status queries
	if _, err := db.Exec(ctx, `CREATE INDEX idx_credit_holds_user_status ON credit_holds(user_id, status)`); err != nil {
		return err
	}

	// Partial index for held status and expiration (for cleanup queries)
	if _, err := db.Exec(ctx, `CREATE INDEX idx_credit_holds_held_expires ON credit_holds(expires_at) WHERE status = 'held'`); err != nil {
		return err
	}

	return nil
}
