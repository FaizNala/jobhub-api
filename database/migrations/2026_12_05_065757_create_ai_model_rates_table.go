package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createAiModelRatesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "ai_model_rates", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("model_id")
		table.Timestamp("effective_from")
		table.Timestamp("effective_to").Nullable()
		table.BigInteger("units_per_1m_input")
		table.BigInteger("units_per_1m_output")
		table.BigInteger("units_per_1m_cache_write").Default(0)
		table.BigInteger("units_per_1m_cache_read").Default(0)
		table.BigInteger("usd_micro_per_1m_input")
		table.BigInteger("usd_micro_per_1m_output")
		table.BigInteger("usd_micro_per_1m_cache_write").Default(0)
		table.BigInteger("usd_micro_per_1m_cache_read").Default(0)
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign key and composite unique constraint via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE ai_model_rates
		ADD CONSTRAINT fk_ai_model_rates_model_id FOREIGN KEY (model_id) REFERENCES ai_models(id) ON DELETE CASCADE,
		ADD CONSTRAINT uk_ai_model_rates_model_effective UNIQUE (model_id, effective_from)
	`); err != nil {
		return err
	}

	// Convert timestamps to timestamptz
	if err := setTimestamptz(ctx, "ai_model_rates", "effective_from", "effective_to", "created_at", "updated_at"); err != nil {
		return err
	}

	// Add constraints for rate validation
	if _, err := db.Exec(ctx, `
		ALTER TABLE ai_model_rates ADD CONSTRAINT check_rates_non_negative
		CHECK (
			units_per_1m_input >= 0 AND
			units_per_1m_output >= 0 AND
			units_per_1m_cache_write >= 0 AND
			units_per_1m_cache_read >= 0 AND
			usd_micro_per_1m_input >= 0 AND
			usd_micro_per_1m_output >= 0 AND
			usd_micro_per_1m_cache_write >= 0 AND
			usd_micro_per_1m_cache_read >= 0
		)
	`); err != nil {
		return err
	}

	if _, err := db.Exec(ctx, `
		ALTER TABLE ai_model_rates ADD CONSTRAINT check_effective_to_after_from
		CHECK (effective_to IS NULL OR effective_to > effective_from)
	`); err != nil {
		return err
	}

	// Index for efficient rate lookups: (model_id, effective_from DESC)
	if _, err := db.Exec(ctx, `CREATE INDEX idx_ai_model_rates_lookup ON ai_model_rates(model_id, effective_from DESC)`); err != nil {
		return err
	}

	// Add column comments via raw SQL
	if _, err := db.Exec(ctx, `
		COMMENT ON COLUMN ai_model_rates.usd_micro_per_1m_input IS 'Price in micro-USD per 1 million input tokens (1 USD = 1,000,000 micro-USD)';
		COMMENT ON COLUMN ai_model_rates.usd_micro_per_1m_output IS 'Price in micro-USD per 1 million output tokens (1 USD = 1,000,000 micro-USD)';
		COMMENT ON COLUMN ai_model_rates.usd_micro_per_1m_cache_write IS 'Price in micro-USD per 1 million cache write tokens (1 USD = 1,000,000 micro-USD)';
		COMMENT ON COLUMN ai_model_rates.usd_micro_per_1m_cache_read IS 'Price in micro-USD per 1 million cache read tokens (1 USD = 1,000,000 micro-USD)'
	`); err != nil {
		return err
	}

	return nil
}
