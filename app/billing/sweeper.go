package billing

import (
	"context"
	"errors"
	"fmt"

	"go.laravel.com/date"
	"go.laravel.com/model"

	"app/models"
)

func SweepExpiredHolds(ctx context.Context) (int, error) {
	now := date.Now(ctx).UTC()
	stale, err := model.Query[models.CreditHold]().
		WhereEq("status", models.HoldStatusHeld).
		Where("expires_at", "<", now).
		OrderBy("id").
		Limit(200).
		Get(ctx)
	if err != nil {
		return 0, fmt.Errorf("query expired credit holds: %w", err)
	}

	swept := 0
	for _, hold := range stale {
		if _, refundErr := RefundHold(ctx, hold.ID, models.HoldStatusExpired); refundErr != nil {
			if errors.Is(refundErr, ErrHoldNotPending) {
				continue
			}
			return swept, refundErr
		}
		swept++
	}

	return swept, nil
}
