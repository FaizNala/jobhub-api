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
	"app/app/billing"
	"app/models"
	"app/services"
)

const MinEmailDraftCreditsMicroUSD int64 = 5_000

var (
	ErrDraftGenerateInProgress  = errors.New("an email draft generation request with this idempotency key is already running")
	ErrDraftGenerateKeyConflict = errors.New("this idempotency key was already used for another request")
)

type GeneratePipelineDraftInput struct {
	CVDocumentID   int64
	IdempotencyKey string
}

type PipelineDraftExecution struct {
	Item         models.PipelineItem `json:"item"`
	Subscription *SubscriptionView   `json:"subscription"`
	Wallet       *WalletView         `json:"wallet"`
	Replayed     bool                `json:"-"`
	ModelUsed    string              `json:"model_used"`
	CostMicroUSD int64               `json:"cost_micro_usd"`
}

func ExecuteGeneratePipelineDraft(
	ctx context.Context,
	user *models.User,
	item *models.PipelineItem,
	input GeneratePipelineDraftInput,
) (*PipelineDraftExecution, error) {
	key := strings.TrimSpace(input.IdempotencyKey)
	if key != "" {
		existingHold, holdErr := model.Query[models.CreditHold]().
			WhereEq("user_id", user.ID).
			WhereEq("reference_type", "pipeline_email_draft").
			WhereEq("reference_id", key).
			OrderByDesc("id").
			First(ctx)
		if holdErr == nil && existingHold.ID > 0 {
			if existingHold.Status == models.HoldStatusHeld && existingHold.ExpiresAt.After(date.Now(ctx).UTC()) {
				return nil, ErrDraftGenerateInProgress
			}
			if existingHold.Status == models.HoldStatusSettled {
				reloaded, relErr := model.Query[models.PipelineItem]().
					WhereEq("id", item.ID).
					WhereEq("user_id", user.ID).
					With("vacancy").
					First(ctx)
				if relErr != nil {
					return nil, ErrDraftGenerateKeyConflict
				}
				single := []models.PipelineItem{reloaded}
				RefreshPipelineScores(ctx, user, single)
				subView, walletView, _ := LoadBillingSnapshot(ctx, user.ID)
				return &PipelineDraftExecution{
					Item:         single[0],
					Subscription: subView,
					Wallet:       walletView,
					Replayed:     true,
					CostMicroUSD: existingHold.SettledMicroUSD,
				}, nil
			}
		} else if holdErr != nil && !db.IsNotFound(holdErr) {
			return nil, fmt.Errorf("lookup email draft idempotency hold: %w", holdErr)
		}
	}

	aiCfg := services.From(ctx).AI
	if strings.TrimSpace(aiCfg.APIKey) == "" {
		return nil, ai.ErrAINotConfigured
	}

	if err := loadVacancyRelation(ctx, item); err != nil {
		return nil, err
	}
	if item.Vacancy != nil {
		if refreshed, ok := HydrateVacancyOnDemand(ctx, item.Vacancy); ok && refreshed != nil {
			item.Vacancy = refreshed
		}
	}

	var cvDoc *models.CVDocument
	if input.CVDocumentID > 0 {
		doc, err := FindOwnedCVDocument(ctx, user, input.CVDocumentID)
		if err != nil {
			return nil, err
		}
		cvDoc = &doc
	} else if item.CVDocumentID != nil && *item.CVDocumentID > 0 {
		if doc, err := FindOwnedCVDocument(ctx, user, *item.CVDocumentID); err == nil {
			cvDoc = &doc
		}
	} else if primary, err := model.Query[models.CVDocument]().
		WhereEq("user_id", user.ID).
		WhereEq("kind", models.CVKindBase).
		WhereEq("is_primary", true).
		WhereNull("archived_at").
		First(ctx); err == nil {
		cvDoc = &primary
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, err
	}

	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	pricing, err := SelectAuditModel(ctx, ent.EffectivePlanSlug)
	if err != nil {
		return nil, err
	}

	var existingDraft *models.PipelineEmailDraft
	if item.EmailDraft != nil {
		copied := item.EmailDraft.V
		existingDraft = &copied
	}

	contextBudget := ai.EffectiveContextTokens(pricing.MaxContextTokens, ent.MaxContextTokens)
	systemPrompt, userPrompt := ai.ShapeEmailDraftPrompt(profile, cvDoc, item, existingDraft, contextBudget)

	holdMicroUSD := ai.EstimateMaxCostMicroUSD(pricing, len(systemPrompt)+len(userPrompt))
	requiredFloor := max(holdMicroUSD, MinEmailDraftCreditsMicroUSD)

	_, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	var availMicro int64
	if walletView != nil {
		availMicro = walletView.AvailableMicroUSD
	}
	if availMicro < requiredFloor {
		return nil, &InsufficientAuditCreditsError{
			RequiredMicroUSD:  requiredFloor,
			AvailableMicroUSD: availMicro,
		}
	}

	refID := cmp.Or(key, fmt.Sprintf("email_draft_%d_%d_%d", user.ID, item.ID, date.Now(ctx).UnixNano()))
	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "pipeline_email_draft",
		ReferenceID:    refID,
		AmountMicroUSD: holdMicroUSD,
		TTL:            3 * time.Minute,
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrDraftGenerateInProgress
		}
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return nil, &InsufficientAuditCreditsError{
				RequiredMicroUSD:  requiredFloor,
				AvailableMicroUSD: availMicro,
			}
		}
		return nil, err
	}

	res, err := ai.CompleteEmailDraftJSON(ctx, aiCfg, pricing, systemPrompt, userPrompt)
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err != nil {
		_, _ = billing.RefundHold(detached, hold.ID, models.HoldStatusRefunded)
		return nil, err
	}

	existingTo := ""
	if existingDraft != nil {
		existingTo = existingDraft.To
	}
	normalized := NormalizeEmailDraft(&models.PipelineEmailDraft{
		To:      existingTo,
		Subject: res.Draft.Subject,
		Body:    res.Draft.Body,
	})
	if normalized == nil {
		_, _ = billing.RefundHold(detached, hold.ID, models.HoldStatusRefunded)
		return nil, ai.ErrInvalidStructuredOutput
	}

	actualMicroUSD := ai.CalculateActualCostMicroUSD(pricing, res.Usage, hold.HeldMicroUSD)

	txErr := db.TransactionWithAttempts(detached, 3, func(tx context.Context) error {
		meta := map[string]any{
			"pipeline_item_id":  item.ID,
			"stage":             item.Stage,
			"model_used":        res.ModelUsed,
			"prompt_tokens":     res.Usage.PromptTokens,
			"completion_tokens": res.Usage.CompletionTokens,
		}
		if cvDoc != nil {
			meta["cv_document_id"] = cvDoc.ID
		}
		if _, settleErr := billing.SettleCredits(tx, billing.SettleInput{
			HoldID:         hold.ID,
			ActualMicroUSD: actualMicroUSD,
			Metadata:       meta,
		}); settleErr != nil {
			return settleErr
		}
		return model.Update(tx, item, db.Values{
			"email_draft": db.NewJSON(*normalized),
		})
	})
	if txErr != nil {
		refundCtx, refundCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer refundCancel()
		_, _ = billing.RefundHold(refundCtx, hold.ID, models.HoldStatusRefunded)
		return nil, fmt.Errorf("finalize generated email draft: %w", txErr)
	}

	single := []models.PipelineItem{*item}
	RefreshPipelineScores(detached, user, single)
	nextSub, nextWallet, snapErr := LoadBillingSnapshot(detached, user.ID)
	if snapErr != nil {
		return nil, snapErr
	}

	return &PipelineDraftExecution{
		Item:         single[0],
		Subscription: nextSub,
		Wallet:       nextWallet,
		ModelUsed:    res.ModelUsed,
		CostMicroUSD: actualMicroUSD,
	}, nil
}
