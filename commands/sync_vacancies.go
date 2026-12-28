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
	activateOnly     bool
}

func (*SyncVacancies) Name() string { return "vacancies:sync" }
func (*SyncVacancies) Description() string {
	return "Sync active ATS and remote vacancy sources into vacancies"
}

func (c *SyncVacancies) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.activateDefaults, "activate-defaults", false, "Activate seeded default vacancy sources and baseline scrape targets before syncing")
	flags.BoolVar(&c.activateOnly, "activate-only", false, "Activate seeded default vacancy sources and baseline scrape targets without running HTTP sync")
}

func (cmd *SyncVacancies) Run(ctx context.Context, c *console.Console) error {
	if cmd.activateOnly {
		activated, err := actions.ActivateDefaultSourcesIfEmpty(ctx)
		if err != nil {
			return err
		}
		if activated {
			c.Infof("Activated seeded default vacancy sources and baseline scrape targets.")
		} else {
			c.Infof("Skipped default source activation because active sources already exist.")
		}
		return nil
	}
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
