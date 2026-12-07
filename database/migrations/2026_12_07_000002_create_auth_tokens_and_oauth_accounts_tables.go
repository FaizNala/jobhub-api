package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAuthTokensAndOAuthAccountsTables(ctx context.Context) error {
	if err := schema.Create(ctx, "auth_tokens", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("name")
		table.String("token_hash").Length(64).Unique()
		table.Timestamp("last_used_at").Nullable()
		table.Timestamp("expires_at").Nullable()
		table.Timestamps()

		table.Index("user_id")
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "oauth_accounts", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("provider")
		table.String("provider_id")
		table.Text("avatar_url").Nullable()
		table.Timestamps()

		table.Unique("provider", "provider_id")
		table.Unique("user_id", "provider")
	})
}
