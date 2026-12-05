package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createDeckQuotaTable(ctx context.Context) error {
	if err := schema.Create(ctx, "deck_quota", func(table *schema.Blueprint) {
		table.UUID("user_id")
		table.Date("period_date")
		table.Integer("used").Default(0)
		table.Integer("limit_count").Default(20)
	}); err != nil {
		return err
	}

	// Add primary key (composite) and foreign key via raw SQL
	if _, err := db.Exec(ctx, `
		ALTER TABLE deck_quota
		ADD PRIMARY KEY (user_id, period_date),
		ADD CONSTRAINT fk_deck_quota_user_id FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	`); err != nil {
		return err
	}

	// Add constraints for quota validation
	if _, err := db.Exec(ctx, `
		ALTER TABLE deck_quota ADD CONSTRAINT check_quota_bounds
		CHECK (used >= 0 AND used <= limit_count)
	`); err != nil {
		return err
	}

	return nil
}
