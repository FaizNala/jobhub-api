package actions

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

type BillingWalletSnapshot struct {
	Subscription *SubscriptionView `json:"subscription"`
	Wallet       *WalletView       `json:"wallet"`
}

func LoadBillingSnapshot(ctx context.Context, userID int64) (*SubscriptionView, *WalletView, error) {
	var subView *SubscriptionView
	sub, err := model.Query[models.UserSubscription]().
		WhereEq("user_id", userID).
		With("plan").
		First(ctx)
	if err == nil && sub.Plan != nil {
		subView = &SubscriptionView{
			PlanSlug:           sub.Plan.Slug,
			PlanName:           sub.Plan.Name,
			Status:             sub.Status,
			MaxContextTokens:   sub.Plan.MaxContextTokens,
			CurrentPeriodStart: sub.CurrentPeriodStart,
			CurrentPeriodEnd:   sub.CurrentPeriodEnd,
		}
	} else if !db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("load subscription: %w", err)
	}

	var walletView *WalletView
	wallet, err := model.Query[models.CreditWallet]().
		WhereEq("user_id", userID).
		First(ctx)
	if err == nil {
		walletView = &WalletView{
			MonthlyAllowanceMicroUSD: wallet.MonthlyAllowanceMicroUSD,
			TopupBalanceMicroUSD:     wallet.TopupBalanceMicroUSD,
			ReservedMicroUSD:         wallet.ReservedMicroUSD,
			AvailableMicroUSD:        wallet.AvailableMicroUSD(),
			AvailableCredits:         wallet.AvailableCredits(),
		}
	} else if !db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("load credit wallet: %w", err)
	}

	return subView, walletView, nil
}
