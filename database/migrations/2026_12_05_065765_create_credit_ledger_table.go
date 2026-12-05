package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createCreditLedgerTable(ctx context.Context) error {
	if err := schema.Create(ctx, "credit_ledger", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.UUID("user_id")
		table.BigInteger("delta")
		table.String("reason")
		table.String("ref_type").Nullable()
		table.UUID("ref_id").Nullable()
		table.String("idempotency_key").Unique()
		table.Timestamps()
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE credit_ledger
		ADD CONSTRAINT fk_credit_ledger_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Convert created_at to timestamptz
	if err := setTimestamptz(ctx, "credit_ledger", "created_at", "updated_at"); err != nil {
		return err
	}

	// Add constraint: delta cannot be zero
	if _, err := db.Exec(ctx, `
		ALTER TABLE credit_ledger ADD CONSTRAINT check_delta_nonzero
		CHECK (delta <> 0)
	`); err != nil {
		return err
	}

	// Index for user and date queries
	if _, err := db.Exec(ctx, `CREATE INDEX idx_credit_ledger_user_created ON credit_ledger(user_id, created_at)`); err != nil {
		return err
	}

	// Create trigger function to prevent updates and deletes (append-only)
	if _, err := db.Exec(ctx, `
		CREATE OR REPLACE FUNCTION credit_ledger_prevent_modification()
		RETURNS TRIGGER AS $$
		BEGIN
			IF TG_OP = 'UPDATE' OR TG_OP = 'DELETE' THEN
				RAISE EXCEPTION 'credit_ledger is append-only: % operations not allowed', TG_OP;
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
	`); err != nil {
		return err
	}

	// Create trigger to prevent updates and deletes
	if _, err := db.Exec(ctx, `
		CREATE TRIGGER credit_ledger_prevent_modification_trigger
		BEFORE UPDATE OR DELETE ON credit_ledger
		FOR EACH ROW
		EXECUTE FUNCTION credit_ledger_prevent_modification();
	`); err != nil {
		return err
	}

	// Create trigger function to update credit_accounts balance after insert
	if _, err := db.Exec(ctx, `
		CREATE OR REPLACE FUNCTION credit_ledger_update_balance()
		RETURNS TRIGGER AS $$
		BEGIN
			INSERT INTO credit_accounts (user_id, balance, held_units, updated_at)
			VALUES (NEW.user_id, NEW.delta, 0, NOW())
			ON CONFLICT (user_id) DO UPDATE
			SET balance = credit_accounts.balance + NEW.delta,
			    updated_at = NOW();
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
	`); err != nil {
		return err
	}

	// Create trigger to update balance on insert
	if _, err := db.Exec(ctx, `
		CREATE TRIGGER credit_ledger_update_balance_trigger
		AFTER INSERT ON credit_ledger
		FOR EACH ROW
		EXECUTE FUNCTION credit_ledger_update_balance();
	`); err != nil {
		return err
	}

	return nil
}
