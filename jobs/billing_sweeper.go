package jobs

import (
	"context"

	"app/app/billing"
)

type SweepExpiredHolds struct{}

func (SweepExpiredHolds) Handle(ctx context.Context) error {
	_, err := billing.SweepExpiredHolds(ctx)
	return err
}
