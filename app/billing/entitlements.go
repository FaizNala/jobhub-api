package billing

import (
	"context"
	"fmt"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

func ExpireOverdueSubscriptions(ctx context.Context) (int, error) {
	now := date.Now(ctx).UTC()
	freePlan, err := model.Query[models.Plan]().
		WhereEq("slug", models.PlanSlugFree).
		First(ctx)
	if err != nil {
		return 0, fmt.Errorf("load free plan for expiry: %w", err)
	}

	overdue, err := model.Query[models.UserSubscription]().
		WhereEq("status", models.SubscriptionStatusActive).
		Where("plan_id", "!=", freePlan.ID).
		Where("current_period_end", "<=", now).
		OrderBy("id").
		Limit(200).
		Get(ctx)
	if err != nil {
		return 0, fmt.Errorf("query overdue subscriptions: %w", err)
	}

	expired := 0
	for _, sub := range overdue {
		err := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
			lockedSub, lockErr := model.Query[models.UserSubscription]().
				WhereEq("id", sub.ID).
				LockForUpdate().
				First(tx)
			if lockErr != nil {
				return lockErr
			}
			if lockedSub.Status != models.SubscriptionStatusActive || lockedSub.PlanID == freePlan.ID || lockedSub.CurrentPeriodEnd.After(now) {
				return nil
			}
			if updErr := model.Update(tx, &lockedSub, db.Values{
				"status": models.SubscriptionStatusExpired,
			}); updErr != nil {
				return fmt.Errorf("expire subscription %d: %w", lockedSub.ID, updErr)
			}

			wallet, wErr := lockWalletByUser(tx, lockedSub.UserID)
			if db.IsNotFound(wErr) {
				return nil
			}
			if wErr != nil {
				return wErr
			}
			// Zero monthly allowance on expiry while preserving non-expiring topup balance.
			zeroed := wallet.MonthlyAllowanceMicroUSD
			if zeroed > 0 {
				if updErr := model.Update(tx, &wallet, db.Values{
					"monthly_allowance_micro_usd": int64(0),
				}); updErr != nil {
					return fmt.Errorf("clear expired monthly allowance: %w", updErr)
				}
				if err := recordLedgerEntry(
					tx,
					wallet.UserID,
					wallet.ID,
					models.BucketMonthlyAllowance,
					-zeroed,
					0,
					models.LedgerEntryAdjustment,
					"subscription",
					fmt.Sprintf("expired_%d", lockedSub.ID),
					map[string]any{"reason": "subscription_expired"},
				); err != nil {
					return err
				}
			}
			expired++
			return nil
		})
		if err != nil {
			return expired, err
		}
	}

	return expired, nil
}
