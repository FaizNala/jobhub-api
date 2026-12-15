package jobs

import (
	"context"

	"app/actions"
)

type ExpireStaleVacancies struct{}

func (ExpireStaleVacancies) Handle(ctx context.Context) error {
	_, err := actions.ExpireStaleVacancies(ctx, 30)
	return err
}
