package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createCandidateProfilesTable(ctx context.Context) error {
	return schema.Create(ctx, "candidate_profiles", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Unique().Constrained().CascadeOnDelete()
		table.String("full_name").Default("")
		table.String("headline").Default("")
		table.Text("summary").Default("")
		table.String("location").Default("")
		table.JSONB("contact").Nullable()
		table.JSONB("preferences").Nullable()
		table.JSONB("skills").Default("[]")
		table.JSONB("hard_skills").Default("[]")
		table.JSONB("soft_skills").Default("[]")
		table.JSONB("experiences").Default("[]")
		table.JSONB("projects").Default("[]")
		table.JSONB("organizations").Default("[]")
		table.JSONB("education").Default("[]")
		table.JSONB("certifications").Default("[]")
		table.Timestamps()
	})
}
