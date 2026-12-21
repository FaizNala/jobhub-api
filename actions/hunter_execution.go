package actions

import (
	"cmp"
	"context"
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
	"app/app/scraper"
	"app/models"
	"app/services"
)

var ErrHunterInProgress = errors.New("a hunter discovery stream is already running")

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
}

type PreparedHunterExecution struct {
	User                *models.User
	Session             models.HunterSession
	Prompt              string
	IdempotencyKey      string
	Attachment          *ai.HunterAttachment
	Profile             *models.CandidateProfile
	Focus               *ai.HunterFocusContext
	SessionFocusToStore *models.HunterSessionFocus
	MessageFocusMeta    *models.HunterSessionFocus
	History             []models.HunterMessage
	Pricing             models.AIModelPricing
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

	explicitFocus := focusInput.PipelineItemID > 0 || focusInput.VacancyID > 0
	effectiveFocus := focusInput
	if !explicitFocus && session.FocusContext != nil {
		effectiveFocus.PipelineItemID = session.FocusContext.V.PipelineItemID
		effectiveFocus.VacancyID = session.FocusContext.V.VacancyID
	}

	focus := resolveHunterFocusContext(ctx, user.ID, profile, effectiveFocus, trackedJobs)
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

	subView, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	planSlug := models.PlanSlugFree
	planContextTokens := 16000
	if subView != nil {
		if subView.PlanSlug != "" {
			planSlug = subView.PlanSlug
		}
		if subView.MaxContextTokens > 0 {
			planContextTokens = subView.MaxContextTokens
		}
	}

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
	_, estChars := ai.ShapeHunterMessages(history, profile, prompt, nil, budget)
	if attachment != nil {
		if len(attachment.ExtractedText) > 0 {
			estChars += min(len(attachment.ExtractedText), 16000)
		} else {
			estChars += min(len(attachment.Data)/8, 12000)
		}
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
		TTL:            5 * time.Minute,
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

	return &PreparedHunterExecution{
		User:                user,
		Session:             session,
		Prompt:              prompt,
		IdempotencyKey:      key,
		Attachment:          attachment,
		Profile:             profile,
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
		refundHunterHold(ctx, prep.Hold.ID)
		return nil, err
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
		lastModelUsed = cmp.Or(res.ModelUsed, lastModelUsed)
	}

	for turnIdx := 0; turnIdx < maxToolTurns; turnIdx++ {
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
		if turnErr != nil {
			refundHunterHold(ctx, prep.Hold.ID)
			return nil, turnErr
		}
		accumulateUsage(turn)
		if !intentPlanned {
			if err := pushStep("step-intent", "Planned career co-pilot actions", models.HunterStepCompleted, nil); err != nil {
				refundHunterHold(ctx, prep.Hold.ID)
				return nil, err
			}
			intentPlanned = true
		}

		if len(turn.ToolCalls) == 0 {
			if turnIdx == 0 && ai.LooksLikeLegacyIntentJSON(turn.Content) {
				intent := ai.ParseHunterIntentArgs(turn.Content)
				if ai.HasIntentCriteria(intent) {
					if searchErr := runHunterVacancySearch(ctx, state, intent, pushStep, callbacks); searchErr != nil {
						refundHunterHold(ctx, prep.Hold.ID)
						return nil, searchErr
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
					refundHunterHold(ctx, prep.Hold.ID)
					return nil, cbErr
				}
			}
			break
		}

		toolMessages, _, execErr := executeHunterToolCalls(ctx, prep, state, turn.ToolCalls, pushStep, callbacks)
		if execErr != nil {
			refundHunterHold(ctx, prep.Hold.ID)
			return nil, execErr
		}
		planMessages = append(planMessages, turn.AssistantMessage)
		planMessages = append(planMessages, toolMessages...)
	}

	if strings.TrimSpace(finalContent) == "" {
		finalTurn, finalErr := ai.RunHunterStreamTurn(
			ctx,
			aiCfg,
			prep.Pricing,
			planMessages,
			false,
			"",
			callbacks.OnDelta,
		)
		if finalErr != nil {
			refundHunterHold(ctx, prep.Hold.ID)
			return nil, finalErr
		}
		accumulateUsage(finalTurn)
		finalContent = finalTurn.Content
		if !finalTurn.StreamedContent && finalContent != "" && callbacks.OnDelta != nil {
			if cbErr := callbacks.OnDelta(finalContent); cbErr != nil {
				refundHunterHold(ctx, prep.Hold.ID)
				return nil, cbErr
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
		_, _ = billing.RefundHold(detached, prep.Hold.ID, models.HoldStatusRefunded)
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

func refundHunterHold(ctx context.Context, holdID int64) {
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = billing.RefundHold(detached, holdID, models.HoldStatusRefunded)
}

func searchHunterVacancies(ctx context.Context, intent ai.HunterIntent) ([]models.Vacancy, error) {
	runQuery := func(withCategory, withWorkplace, withLocation, withKeywords bool) ([]models.Vacancy, error) {
		q := model.Query[models.Vacancy]().WhereEq("is_active", true)

		if withWorkplace && intent.WorkplaceType != "" {
			q = q.WhereEq("workplace_type", intent.WorkplaceType)
		}
		if withCategory && intent.Category != "" {
			q = q.WhereEq("category", intent.Category)
		}
		if withLocation && intent.Location != "" && !strings.EqualFold(intent.Location, "remote") {
			countryCode := scraper.InferCountryCode(intent.Location)
			locPattern := "%" + intent.Location + "%"
			if countryCode != nil {
				cc := *countryCode
				q = q.WhereGroup(func(group *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
					group = group.WhereEq("country_code", cc).OrWhereLike("location", locPattern, false)
					if intent.WorkplaceType == "" || intent.WorkplaceType == models.WorkplaceRemote {
						group = group.OrWhereGroup(func(rem *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
							return rem.WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code")
						})
					}
					return group
				})
			} else {
				q = q.WhereLike("location", locPattern, false)
			}
		}

		candidates, err := q.OrderByDesc("is_featured").OrderByDesc("id").Limit(120).Get(ctx)
		if err != nil {
			return nil, err
		}
		if !withKeywords || len(intent.Keywords) == 0 {
			if len(candidates) > 8 {
				return candidates[:8], nil
			}
			return candidates, nil
		}

		return filterAndRankHunterVacancies(candidates, intent.Keywords, 8), nil
	}

	items, err := runQuery(true, true, true, true)
	if err != nil {
		return nil, fmt.Errorf("search hunter vacancies: %w", err)
	}
	if len(items) > 0 {
		return items, nil
	}

	if intent.Category != "" {
		if relaxed, rErr := runQuery(false, true, true, true); rErr == nil && len(relaxed) > 0 {
			return relaxed, nil
		}
	}
	if (intent.WorkplaceType != "" || intent.Location != "") && len(intent.Keywords) > 0 {
		if relaxed, rErr := runQuery(false, false, false, true); rErr == nil && len(relaxed) > 0 {
			return relaxed, nil
		}
	}

	return []models.Vacancy{}, nil
}

type scoredVacancy struct {
	vacancy models.Vacancy
	score   int
}

func filterAndRankHunterVacancies(candidates []models.Vacancy, keywords []string, limit int) []models.Vacancy {
	normKeywords := make([]string, 0, len(keywords))
	for _, kw := range keywords {
		if k := strings.ToLower(strings.TrimSpace(kw)); k != "" {
			normKeywords = append(normKeywords, k)
		}
	}
	if len(normKeywords) == 0 {
		if len(candidates) > limit {
			return candidates[:limit]
		}
		return candidates
	}

	scored := make([]scoredVacancy, 0, len(candidates))
	for _, v := range candidates {
		if s := scoreVacancyByKeywords(v, normKeywords); s > 0 {
			scored = append(scored, scoredVacancy{vacancy: v, score: s})
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredVacancy) int {
		return cmp.Compare(b.score, a.score)
	})

	out := make([]models.Vacancy, 0, min(len(scored), limit))
	for _, entry := range scored {
		out = append(out, entry.vacancy)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func scoreVacancyByKeywords(v models.Vacancy, keywords []string) int {
	titleLower := strings.ToLower(v.Title)
	companyLower := strings.ToLower(v.Company)
	tagsLower := strings.ToLower(strings.Join(v.Tags.V, " "))
	reqsLower := strings.ToLower(strings.Join(v.Requirements.V, " "))
	descLower := ""
	if v.Description != nil {
		descLower = strings.ToLower(*v.Description)
	}

	total := 0
	for _, kw := range keywords {
		hit := 0
		if strings.Contains(titleLower, kw) {
			hit += 4
		}
		if strings.Contains(tagsLower, kw) {
			hit += 3
		}
		if strings.Contains(reqsLower, kw) {
			hit += 2
		}
		if strings.Contains(companyLower, kw) {
			hit += 2
		}
		if descLower != "" && strings.Contains(descLower, kw) {
			hit += 1
		}
		total += hit
	}
	return total
}

func buildLegacySearchSummaryPrompt(vacancies []models.Vacancy) string {
	if len(vacancies) == 0 {
		return "The vacancy search returned 0 active matches. Reply naturally in the user's language and suggest 1 practical adjustment."
	}
	var b strings.Builder
	b.WriteString("Matched active vacancies from database:\n")
	for i, v := range vacancies {
		fmt.Fprintf(&b, "%d. #%d %s @ %s (%s, %s, %s)\n", i+1, v.ID, v.Title, v.Company, v.Location, v.WorkplaceType, v.Salary)
	}
	b.WriteString("Summarize these matches naturally in the user's language.")
	return b.String()
}

func enqueueHunterDemand(ctx context.Context, intent ai.HunterIntent) {
	query := strings.TrimSpace(strings.Join(intent.Keywords, " "))
	if query == "" {
		query = intent.Category
	}
	if query == "" {
		return
	}
	_ = RecordScrapeDemand(ctx, ScrapeDemandInput{
		Query:         query,
		Location:      intent.Location,
		CountryCode:   scraper.InferCountryCode(intent.Location),
		WorkplaceType: intent.WorkplaceType,
		Category:      intent.Category,
	})
}

func pluralizeRole(n int) string {
	if n == 1 {
		return "role"
	}
	return "roles"
}
