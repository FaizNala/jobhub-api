package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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

var ErrHunterInProgress = errors.New("a hunter discovery stream is already running")

type HunterPartialSettlementError struct {
	Cause error
}

func (e *HunterPartialSettlementError) Error() string {
	return e.Cause.Error()
}

func (e *HunterPartialSettlementError) Unwrap() error {
	return e.Cause
}

func IsHunterPartialSettlement(err error) bool {
	var partial *HunterPartialSettlementError
	return errors.As(err, &partial)
}

type HunterExecutionOutcome struct {
	Message      *models.HunterMessage `json:"message"`
	Session      *models.HunterSession `json:"session"`
	Subscription *SubscriptionView     `json:"subscription"`
	Wallet       *WalletView           `json:"wallet"`
	Mutated      []string              `json:"mutated,omitempty"`
	Replayed     bool                  `json:"-"`
}

type HunterFocusInput struct {
	PipelineItemID int64
	VacancyID      int64
	CVDocumentID   int64
	AuditID        int64
}

type PreparedHunterExecution struct {
	User                *models.User
	Session             models.HunterSession
	Prompt              string
	IdempotencyKey      string
	Attachment          *ai.HunterAttachment
	Profile             *models.CandidateProfile
	CVsByID             map[int64]*models.CVDocument
	CVVersionsByID      map[int64]int
	ActiveCVID          int64
	Focus               *ai.HunterFocusContext
	SessionFocusToStore *models.HunterSessionFocus
	MessageFocusMeta    *models.HunterSessionFocus
	History             []models.HunterMessage
	Pricing             models.AIModelConfig
	Hold                *models.CreditHold
	PlanContextMax      int
	ReplayOutcome       *HunterExecutionOutcome
}

type HunterStreamCallbacks struct {
	OnStep  func(models.HunterStatusStep) error
	OnJobs  func([]models.Vacancy) error
	OnDelta func(string) error
}

func PrepareHunterExecution(
	ctx context.Context,
	user *models.User,
	sessionID int64,
	rawPrompt string,
	rawIdempotencyKey string,
	attachment *ai.HunterAttachment,
) (*PreparedHunterExecution, error) {
	return PrepareHunterExecutionWithFocus(
		ctx,
		user,
		sessionID,
		rawPrompt,
		rawIdempotencyKey,
		attachment,
		HunterFocusInput{},
	)
}

func PrepareHunterExecutionWithFocus(
	ctx context.Context,
	user *models.User,
	sessionID int64,
	rawPrompt string,
	rawIdempotencyKey string,
	attachment *ai.HunterAttachment,
	focusInput HunterFocusInput,
) (*PreparedHunterExecution, error) {
	prompt := strings.TrimSpace(rawPrompt)
	if prompt == "" && attachment != nil {
		prompt = "Extract my attached CV and update my CV Studio profile"
	}
	var (
		session models.HunterSession
		err     error
	)

	if sessionID > 0 {
		session, err = FindOwnedHunterSession(ctx, user.ID, sessionID)
		if err != nil {
			return nil, err
		}
	} else {
		sessions, listErr := ListHunterSessions(ctx, user)
		if listErr != nil {
			return nil, listErr
		}
		if len(sessions) > 0 {
			session = sessions[0]
		} else {
			created, createErr := CreateHunterSession(ctx, user, "New Hunt")
			if createErr != nil {
				return nil, createErr
			}
			session = *created
		}
	}

	key := strings.TrimSpace(rawIdempotencyKey)
	if key != "" {
		existing, findErr := model.Query[models.HunterMessage]().
			WhereEq("session_id", session.ID).
			WhereEq("idempotency_key", key).
			First(ctx)
		if findErr == nil {
			subView, walletView, snapErr := LoadBillingSnapshot(ctx, user.ID)
			if snapErr != nil {
				return nil, snapErr
			}
			return &PreparedHunterExecution{
				ReplayOutcome: &HunterExecutionOutcome{
					Message:      &existing,
					Session:      &session,
					Subscription: subView,
					Wallet:       walletView,
					Replayed:     true,
				},
			}, nil
		} else if !db.IsNotFound(findErr) {
			return nil, fmt.Errorf("lookup idempotent hunter message: %w", findErr)
		}
	}

	// Enforce 1 active stream per user to prevent parallel double-spend or overlapping writes.
	activeHold, holdErr := model.Query[models.CreditHold]().
		WhereEq("user_id", user.ID).
		WhereEq("reference_type", "hunter_prompt").
		WhereEq("status", models.HoldStatusHeld).
		First(ctx)
	if holdErr == nil && activeHold.ID > 0 && activeHold.ExpiresAt.After(date.Now(ctx).UTC()) {
		return nil, ErrHunterInProgress
	} else if holdErr != nil && !db.IsNotFound(holdErr) {
		return nil, fmt.Errorf("check active hunter hold: %w", holdErr)
	}

	if strings.TrimSpace(services.From(ctx).AI.APIKey) == "" {
		return nil, ai.ErrAINotConfigured
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, err
	}

	trackedJobs, _ := model.Query[models.PipelineItem]().
		WhereEq("user_id", user.ID).
		With("vacancy").
		OrderByDesc("updated_at").
		Limit(15).
		Get(ctx)

	explicitFocus := focusInput.PipelineItemID > 0 || focusInput.VacancyID > 0 || focusInput.CVDocumentID > 0 || focusInput.AuditID > 0
	effectiveFocus := focusInput
	if !explicitFocus && session.FocusContext != nil {
		effectiveFocus.PipelineItemID = session.FocusContext.V.PipelineItemID
		effectiveFocus.VacancyID = session.FocusContext.V.VacancyID
		effectiveFocus.CVDocumentID = session.FocusContext.V.CVDocumentID
		effectiveFocus.AuditID = session.FocusContext.V.AuditID
	}

	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	cvDocs, _ := model.Query[models.CVDocument]().
		WhereEq("user_id", user.ID).
		WhereNull("archived_at").
		OrderByDesc("is_primary").
		OrderBy("kind").
		OrderBy("id").
		Get(ctx)
	roIDs := computeReadOnlyBaseCVIDs(cvDocs, ent.MaxBaseCVs)
	cvsByID := make(map[int64]*models.CVDocument, len(cvDocs))
	cvVersionsByID := make(map[int64]int, len(cvDocs))
	var primaryCV *models.CVDocument
	for i := range cvDocs {
		if _, ro := roIDs[cvDocs[i].ID]; ro {
			cvDocs[i].IsReadOnly = true
		}
		docCopy := cvDocs[i]
		cvsByID[docCopy.ID] = &docCopy
		cvVersionsByID[docCopy.ID] = docCopy.Version
		if docCopy.IsPrimary {
			primaryCV = &docCopy
		}
	}

	if effectiveFocus.CVDocumentID == 0 && effectiveFocus.AuditID > 0 {
		if a, aErr := model.Query[models.CVAudit]().
			WhereEq("id", effectiveFocus.AuditID).
			WhereEq("user_id", user.ID).
			First(ctx); aErr == nil && a.CVDocumentID != nil && *a.CVDocumentID > 0 {
			effectiveFocus.CVDocumentID = *a.CVDocumentID
		}
	}
	var activeCV *models.CVDocument
	var activeCVID int64
	if effectiveFocus.CVDocumentID > 0 {
		if doc, ok := cvsByID[effectiveFocus.CVDocumentID]; ok {
			activeCV = doc
			activeCVID = doc.ID
		}
	}
	if activeCV == nil && primaryCV != nil {
		activeCVID = primaryCV.ID
	}
	if activeCV != nil {
		profile = hydrateProfileWithCVDocument(profile, activeCV)
	}

	focus := resolveHunterFocusContext(ctx, user.ID, profile, effectiveFocus, trackedJobs, cvDocs, activeCV)
	var sessionFocusToStore *models.HunterSessionFocus
	var msgFocusMeta *models.HunterSessionFocus
	if explicitFocus {
		sessionFocusToStore = buildFocusMetaFromResolved(focus)
		msgFocusMeta = sessionFocusToStore
	} else if session.FocusContext != nil {
		copyFocus := session.FocusContext.V
		msgFocusMeta = &copyFocus
	}

	history, err := ListHunterMessages(ctx, user, session.ID)
	if err != nil {
		return nil, err
	}

	_, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	planSlug := ent.EffectivePlanSlug
	planContextTokens := ent.MaxContextTokens

	pricing, err := SelectAuditModel(ctx, planSlug)
	if err != nil {
		return nil, err
	}

	if attachment != nil && len(attachment.Data) > 0 && strings.TrimSpace(attachment.ExtractedText) == "" {
		if extracted, extractErr := ai.ExtractPDFText(attachment.Data, 16000); extractErr == nil {
			attachment.ExtractedText = extracted
		}
	}

	budget := ai.EffectiveContextTokens(pricing.MaxContextTokens, planContextTokens)
	aiCfg := services.From(ctx).AI
	initialMessages := ai.BuildHunterPlanMessagesForGateway(aiCfg.BaseURL, history, profile, prompt, focus, attachment)
	estChars := serializedMessagesChars(initialMessages)
	if estChars == 0 {
		_, estChars = ai.ShapeHunterMessages(history, profile, prompt, nil, budget)
	}
	holdMicroUSD := ai.EstimateMaxCostMicroUSD(pricing, estChars+1200)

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

	refID := cmp.Or(key, fmt.Sprintf("hunt_%d_%d", user.ID, date.Now(ctx).UnixNano()))
	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "hunter_prompt",
		ReferenceID:    refID,
		AmountMicroUSD: holdMicroUSD,
		TTL:            15 * time.Minute,
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrHunterInProgress
		}
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return nil, &InsufficientAuditCreditsError{
				RequiredMicroUSD:  holdMicroUSD,
				AvailableMicroUSD: availMicro,
			}
		}
		return nil, err
	}

	return &PreparedHunterExecution{
		User:                user,
		Session:             session,
		Prompt:              prompt,
		IdempotencyKey:      key,
		Attachment:          attachment,
		Profile:             profile,
		CVsByID:             cvsByID,
		CVVersionsByID:      cvVersionsByID,
		ActiveCVID:          activeCVID,
		Focus:               focus,
		SessionFocusToStore: sessionFocusToStore,
		MessageFocusMeta:    msgFocusMeta,
		History:             history,
		Pricing:             pricing,
		Hold:                hold,
		PlanContextMax:      budget,
	}, nil
}

func RunHunterExecution(
	ctx context.Context,
	prep *PreparedHunterExecution,
	callbacks HunterStreamCallbacks,
) (*HunterExecutionOutcome, error) {
	if prep.ReplayOutcome != nil {
		return prep.ReplayOutcome, nil
	}

	aiCfg := services.From(ctx).AI
	nowMs := date.Now(ctx).UnixMilli()
	steps := make([]models.HunterStatusStep, 0, 4)

	pushStep := func(id, label, status string, meta map[string]any) error {
		step := models.HunterStatusStep{
			ID:        id,
			Label:     label,
			Status:    status,
			Timestamp: date.Now(ctx).UnixMilli(),
			Meta:      meta,
		}
		replaced := false
		for i := range steps {
			if steps[i].ID == id {
				steps[i] = step
				replaced = true
				break
			}
		}
		if !replaced {
			steps = append(steps, step)
		}
		if callbacks.OnStep != nil {
			return callbacks.OnStep(step)
		}
		return nil
	}

	if err := pushStep("step-intent", "Analyzing request and workspace context", models.HunterStepRunning, nil); err != nil {
		return nil, settleOrRefundHunterHold(ctx, prep, ai.CompletionUsage{}, "", err)
	}

	const maxToolTurns = 5
	planMessages := ai.BuildHunterPlanMessagesForGateway(
		aiCfg.BaseURL,
		prep.History,
		prep.Profile,
		prep.Prompt,
		prep.Focus,
		prep.Attachment,
	)
	state := &hunterExecState{
		vacancies: []models.Vacancy{},
		mutated:   make(map[string]bool),
	}

	var (
		totalUsage    ai.CompletionUsage
		lastModelUsed string
		finalContent  string
		intentPlanned bool
		nudged        bool
		forceToolNext bool
	)

	accumulateUsage := func(res *ai.HunterTurnResult) {
		if res == nil {
			return
		}
		totalUsage.PromptTokens += res.Usage.PromptTokens
		totalUsage.CompletionTokens += res.Usage.CompletionTokens
		totalUsage.CachedTokens += res.Usage.CachedTokens
		totalUsage.CostUSD += res.Usage.CostUSD
		state.spentUsage = totalUsage
		lastModelUsed = cmp.Or(res.ModelUsed, lastModelUsed)
	}

	for turnIdx := 0; turnIdx < maxToolTurns; turnIdx++ {
		if turnIdx > 0 {
			if expErr := ensureHunterHoldCoversNextTurn(ctx, prep, totalUsage, planMessages); expErr != nil {
				if errors.Is(expErr, billing.ErrInsufficientCredits) {
					break
				}
				return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, expErr)
			}
		}
		toolChoice := "auto"
		if forceToolNext {
			toolChoice = "required"
			forceToolNext = false
		}
		turn, turnErr := ai.RunHunterStreamTurn(
			ctx,
			aiCfg,
			prep.Pricing,
			planMessages,
			turnIdx == 0 && prep.Attachment != nil,
			toolChoice,
			callbacks.OnDelta,
		)
		accumulateUsage(turn)
		if turnErr != nil {
			return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, turnErr)
		}
		if !intentPlanned {
			if err := pushStep("step-intent", "Planned career co-pilot actions", models.HunterStepCompleted, nil); err != nil {
				return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, err)
			}
			intentPlanned = true
		}

		if len(turn.ToolCalls) == 0 {
			if turnIdx == 0 && ai.LooksLikeLegacyIntentJSON(turn.Content) {
				intent := ai.ParseHunterIntentArgs(turn.Content)
				if ai.HasIntentCriteria(intent) {
					if _, searchErr := runHunterVacancySearch(ctx, state, intent, pushStep, callbacks); searchErr != nil {
						return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, searchErr)
					}
					planMessages = append(planMessages, turn.AssistantMessage)
					planMessages = append(planMessages, map[string]any{
						"role":    "user",
						"content": buildLegacySearchSummaryPrompt(state.vacancies),
					})
					break
				}
			}
			if !nudged && turnIdx == 0 && ai.NeedsToolExecutionRecovery(turn.Content, prep.Attachment != nil) {
				nudged = true
				forceToolNext = true
				planMessages = append(planMessages, turn.AssistantMessage)
				planMessages = append(planMessages, map[string]any{
					"role":    "user",
					"content": "Execute the required tool call immediately instead of announcing it. You already have the full CV in <candidate_context>, focused role in <focused_context>, and saved applications in <tracked_jobs>. Call the appropriate tool now (such as update_cv_profile, update_tracker_item, score_ats_match, or search_vacancies) or return the complete answer.",
				})
				continue
			}
			finalContent = turn.Content
			if !turn.StreamedContent && finalContent != "" && callbacks.OnDelta != nil {
				if cbErr := callbacks.OnDelta(finalContent); cbErr != nil {
					return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, cbErr)
				}
			}
			break
		}

		state.spentUsage = totalUsage
		toolMessages, _, execErr := executeHunterToolCalls(ctx, prep, state, turn.ToolCalls, pushStep, callbacks)
		if state.extraUsage.PromptTokens > 0 || state.extraUsage.CompletionTokens > 0 || state.extraUsage.CostUSD > 0 {
			totalUsage.PromptTokens += state.extraUsage.PromptTokens
			totalUsage.CompletionTokens += state.extraUsage.CompletionTokens
			totalUsage.CachedTokens += state.extraUsage.CachedTokens
			totalUsage.CostUSD += state.extraUsage.CostUSD
			state.spentUsage = totalUsage
			state.extraUsage = ai.CompletionUsage{}
		}
		if execErr != nil {
			return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, execErr)
		}
		planMessages = append(planMessages, turn.AssistantMessage)
		planMessages = append(planMessages, toolMessages...)
	}

	if strings.TrimSpace(finalContent) == "" {
		if expErr := ensureHunterHoldCoversNextTurn(ctx, prep, totalUsage, planMessages); expErr != nil {
			if !errors.Is(expErr, billing.ErrInsufficientCredits) {
				return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, expErr)
			}
			finalContent = "I ran out of AI credits before finishing this turn. Any completed actions above were saved; top up your credits to continue."
			if callbacks.OnDelta != nil {
				_ = callbacks.OnDelta(finalContent)
			}
		} else {
			finalTurn, finalErr := ai.RunHunterStreamTurn(
				ctx,
				aiCfg,
				prep.Pricing,
				planMessages,
				false,
				"",
				callbacks.OnDelta,
			)
			accumulateUsage(finalTurn)
			if finalErr != nil {
				return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, finalErr)
			}
			finalContent = finalTurn.Content
			if !finalTurn.StreamedContent && finalContent != "" && callbacks.OnDelta != nil {
				if cbErr := callbacks.OnDelta(finalContent); cbErr != nil {
					return nil, settleOrRefundHunterHold(ctx, prep, totalUsage, lastModelUsed, cbErr)
				}
			}
		}
	}

	vacancies := state.vacancies
	suggestedPrompts := []string{}
	if len(vacancies) > 0 {
		suggestedPrompts = ai.BuildSuggestedFollowups(vacancies, state.cvUpdated)
	} else if state.mutated["pipeline"] {
		suggestedPrompts = []string{
			"Review my tracked applications",
			"Draft a follow-up email for my top application",
		}
	} else if state.cvUpdated {
		suggestedPrompts = ai.BuildSuggestedFollowups(nil, true)
	}
	modelUsed := cmp.Or(lastModelUsed, prep.Pricing.ModelID)

	// Detach settlement & persistence from client cancellation so partial/completed streams never leak open holds.
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	actualMicroUSD := ai.CalculateActualCostMicroUSD(prep.Pricing, totalUsage, prep.Hold.HeldMicroUSD)

	var keyPtr *string
	if prep.IdempotencyKey != "" {
		keyPtr = &prep.IdempotencyKey
	}

	var msgCtx models.HunterMessageContext
	hasMsgCtx := false
	if prep.Attachment != nil && strings.TrimSpace(prep.Attachment.Name) != "" {
		msgCtx.AttachmentName = trimPipelineRunes(strings.TrimSpace(prep.Attachment.Name), 120)
		hasMsgCtx = true
	}
	if prep.MessageFocusMeta != nil {
		focusCopy := *prep.MessageFocusMeta
		msgCtx.Focus = &focusCopy
		hasMsgCtx = true
	}

	userMsg := models.HunterMessage{
		SessionID:        prep.Session.ID,
		Role:             models.HunterRoleUser,
		Content:          prep.Prompt,
		Steps:            db.NewJSON([]models.HunterStatusStep{}),
		Jobs:             db.NewJSON([]models.Vacancy{}),
		SuggestedPrompts: db.NewJSON([]string{}),
	}
	if hasMsgCtx {
		ctxJSON := db.NewJSON(msgCtx)
		userMsg.ContextMeta = &ctxJSON
	}
	agentMsg := models.HunterMessage{
		SessionID:        prep.Session.ID,
		Role:             models.HunterRoleAgent,
		Content:          finalContent,
		Steps:            db.NewJSON(steps),
		Jobs:             db.NewJSON(vacancies),
		SuggestedPrompts: db.NewJSON(suggestedPrompts),
		HoldID:           &prep.Hold.ID,
		ModelUsed:        &modelUsed,
		PromptTokens:     totalUsage.PromptTokens,
		CompletionTokens: totalUsage.CompletionTokens,
		CachedTokens:     totalUsage.CachedTokens,
		CostMicroUSD:     actualMicroUSD,
		IdempotencyKey:   keyPtr,
	}

	nextTitle := prep.Session.Title
	if strings.EqualFold(strings.TrimSpace(nextTitle), "New Hunt") || strings.TrimSpace(nextTitle) == "" {
		titleSeed := prep.Prompt
		if prep.Focus != nil && prep.Focus.PipelineItem != nil && prep.Focus.PipelineItem.Vacancy != nil {
			titleSeed = prep.Focus.PipelineItem.Vacancy.Title + " @ " + prep.Focus.PipelineItem.Vacancy.Company
		} else if prep.Focus != nil && prep.Focus.Vacancy != nil {
			titleSeed = prep.Focus.Vacancy.Title + " @ " + prep.Focus.Vacancy.Company
		}
		runes := []rune(titleSeed)
		if len(runes) > 36 {
			nextTitle = strings.TrimSpace(string(runes[:36])) + "..."
		} else {
			nextTitle = titleSeed
		}
	}
	snippet := fmt.Sprintf("Found %d active %s.", len(vacancies), pluralizeRole(len(vacancies)))
	if len(vacancies) == 0 {
		if state.mutated["pipeline"] && state.cvUpdated {
			snippet = "Updated CV Studio & Tracker."
		} else if state.mutated["pipeline"] {
			snippet = "Updated Application Tracker."
		} else if state.cvUpdated {
			snippet = "Updated CV Studio profile."
		} else if preview := trimPipelineRunes(strings.ReplaceAll(finalContent, "\n", " "), 80); preview != "" {
			snippet = preview
		}
	}

	mutated := make([]string, 0, len(state.mutated))
	for k := range state.mutated {
		mutated = append(mutated, k)
	}
	slices.Sort(mutated)

	if txErr := db.TransactionWithAttempts(detached, 3, func(tx context.Context) error {
		if _, settleErr := billing.SettleCredits(tx, billing.SettleInput{
			HoldID:         prep.Hold.ID,
			ActualMicroUSD: actualMicroUSD,
			Metadata: map[string]any{
				"session_id":        prep.Session.ID,
				"model_used":        modelUsed,
				"prompt_tokens":     totalUsage.PromptTokens,
				"completion_tokens": totalUsage.CompletionTokens,
				"timestamp_ms":      nowMs,
			},
		}); settleErr != nil {
			return settleErr
		}
		if err := model.Create(tx, &userMsg); err != nil {
			return err
		}
		if err := model.Create(tx, &agentMsg); err != nil {
			return err
		}
		sessionUpdates := db.Values{
			"title":            nextTitle,
			"last_snippet":     snippet,
			"jobs_found_count": prep.Session.JobsFoundCount + len(vacancies),
		}
		if prep.SessionFocusToStore != nil {
			sessionUpdates["focus_context"] = db.NewJSON(*prep.SessionFocusToStore)
		}
		return model.Update(tx, &prep.Session, sessionUpdates)
	}); txErr != nil {
		refundCtx, refundCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer refundCancel()
		_, _ = billing.RefundHold(refundCtx, prep.Hold.ID, models.HoldStatusRefunded)
		return nil, fmt.Errorf("finalize hunter execution: %w", txErr)
	}
	if prep.SessionFocusToStore != nil {
		focusJSON := db.NewJSON(*prep.SessionFocusToStore)
		prep.Session.FocusContext = &focusJSON
	}

	nextSub, nextWallet, snapErr := LoadBillingSnapshot(detached, prep.User.ID)
	if snapErr != nil {
		return nil, snapErr
	}

	return &HunterExecutionOutcome{
		Message:      &agentMsg,
		Session:      &prep.Session,
		Subscription: nextSub,
		Wallet:       nextWallet,
		Mutated:      mutated,
		Replayed:     false,
	}, nil
}

func settleOrRefundHunterHold(ctx context.Context, prep *PreparedHunterExecution, usage ai.CompletionUsage, modelUsed string, cause error) error {
	if prep == nil || prep.Hold == nil {
		return cause
	}
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	// Settle whenever upstream tokens were spent so SSE disconnects never grant free tool-loop executions.
	if usage.PromptTokens > 0 || usage.CompletionTokens > 0 || usage.CostUSD > 0 {
		actualMicroUSD := ai.CalculateActualCostMicroUSD(prep.Pricing, usage, prep.Hold.HeldMicroUSD)
		if _, settleErr := billing.SettleCredits(detached, billing.SettleInput{
			HoldID:         prep.Hold.ID,
			ActualMicroUSD: actualMicroUSD,
			Metadata: map[string]any{
				"session_id":        prep.Session.ID,
				"model_used":        cmp.Or(modelUsed, prep.Pricing.ModelID),
				"prompt_tokens":     usage.PromptTokens,
				"completion_tokens": usage.CompletionTokens,
				"partial_abort":     true,
			},
		}); settleErr == nil && actualMicroUSD > 0 {
			return &HunterPartialSettlementError{Cause: cause}
		}
		return cause
	}
	_, _ = billing.RefundHold(detached, prep.Hold.ID, models.HoldStatusRefunded)
	return cause
}

func ensureHunterHoldCoversNextTurn(ctx context.Context, prep *PreparedHunterExecution, spentSoFar ai.CompletionUsage, messages []map[string]any) error {
	if prep == nil || prep.Hold == nil {
		return nil
	}
	spentMicro := ai.CalculateActualCostMicroUSD(prep.Pricing, spentSoFar, 0)
	nextEst := ai.EstimateMaxCostMicroUSD(prep.Pricing, serializedMessagesChars(messages)+800)
	needed := spentMicro + nextEst
	if needed <= prep.Hold.HeldMicroUSD {
		return nil
	}
	delta := needed - prep.Hold.HeldMicroUSD
	expanded, err := billing.ExpandHold(ctx, prep.Hold.ID, delta)
	if err != nil {
		return err
	}
	prep.Hold = expanded
	return nil
}

func serializedMessagesChars(messages []map[string]any) int {
	if len(messages) == 0 {
		return 0
	}
	raw, err := json.Marshal(messages)
	if err != nil {
		return 0
	}
	return len(raw)
}
