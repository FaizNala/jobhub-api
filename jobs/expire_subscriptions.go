package jobs

import (
	"context"

	"app/app/billing"
)

type ExpireSubscriptions struct{}

func (ExpireSubscriptions) Handle(ctx context.Context) error {
	_, err := billing.ExpireOverdueSubscriptions(ctx)
	return err
}
