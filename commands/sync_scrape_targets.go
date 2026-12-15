package commands

import (
	"context"
	"flag"

	"go.laravel.com/console"

	"app/actions"
)

// SyncScrapeTargets processes due demand-driven scrape targets within daily quota bounds.
type SyncScrapeTargets struct {
	limit int
}

func (*SyncScrapeTargets) Name() string { return "vacancies:sync-targets" }
func (*SyncScrapeTargets) Description() string {
	return "Sync due demand-driven scrape targets into vacancies"
}

func (cmd *SyncScrapeTargets) Flags(flags *flag.FlagSet) {
	flags.IntVar(&cmd.limit, "limit", 10, "Maximum due targets to process in this run")
}

func (cmd *SyncScrapeTargets) Run(ctx context.Context, c *console.Console) error {
	summary, err := actions.SyncDueScrapeTargets(ctx, cmd.limit)
	if err != nil {
		return err
	}
	c.Infof("Processed %d target(s), upserted %d vacancy(s), paused idle: %d, failed: %d",
		summary.TargetsProcessed, summary.VacanciesUpserted, summary.PausedIdle, len(summary.FailedTargets))
	return nil
}
