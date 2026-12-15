package commands

import (
	"context"
	"flag"

	"go.laravel.com/console"

	"app/actions"
)

// SyncVacancies pulls active ATS and open remote feeds into vacancies.
type SyncVacancies struct {
	activateDefaults bool
}

func (*SyncVacancies) Name() string { return "vacancies:sync" }
func (*SyncVacancies) Description() string {
	return "Sync active ATS and remote vacancy sources into vacancies"
}

func (c *SyncVacancies) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.activateDefaults, "activate-defaults", false, "Activate seeded default vacancy sources and baseline scrape targets before syncing")
}

func (cmd *SyncVacancies) Run(ctx context.Context, c *console.Console) error {
	if cmd.activateDefaults {
		if err := actions.ActivateDefaultSources(ctx); err != nil {
			return err
		}
		c.Infof("Activated seeded default vacancy sources and baseline scrape targets.")
	}

	summary, err := actions.SyncActiveVacancySources(ctx)
	if err != nil {
		return err
	}
	c.Infof("Synced %d board(s), upserted %d vacancy(s), failed: %d",
		summary.SourcesProcessed, summary.VacanciesUpserted, len(summary.FailedBoards))
	return nil
}
