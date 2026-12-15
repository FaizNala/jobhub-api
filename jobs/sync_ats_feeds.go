package jobs

import (
	"context"

	"app/actions"
)

type SyncATSFeeds struct{}

func (SyncATSFeeds) Handle(ctx context.Context) error {
	_, err := actions.SyncActiveVacancySources(ctx)
	return err
}
