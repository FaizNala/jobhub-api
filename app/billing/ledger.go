package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

const defaultHoldTTL = 15 * time.Minute

var (
	ErrInsufficientCredits = errors.New("insufficient available AI credits")
	ErrHoldNotPending      = errors.New("credit hold is no longer pending")
	ErrInvalidAmount       = errors.New("credit amount must be positive")
)

type ReserveInput struct {
	UserID         int64
	ReferenceType  string
	ReferenceID    string
	AmountMicroUSD int64
	TTL            time.Duration
}

type SettleInput struct {
	HoldID         int64
	ActualMicroUSD int64
	Metadata       map[string]any
}

func ReserveCredits(ctx context.Context, input ReserveInput) (*models.CreditHold, error) {
	if input.AmountMicroUSD <= 0 {
		return nil, ErrInvalidAmount
	}

	ttl := input.TTL
	if ttl <= 0 {
		ttl = defaultHoldTTL
	}

	var hold models.CreditHold
	err := db.TransactionWithAttempts(ctx, 3, func(ctx context.Context) error {
		wallet, err := lockWalletByUser(ctx, input.UserID)
		if err != nil {
			return err
		}

		// Inline-expire overdue holds before checking available balance or unique active-hold constraints.
		now := date.Now(ctx).UTC()
		if expiredHeld, expErr := expireOverdueUserHoldsTx(ctx, &wallet, now); expErr != nil {
			return expErr
		} else if expiredHeld > 0 {
			wallet.ReservedMicroUSD = max(0, wallet.ReservedMicroUSD-expiredHeld)
		}

		if wallet.AvailableMicroUSD() < input.AmountMicroUSD {
			return ErrInsufficientCredits
		}

		nextReserved := wallet.ReservedMicroUSD + input.AmountMicroUSD
		if updErr := model.Update(ctx, &wallet, db.Values{
			"reserved_micro_usd": nextReserved,
		}); updErr != nil {
			return fmt.Errorf("reserve wallet credits: %w", updErr)
		}

		hold = models.CreditHold{
			UserID:        input.UserID,
			WalletID:      wallet.ID,
			ReferenceType: input.ReferenceType,
			ReferenceID:   input.ReferenceID,
			HeldMicroUSD:  input.AmountMicroUSD,
			Status:        models.HoldStatusHeld,
			ExpiresAt:     now.Add(ttl),
		}
		if createErr := model.Create(ctx, &hold); createErr != nil {
			return fmt.Errorf("create credit hold: %w", createErr)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &hold, nil
}

func SettleCredits(ctx context.Context, input SettleInput) (*models.CreditHold, error) {
	if input.ActualMicroUSD < 0 {
		return nil, ErrInvalidAmount
	}

	var hold models.CreditHold
	err := db.TransactionWithAttempts(ctx, 3, func(ctx context.Context) error {
		preHold, err := model.Find[models.CreditHold](ctx, input.HoldID)
		if err != nil {
			return err
		}
		if preHold.Status != models.HoldStatusHeld {
			return ErrHoldNotPending
		}

		// Lock wallet before hold to keep the same canonical lock order as ReserveCredits.
		wallet, err := lockWalletByID(ctx, preHold.WalletID)
		if err != nil {
			return err
		}
		hold, err = lockHoldByID(ctx, input.HoldID)
		if err != nil {
			return err
		}
		if hold.Status != models.HoldStatusHeld || hold.WalletID != wallet.ID {
			return ErrHoldNotPending
		}

		nextReserved := max(0, wallet.ReservedMicroUSD-hold.HeldMicroUSD)
		remainingSpend := input.ActualMicroUSD

		monthlySpent := min(wallet.MonthlyAllowanceMicroUSD, remainingSpend)
		nextMonthly := wallet.MonthlyAllowanceMicroUSD - monthlySpent
		remainingSpend -= monthlySpent

		topupSpent := min(wallet.TopupBalanceMicroUSD, remainingSpend)
		nextTopup := wallet.TopupBalanceMicroUSD - topupSpent
		remainingSpend -= topupSpent

		actualSettled := input.ActualMicroUSD - remainingSpend

		if updErr := model.Update(ctx, &wallet, db.Values{
			"monthly_allowance_micro_usd": nextMonthly,
			"topup_balance_micro_usd":     nextTopup,
			"reserved_micro_usd":          nextReserved,
		}); updErr != nil {
			return fmt.Errorf("settle wallet balance: %w", updErr)
		}

		if updErr := model.Update(ctx, &hold, db.Values{
			"status":            models.HoldStatusSettled,
			"settled_micro_usd": actualSettled,
		}); updErr != nil {
			return fmt.Errorf("settle credit hold: %w", updErr)
		}

		meta := nonNilMetadata(input.Metadata)
		if monthlySpent > 0 {
			if err := recordLedgerEntry(ctx, wallet.UserID, wallet.ID, models.BucketMonthlyAllowance, -monthlySpent, nextMonthly, models.LedgerEntryAISpend, hold.ReferenceType, hold.ReferenceID, meta); err != nil {
				return err
			}
		}
		if topupSpent > 0 {
			if err := recordLedgerEntry(ctx, wallet.UserID, wallet.ID, models.BucketTopupBalance, -topupSpent, nextTopup, models.LedgerEntryAISpend, hold.ReferenceType, hold.ReferenceID, meta); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &hold, nil
}

func RefundHold(ctx context.Context, holdID int64, targetStatus string) (*models.CreditHold, error) {
	if targetStatus != models.HoldStatusRefunded && targetStatus != models.HoldStatusExpired {
		targetStatus = models.HoldStatusRefunded
	}

	var hold models.CreditHold
	err := db.TransactionWithAttempts(ctx, 3, func(ctx context.Context) error {
		preHold, err := model.Find[models.CreditHold](ctx, holdID)
		if err != nil {
			return err
		}
		if preHold.Status != models.HoldStatusHeld {
			return ErrHoldNotPending
		}

		wallet, err := lockWalletByID(ctx, preHold.WalletID)
		if err != nil {
			return err
		}
		hold, err = lockHoldByID(ctx, holdID)
		if err != nil {
			return err
		}
		if hold.Status != models.HoldStatusHeld || hold.WalletID != wallet.ID {
			return ErrHoldNotPending
		}

		nextReserved := max(0, wallet.ReservedMicroUSD-hold.HeldMicroUSD)
		if updErr := model.Update(ctx, &wallet, db.Values{
			"reserved_micro_usd": nextReserved,
		}); updErr != nil {
			return fmt.Errorf("release wallet hold: %w", updErr)
		}

		if updErr := model.Update(ctx, &hold, db.Values{
			"status": targetStatus,
		}); updErr != nil {
			return fmt.Errorf("update credit hold status: %w", updErr)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &hold, nil
}

func ExpandHold(ctx context.Context, holdID int64, deltaMicroUSD int64) (*models.CreditHold, error) {
	if deltaMicroUSD <= 0 {
		return nil, ErrInvalidAmount
	}

	var hold models.CreditHold
	err := db.TransactionWithAttempts(ctx, 3, func(ctx context.Context) error {
		preHold, err := model.Find[models.CreditHold](ctx, holdID)
		if err != nil {
			return err
		}
		if preHold.Status != models.HoldStatusHeld {
			return ErrHoldNotPending
		}

		wallet, err := lockWalletByID(ctx, preHold.WalletID)
		if err != nil {
			return err
		}
		hold, err = lockHoldByID(ctx, holdID)
		if err != nil {
			return err
		}
		if hold.Status != models.HoldStatusHeld || hold.WalletID != wallet.ID {
			return ErrHoldNotPending
		}
		if wallet.AvailableMicroUSD() < deltaMicroUSD {
			return ErrInsufficientCredits
		}

		nextReserved := wallet.ReservedMicroUSD + deltaMicroUSD
		nextHeld := hold.HeldMicroUSD + deltaMicroUSD
		nextExpiresAt := date.Now(ctx).UTC().Add(defaultHoldTTL)
		if hold.ExpiresAt.After(nextExpiresAt) {
			nextExpiresAt = hold.ExpiresAt
		}
		if updErr := model.Update(ctx, &wallet, db.Values{
			"reserved_micro_usd": nextReserved,
		}); updErr != nil {
			return fmt.Errorf("expand wallet reserve: %w", updErr)
		}
		if updErr := model.Update(ctx, &hold, db.Values{
			"held_micro_usd": nextHeld,
			"expires_at":     nextExpiresAt,
		}); updErr != nil {
			return fmt.Errorf("expand credit hold: %w", updErr)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &hold, nil
}

func expireOverdueUserHoldsTx(ctx context.Context, wallet *models.CreditWallet, now time.Time) (int64, error) {
	overdue, err := model.Query[models.CreditHold]().
		WhereEq("user_id", wallet.UserID).
		WhereEq("status", models.HoldStatusHeld).
		Where("expires_at", "<", now).
		LockForUpdate().
		Get(ctx)
	if err != nil {
		return 0, fmt.Errorf("lookup overdue user holds: %w", err)
	}
	var released int64
	for i := range overdue {
		if updErr := model.Update(ctx, &overdue[i], db.Values{
			"status": models.HoldStatusExpired,
		}); updErr != nil {
			return released, fmt.Errorf("expire overdue hold %d: %w", overdue[i].ID, updErr)
		}
		released += overdue[i].HeldMicroUSD
	}
	return released, nil
}

func lockWalletByUser(ctx context.Context, userID int64) (models.CreditWallet, error) {
	return model.Query[models.CreditWallet]().
		WhereEq("user_id", userID).
		LockForUpdate().
		First(ctx)
}

func lockWalletByID(ctx context.Context, walletID int64) (models.CreditWallet, error) {
	return model.Query[models.CreditWallet]().
		WhereEq("id", walletID).
		LockForUpdate().
		First(ctx)
}

func lockHoldByID(ctx context.Context, holdID int64) (models.CreditHold, error) {
	return model.Query[models.CreditHold]().
		WhereEq("id", holdID).
		LockForUpdate().
		First(ctx)
}

func recordLedgerEntry(
	ctx context.Context,
	userID, walletID int64,
	bucket string,
	deltaMicroUSD, balanceAfterMicroUSD int64,
	entryType, refType, refID string,
	metadata map[string]any,
) error {
	entry := models.CreditLedgerEntry{
		UserID:               userID,
		WalletID:             walletID,
		Bucket:               bucket,
		DeltaMicroUSD:        deltaMicroUSD,
		BalanceAfterMicroUSD: balanceAfterMicroUSD,
		EntryType:            entryType,
		ReferenceType:        refType,
		ReferenceID:          refID,
		Metadata:             db.NewJSON(nonNilMetadata(metadata)),
	}
	if err := model.Create(ctx, &entry); err != nil {
		return fmt.Errorf("insert credit ledger entry: %w", err)
	}
	return nil
}

func nonNilMetadata(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
