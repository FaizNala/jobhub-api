package actions

import (
	"cmp"
	"context"
	"fmt"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

type ResolvedEntitlements struct {
	EffectivePlanSlug string   `json:"effective_plan_slug"`
	IsPro             bool     `json:"is_pro"`
	MaxBaseCVs        int      `json:"max_base_cvs"`
	AllowedTemplates  []string `json:"allowed_templates"`
	MultiCVMatching   bool     `json:"multi_cv_matching"`
	DailyDeckLimit    int      `json:"daily_deck_limit"`
	MaxContextTokens  int      `json:"max_context_tokens"`
}

func defaultFreeEntitlements() ResolvedEntitlements {
	return ResolvedEntitlements{
		EffectivePlanSlug: models.PlanSlugFree,
		IsPro:             false,
		MaxBaseCVs:        1,
		AllowedTemplates:  []string{models.TemplateClassicATS},
		MultiCVMatching:   false,
		DailyDeckLimit:    10,
		MaxContextTokens:  16000,
	}
}

func normalizeEntitlements(plan *models.Plan) ResolvedEntitlements {
	if plan == nil {
		return defaultFreeEntitlements()
	}
	ent := plan.Entitlements.V
	isPro := plan.Slug != models.PlanSlugFree
	maxBase := ent.MaxBaseCVs
	if maxBase <= 0 {
		if isPro {
			maxBase = 5
		} else {
			maxBase = 1
		}
	}
	templates := ent.AllowedTemplates
	if len(templates) == 0 {
		if isPro {
			templates = append([]string{}, models.AllTemplateIDs...)
		} else {
			templates = []string{models.TemplateClassicATS}
		}
	}
	maxCtx := plan.MaxContextTokens
	if maxCtx <= 0 {
		if isPro {
			maxCtx = 64000
		} else {
			maxCtx = 16000
		}
	}
	dailyDeck := ent.DailyDeckLimit
	if dailyDeck <= 0 {
		if isPro {
			dailyDeck = 50
		} else {
			dailyDeck = 10
		}
	}
	return ResolvedEntitlements{
		EffectivePlanSlug: cmp.Or(plan.Slug, models.PlanSlugFree),
		IsPro:             isPro,
		MaxBaseCVs:        maxBase,
		AllowedTemplates:  templates,
		MultiCVMatching:   ent.MultiCVMatching || isPro,
		DailyDeckLimit:    dailyDeck,
		MaxContextTokens:  maxCtx,
	}
}

func ResolveEntitlements(ctx context.Context, userID int64) (ResolvedEntitlements, error) {
	sub, err := model.Query[models.UserSubscription]().
		WhereEq("user_id", userID).
		With("plan").
		First(ctx)
	if db.IsNotFound(err) {
		return defaultFreeEntitlements(), nil
	}
	if err != nil {
		return defaultFreeEntitlements(), fmt.Errorf("resolve entitlements: %w", err)
	}
	if sub.Plan == nil {
		return defaultFreeEntitlements(), nil
	}
	if sub.Plan.Slug == models.PlanSlugFree {
		return normalizeEntitlements(sub.Plan), nil
	}
	now := date.Now(ctx).UTC()
	if sub.Status != models.SubscriptionStatusActive || !sub.CurrentPeriodEnd.After(now) {
		freePlan, freeErr := model.Query[models.Plan]().WhereEq("slug", models.PlanSlugFree).First(ctx)
		if freeErr == nil {
			return normalizeEntitlements(&freePlan), nil
		}
		return defaultFreeEntitlements(), nil
	}
	return normalizeEntitlements(sub.Plan), nil
}

type BillingWalletSnapshot struct {
	Subscription *SubscriptionView `json:"subscription"`
	Wallet       *WalletView       `json:"wallet"`
}

func LoadBillingSnapshot(ctx context.Context, userID int64) (*SubscriptionView, *WalletView, error) {
	var subView *SubscriptionView
	now := date.Now(ctx).UTC()
	sub, err := model.Query[models.UserSubscription]().
		WhereEq("user_id", userID).
		With("plan").
		First(ctx)
	if err == nil && sub.Plan != nil {
		ent := normalizeEntitlements(sub.Plan)
		status := sub.Status
		effectivePlanSlug := sub.Plan.Slug
		maxCtx := ent.MaxContextTokens
		if sub.Plan.Slug != models.PlanSlugFree && (sub.Status != models.SubscriptionStatusActive || !sub.CurrentPeriodEnd.After(now)) {
			status = models.SubscriptionStatusExpired
			if freePlan, freeErr := model.Query[models.Plan]().WhereEq("slug", models.PlanSlugFree).First(ctx); freeErr == nil {
				ent = normalizeEntitlements(&freePlan)
			} else {
				ent = defaultFreeEntitlements()
			}
			effectivePlanSlug = ent.EffectivePlanSlug
			maxCtx = ent.MaxContextTokens
		}
		subView = &SubscriptionView{
			PlanSlug:           sub.Plan.Slug,
			EffectivePlanSlug:  effectivePlanSlug,
			PlanName:           sub.Plan.Name,
			Status:             status,
			MaxContextTokens:   maxCtx,
			Entitlements:       &ent,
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
