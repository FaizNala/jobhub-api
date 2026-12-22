package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAuthProfileFieldsToUsersTable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.String("password").Nullable().Change()
		table.Text("avatar_url").Nullable()
		table.Boolean("is_admin").Default(false)
	})
}
