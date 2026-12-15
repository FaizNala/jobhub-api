package commands

import (
	"context"
	"flag"

	"go.laravel.com/console"

	"app/actions"
)

// ExpireVacancies deactivates ingested vacancies that have not been seen within max-age days.
type ExpireVacancies struct {
	days int
}

func (*ExpireVacancies) Name() string { return "vacancies:expire" }
func (*ExpireVacancies) Description() string {
	return "Deactivate stale ingested vacancies older than retention window"
}

func (cmd *ExpireVacancies) Flags(flags *flag.FlagSet) {
	flags.IntVar(&cmd.days, "days", 30, "Deactivate non-manual vacancies unseen for more than this many days")
}

func (cmd *ExpireVacancies) Run(ctx context.Context, c *console.Console) error {
	expired, err := actions.ExpireStaleVacancies(ctx, cmd.days)
	if err != nil {
		return err
	}
	c.Infof("Deactivated %d stale ingested vacancy(s).", expired)
	return nil
}
