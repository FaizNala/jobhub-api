package jobs

import (
	"context"

	"app/actions"
)

type SyncScrapeTargets struct{}

func (SyncScrapeTargets) Handle(ctx context.Context) error {
	_, err := actions.SyncDueScrapeTargets(ctx, 10)
	return err
}
