package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ai"
	"app/app/ats"
	"app/app/billing"
	"app/models"
	"app/services"
)

var (
	ErrAuditInProgress    = errors.New("a CV audit with this idempotency key is already running")
	ErrAuditModelNotFound = errors.New("AI_MODEL is not configured")
)

type InsufficientAuditCreditsError struct {
	RequiredMicroUSD  int64
	AvailableMicroUSD int64
}

func (e *InsufficientAuditCreditsError) Error() string {
	return billing.ErrInsufficientCredits.Error()
}

func (e *InsufficientAuditCreditsError) Unwrap() error {
	return billing.ErrInsufficientCredits
}

type CVAuditDashboardMeta struct {
	Tier             string `json:"tier"`
	EstimatedCredits int64  `json:"estimated_credits"`
	AvailableCredits int64  `json:"available_credits"`
	AIConfigured     bool   `json:"ai_configured"`
}

type CVAuditDashboard struct {
	Audits []models.CVAudit     `json:"audits"`
	Meta   CVAuditDashboardMeta `json:"meta"`
}

type CVAuditExecution struct {
	Audit        *models.CVAudit   `json:"audit"`
	Subscription *SubscriptionView `json:"subscription"`
	Wallet       *WalletView       `json:"wallet"`
	Replayed     bool              `json:"-"`
}

func SelectAuditModel(ctx context.Context, planSlug string) (models.AIModelPricing, error) {
	desiredTier := models.AITierStandard
	if planSlug == models.PlanSlugPro {
		desiredTier = models.AITierDeep
	}

	aiCfg := services.From(ctx).AI
	envModel := strings.TrimSpace(aiCfg.Model)
	if desiredTier == models.AITierDeep {
		envModel = cmp.Or(strings.TrimSpace(aiCfg.DeepModel), envModel)
	}
	if envModel == "" {
		return models.AIModelPricing{}, ErrAuditModelNotFound
	}

	pricing := models.AIModelPricing{
		ModelID:                  envModel,
		FallbackModels:           db.NewJSON([]string{}),
		Tier:                     desiredTier,
		InputMicroUSDPer1M:       aiCfg.StandardInputMicroUSDPer1M,
		CachedInputMicroUSDPer1M: aiCfg.StandardInputMicroUSDPer1M / 2,
		OutputMicroUSDPer1M:      aiCfg.StandardOutputMicroUSDPer1M,
		MaxContextTokens:         128000,
		MaxOutputTokens:          1500,
		MarkupBps:                2500,
		SupportsJSONSchema:       true,
	}
	if desiredTier == models.AITierDeep {
		pricing.InputMicroUSDPer1M = aiCfg.DeepInputMicroUSDPer1M
		pricing.CachedInputMicroUSDPer1M = aiCfg.DeepInputMicroUSDPer1M / 2
		pricing.OutputMicroUSDPer1M = aiCfg.DeepOutputMicroUSDPer1M
		pricing.MaxContextTokens = 200000
		pricing.MaxOutputTokens = 2000
	}
	if !ai.IsOpenRouterURL(aiCfg.BaseURL) {
		pricing.SupportsJSONSchema = strings.Contains(strings.ToLower(aiCfg.BaseURL), "api.openai.com")
	}
	return pricing, nil
}

func LoadCVAuditDashboard(ctx context.Context, user *models.User) (*CVAuditDashboard, error) {
	audits, err := model.Query[models.CVAudit]().
		WhereEq("user_id", user.ID).
		OrderByDesc("id").
		Limit(20).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load cv audits: %w", err)
	}

	_, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	planSlug := models.PlanSlugFree
	if ent, entErr := ResolveEntitlements(ctx, user.ID); entErr == nil {
		planSlug = ent.EffectivePlanSlug
	}
	var availCredits int64
	if walletView != nil {
		availCredits = walletView.AvailableCredits
	}

	tier := models.AITierStandard
	var estCredits int64 = 5
	if pricing, pErr := SelectAuditModel(ctx, planSlug); pErr == nil {
		tier = pricing.Tier
		estMicro := ai.EstimateMaxCostMicroUSD(pricing, 3200)
		estCredits = max(1, (estMicro+models.MicroUSDPerCredit-1)/models.MicroUSDPerCredit)
	}

	configured := strings.TrimSpace(services.From(ctx).AI.APIKey) != ""

	return &CVAuditDashboard{
		Audits: audits,
		Meta: CVAuditDashboardMeta{
			Tier:             tier,
			EstimatedCredits: estCredits,
			AvailableCredits: availCredits,
			AIConfigured:     configured,
		},
	}, nil
}

func ExecuteCVAudit(ctx context.Context, user *models.User, vacancyID int64, rawIdempotencyKey string) (*CVAuditExecution, error) {
	return ExecuteCVAuditForDocument(ctx, user, vacancyID, 0, rawIdempotencyKey)
}

func ExecuteCVAuditForDocument(ctx context.Context, user *models.User, vacancyID int64, cvDocumentID int64, rawIdempotencyKey string) (*CVAuditExecution, error) {
	key := strings.TrimSpace(rawIdempotencyKey)
	if key != "" {
		existing, findErr := model.Query[models.CVAudit]().
			WhereEq("user_id", user.ID).
			WhereEq("idempotency_key", key).
			First(ctx)
		if findErr == nil {
			subView, walletView, snapErr := LoadBillingSnapshot(ctx, user.ID)
			if snapErr != nil {
				return nil, snapErr
			}
			return &CVAuditExecution{
				Audit:        &existing,
				Subscription: subView,
				Wallet:       walletView,
				Replayed:     true,
			}, nil
		} else if !db.IsNotFound(findErr) {
			return nil, fmt.Errorf("lookup idempotent cv audit: %w", findErr)
		}

		activeHold, holdErr := model.Query[models.CreditHold]().
			WhereEq("user_id", user.ID).
			WhereEq("reference_type", "cv_audit").
			WhereEq("reference_id", key).
			WhereEq("status", models.HoldStatusHeld).
			First(ctx)
		if holdErr == nil && activeHold.ID > 0 {
			return nil, ErrAuditInProgress
		} else if holdErr != nil && !db.IsNotFound(holdErr) {
			return nil, fmt.Errorf("lookup in-flight audit hold: %w", holdErr)
		}
	}

	aiCfg := services.From(ctx).AI
	if strings.TrimSpace(aiCfg.APIKey) == "" {
		return nil, ai.ErrAINotConfigured
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, err
	}
	var (
		auditCVID      *int64
		auditCVVersion *int
	)
	if cvDocumentID > 0 {
		doc, docErr := FindOwnedCVDocument(ctx, user, cvDocumentID)
		if docErr != nil {
			return nil, docErr
		}
		profile = hydrateProfileWithCVDocument(profile, &doc)
		docID := doc.ID
		docVer := doc.Version
		auditCVID = &docID
		auditCVVersion = &docVer
	} else if primaryDoc, pErr := findPrimaryCVDocument(ctx, user.ID); pErr == nil && primaryDoc != nil {
		docID := primaryDoc.ID
		docVer := primaryDoc.Version
		auditCVID = &docID
		auditCVVersion = &docVer
	}

	var vacancyPtr *models.Vacancy
	var vacancyIDPtr *int64
	vacancySnap := ats.VacancySnapshot{}
	if vacancyID > 0 {
		v, findErr := model.Find[models.Vacancy](ctx, vacancyID)
		if findErr != nil {
			return nil, findErr
		}
		vacancyPtr = &v
		vacancyIDPtr = &v.ID
		vacancySnap = vacancyToSnapshot(&v)
	}

	_, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	planSlug := ent.EffectivePlanSlug
	planContextTokens := ent.MaxContextTokens

	pricing, err := SelectAuditModel(ctx, planSlug)
	if err != nil {
		return nil, err
	}

	baseline := ats.ScoreMatch(profileToSnapshot(profile), vacancySnap)
	contextBudget := ai.EffectiveContextTokens(pricing.MaxContextTokens, planContextTokens)
	systemPrompt, userPrompt := ai.ShapeAuditPrompt(profile, vacancyPtr, ai.ATSBaseline{
		Score:           baseline.Score,
		MatchedKeywords: baseline.MatchedKeywords,
		MissingKeywords: baseline.MissingKeywords,
	}, contextBudget)
	holdMicroUSD := ai.EstimateMaxCostMicroUSD(pricing, len(systemPrompt)+len(userPrompt))

	var availMicro int64
	if walletView != nil {
		availMicro = walletView.AvailableMicroUSD
	}
	if availMicro < holdMicroUSD {
		return nil, &InsufficientAuditCreditsError{
			RequiredMicroUSD:  holdMicroUSD,
			AvailableMicroUSD: availMicro,
		}
	}

	refID := cmp.Or(key, fmt.Sprintf("audit_%d_%d", user.ID, date.Now(ctx).UnixNano()))
	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "cv_audit",
		ReferenceID:    refID,
		AmountMicroUSD: holdMicroUSD,
		TTL:            10 * time.Minute,
	})
	if err != nil {
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return nil, &InsufficientAuditCreditsError{
				RequiredMicroUSD:  holdMicroUSD,
				AvailableMicroUSD: availMicro,
			}
		}
		return nil, err
	}

	result, err := ai.CompleteAuditJSON(ctx, aiCfg, pricing, systemPrompt, userPrompt)

	// Detach settlement and refund from request cancellation so Postgres never leaks an open hold.
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err != nil {
		_, _ = billing.RefundHold(detached, hold.ID, models.HoldStatusRefunded)
		return nil, err
	}

	actualMicroUSD := ai.CalculateActualCostMicroUSD(pricing, result.Usage, hold.HeldMicroUSD)
	var keyPtr *string
	if key != "" {
		keyPtr = &key
	}

	audit := models.CVAudit{
		UserID:           user.ID,
		VacancyID:        vacancyIDPtr,
		CVDocumentID:     auditCVID,
		CVVersion:        auditCVVersion,
		HoldID:           &hold.ID,
		Tier:             pricing.Tier,
		ModelUsed:        result.ModelUsed,
		IdempotencyKey:   keyPtr,
		Result:           db.NewJSON(result.Audit),
		PromptTokens:     result.Usage.PromptTokens,
		CompletionTokens: result.Usage.CompletionTokens,
		CachedTokens:     result.Usage.CachedTokens,
		CostMicroUSD:     actualMicroUSD,
	}

	txErr := db.TransactionWithAttempts(detached, 3, func(tx context.Context) error {
		if _, settleErr := billing.SettleCredits(tx, billing.SettleInput{
			HoldID:         hold.ID,
			ActualMicroUSD: actualMicroUSD,
			Metadata: map[string]any{
				"tier":              pricing.Tier,
				"model_used":        result.ModelUsed,
				"prompt_tokens":     result.Usage.PromptTokens,
				"completion_tokens": result.Usage.CompletionTokens,
			},
		}); settleErr != nil {
			return settleErr
		}

		return model.Create(tx, &audit)
	})
	if txErr != nil {
		_, _ = billing.RefundHold(detached, hold.ID, models.HoldStatusRefunded)
		if key != "" {
			if existing, findErr := model.Query[models.CVAudit]().
				WhereEq("user_id", user.ID).
				WhereEq("idempotency_key", key).
				First(detached); findErr == nil {
				nextSub, nextWallet, _ := LoadBillingSnapshot(detached, user.ID)
				return &CVAuditExecution{
					Audit:        &existing,
					Subscription: nextSub,
					Wallet:       nextWallet,
					Replayed:     true,
				}, nil
			}
		}
		return nil, fmt.Errorf("finalize cv audit: %w", txErr)
	}

	nextSub, nextWallet, snapErr := LoadBillingSnapshot(detached, user.ID)
	if snapErr != nil {
		return nil, snapErr
	}

	return &CVAuditExecution{
		Audit:        &audit,
		Subscription: nextSub,
		Wallet:       nextWallet,
		Replayed:     false,
	}, nil
}
