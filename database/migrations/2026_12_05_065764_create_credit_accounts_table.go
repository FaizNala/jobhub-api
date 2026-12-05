package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createCreditAccountsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "credit_accounts", func(table *schema.Blueprint) {
		table.UUID("user_id").Primary()
		table.BigInteger("balance").Default(0)
		table.BigInteger("held_units").Default(0)
		table.Date("period_start").Nullable()
		table.Date("period_end").Nullable()
		table.Timestamp("updated_at")
	}); err != nil {
		return err
	}

	// Add foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE credit_accounts
		ADD CONSTRAINT fk_credit_accounts_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Convert updated_at to timestamptz
	if err := setTimestamptz(ctx, "credit_accounts", "updated_at"); err != nil {
		return err
	}

	// Add constraints for non-negative balances
	if _, err := db.Exec(ctx, `
		ALTER TABLE credit_accounts ADD CONSTRAINT check_balance_non_negative
		CHECK (balance >= 0)
	`); err != nil {
		return err
	}

	if _, err := db.Exec(ctx, `
		ALTER TABLE credit_accounts ADD CONSTRAINT check_held_units_non_negative
		CHECK (held_units >= 0)
	`); err != nil {
		return err
	}

	// Note: We DO NOT add CHECK (held_units <= balance) because CHECK constraints
	// cannot be deferred and would prevent race-safe updates during concurrent
	// transactions. Validation is performed in the application layer.

	return nil
}
