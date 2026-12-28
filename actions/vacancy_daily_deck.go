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

	"app/app/scraper"
	"app/models"
)

var (
	ErrDailyDeckLimitReached = errors.New("daily match deck limit reached")
	deckWIBLocation          = time.FixedZone("WIB", 7*3600)
)

type DailyDeckQuota struct {
	Limit          int    `json:"limit"`
	UsedToday      int    `json:"used_today"`
	RemainingToday int    `json:"remaining_today"`
	ResetsAt       string `json:"resets_at"`
}

func deckDateAndReset(now time.Time) (string, string) {
	local := now.In(deckWIBLocation)
	dayKey := local.Format("2006-01-02")
	nextMidnight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, deckWIBLocation)
	return dayKey, nextMidnight.UTC().Format(time.RFC3339)
}

type DailyDeckInput struct {
	Limit           int
	CVDocumentID    int64
	ExcludePipeline bool
}

type DailyDeckCVSummary struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	TargetRole   string `json:"target_role"`
	IsPrimary    bool   `json:"is_primary"`
	MatchedCount int    `json:"matched_count"`
}

type DailyDeckResult struct {
	Items          []models.Vacancy     `json:"items"`
	ActiveCVs      []DailyDeckCVSummary `json:"active_cvs"`
	MultiCVEnabled bool                 `json:"multi_cv_enabled"`
	Quota          DailyDeckQuota       `json:"quota"`
}

func LoadUserMatchingCVs(
	ctx context.Context,
	user *models.User,
	requestedCVID int64,
) (*models.CandidateProfile, []models.CVDocument, *models.CVDocument, ResolvedEntitlements, error) {
	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, nil, nil, ent, err
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, nil, nil, ent, err
	}

	if requestedCVID > 0 {
		doc, findErr := FindOwnedCVDocument(ctx, user, requestedCVID)
		if findErr != nil {
			return nil, nil, nil, ent, findErr
		}
		var primary *models.CVDocument
		if doc.IsPrimary {
			p := doc
			primary = &p
		}
		return profile, []models.CVDocument{doc}, primary, ent, nil
	}

	baseDocs, err := model.Query[models.CVDocument]().
		WhereEq("user_id", user.ID).
		WhereEq("kind", models.CVKindBase).
		WhereNull("archived_at").
		OrderByDesc("is_primary").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, nil, nil, ent, fmt.Errorf("load matching base cvs: %w", err)
	}

	roIDs := computeReadOnlyBaseCVIDs(baseDocs, ent.MaxBaseCVs)
	var primary *models.CVDocument
	eligible := make([]models.CVDocument, 0, len(baseDocs))
	for i := range baseDocs {
		if _, ro := roIDs[baseDocs[i].ID]; ro {
			baseDocs[i].IsReadOnly = true
		}
		if baseDocs[i].IsPrimary {
			p := baseDocs[i]
			primary = &p
		}
		if !ent.MultiCVMatching {
			if baseDocs[i].IsPrimary {
				eligible = append(eligible, baseDocs[i])
			}
			continue
		}
		if !baseDocs[i].IsReadOnly && (baseDocs[i].IsPrimary || baseDocs[i].IncludeInMatching) {
			eligible = append(eligible, baseDocs[i])
		}
	}

	return profile, eligible, primary, ent, nil
}

// ScoreVacancyForCV computes a normalized 0-100 relevance score for a single CV using its own overrides.
func ScoreVacancyForCV(
	v models.Vacancy,
	profile *models.CandidateProfile,
	cv *models.CVDocument,
	targetCountries map[string]struct{},
) (int, []string, bool) {
	roleTokens := make(map[string]struct{})
	skillTokens := make(map[string]struct{})
	skillLabels := make(map[string]string)

	addRoleWords := func(raw string) {
		for _, tok := range splitMeaningfulWords(raw) {
			roleTokens[tok] = struct{}{}
		}
	}
	addSkillList := func(items []string) {
		for _, item := range items {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			lower := strings.ToLower(trimmed)
			if !isRankingStopWord(lower) {
				skillLabels[lower] = trimmed
			}
			for _, tok := range splitMeaningfulWords(trimmed) {
				skillTokens[tok] = struct{}{}
				if _, exists := skillLabels[tok]; !exists {
					skillLabels[tok] = trimmed
				}
			}
		}
	}

	var workModels []string
	var minSalaryMonthlyUSD int64
	if profile != nil && profile.Preferences != nil {
		workModels = profile.Preferences.V.WorkModels
		if profile.Preferences.V.SalaryMin != nil && *profile.Preferences.V.SalaryMin > 0 {
			minSalaryMonthlyUSD = scraper.EstimateMonthlyUSD(
				*profile.Preferences.V.SalaryMin,
				profile.Preferences.V.SalaryCurrency,
				profile.Preferences.V.SalaryPeriod,
			)
		}
	}

	if cv != nil {
		addRoleWords(cv.TargetRole)
		addRoleWords(cv.Headline)
		// Include global preferences.target_roles on the primary CV so broad CV titles (e.g. "Software & Technology") keep specific target roles.
		if cv.IsPrimary && profile != nil && profile.Preferences != nil {
			for _, r := range profile.Preferences.V.TargetRoles {
				addRoleWords(r)
			}
		}
		addSkillList(cv.HardSkills.V)
		addSkillList(cv.Skills.V)
		if cv.WorkplaceTypesOverride != nil && len(cv.WorkplaceTypesOverride.V) > 0 {
			workModels = cv.WorkplaceTypesOverride.V
		}
		if cv.SalaryMinOverride != nil && *cv.SalaryMinOverride > 0 {
			curr := "IDR"
			period := "monthly"
			if profile != nil && profile.Preferences != nil {
				curr = cmp.Or(profile.Preferences.V.SalaryCurrency, curr)
				period = cmp.Or(profile.Preferences.V.SalaryPeriod, period)
			}
			minSalaryMonthlyUSD = scraper.EstimateMonthlyUSD(*cv.SalaryMinOverride, curr, period)
		}
	} else if profile != nil {
		addRoleWords(profile.Headline)
		if profile.Preferences != nil {
			for _, r := range profile.Preferences.V.TargetRoles {
				addRoleWords(r)
			}
		}
		addSkillList(profile.HardSkills.V)
		addSkillList(profile.Skills.V)
	}

	// 1. Role / title alignment (up to 35 pts).
	// Ignore unambiguous non-role/field listings unless the candidate explicitly targets those terms.
	isMismatchedNoise := isMismatchedNoiseTitle(v.Title, roleTokens)
	titleTokens := splitMeaningfulWords(v.Title)
	specificRoleHits := 0
	genericRoleHits := 0
	seenRole := make(map[string]struct{})
	for _, tok := range titleTokens {
		if _, dup := seenRole[tok]; dup {
			continue
		}
		seenRole[tok] = struct{}{}
		if _, hit := roleTokens[tok]; !hit {
			continue
		}
		if _, isGeneric := genericRoleWords[tok]; isGeneric {
			genericRoleHits++
		} else {
			specificRoleHits++
		}
	}
	roleHits := specificRoleHits + genericRoleHits
	roleAligned := !isMismatchedNoise && (specificRoleHits >= 1 || roleHits >= 2)
	roleScore := 0
	if !isMismatchedNoise {
		switch {
		case specificRoleHits >= 2:
			roleScore = 35
		case specificRoleHits == 1 && genericRoleHits >= 1:
			roleScore = 32
		case specificRoleHits == 1:
			roleScore = 24
		case genericRoleHits >= 2:
			roleScore = 20
		case genericRoleHits == 1:
			roleScore = 8
		}
	}

	// 2. Skill / tag / requirement overlap (up to 35 pts).
	vacSkillFields := make([]string, 0, len(v.Tags.V)+len(v.Requirements.V)+1)
	vacSkillFields = append(vacSkillFields, v.Tags.V...)
	vacSkillFields = append(vacSkillFields, v.Requirements.V...)
	vacSkillFields = append(vacSkillFields, v.Title)

	matchedSkills := make([]string, 0, 5)
	seenMatchedSkill := make(map[string]struct{})
	skillHits := 0
	for _, field := range vacSkillFields {
		for _, tok := range splitMeaningfulWords(field) {
			if _, isGeneric := genericRoleWords[tok]; isGeneric {
				continue
			}
			if _, hit := skillTokens[tok]; !hit {
				continue
			}
			if _, dup := seenMatchedSkill[tok]; dup {
				continue
			}
			seenMatchedSkill[tok] = struct{}{}
			skillHits++
			if len(matchedSkills) < 5 {
				label := cmp.Or(skillLabels[tok], tok)
				if !slices.ContainsFunc(matchedSkills, func(s string) bool { return strings.EqualFold(s, label) }) {
					matchedSkills = append(matchedSkills, label)
				}
			}
		}
	}
	skillScore := min(35, skillHits*10)
	if isMismatchedNoise {
		skillScore = 0
		matchedSkills = matchedSkills[:0]
	}

	// 3. Location / country / city compatibility (up to 15 pts).
	locationScore := 4
	if v.CountryCode != nil && *v.CountryCode != "" {
		if _, ok := targetCountries[strings.ToUpper(*v.CountryCode)]; ok {
			locationScore = 10
			if matchesPreferredCity(v.Location, profile) {
				locationScore = 15
			}
		} else if len(targetCountries) > 0 {
			locationScore = 0
		}
	} else if v.WorkplaceType == models.WorkplaceRemote {
		locationScore = 8
	}

	// 4. Workplace type match (up to 10 pts).
	workplaceScore := 5
	if len(workModels) > 0 {
		workplaceScore = 0
		for _, wm := range workModels {
			if strings.EqualFold(strings.TrimSpace(wm), v.WorkplaceType) {
				workplaceScore = 10
				break
			}
		}
	}

	// 5. Salary floor match (up to 5 pts; unknown salary gets 0 instead of free points).
	salaryScore := 0
	if minSalaryMonthlyUSD > 0 && v.SalaryCurrency != nil && (v.SalaryMax != nil || v.SalaryMin != nil) {
		amt := int64(0)
		if v.SalaryMax != nil {
			amt = *v.SalaryMax
		} else if v.SalaryMin != nil {
			amt = *v.SalaryMin
		}
		estUSD := scraper.EstimateMonthlyUSD(amt, *v.SalaryCurrency, derefPtrStr(v.SalaryPeriod))
		if estUSD >= minSalaryMonthlyUSD {
			salaryScore = 5
		}
	}

	total := min(100, max(0, roleScore+skillScore+locationScore+workplaceScore+salaryScore))
	return total, matchedSkills, roleAligned
}

var genericRoleWords = map[string]struct{}{
	"engineer": {}, "manager": {}, "lead": {}, "specialist": {}, "analyst": {},
	"developer": {}, "officer": {}, "staff": {}, "senior": {}, "junior": {},
	"intern": {}, "internship": {}, "associate": {}, "assistant": {}, "head": {},
	"director": {}, "coordinator": {}, "executive": {}, "supervisor": {},
	"management": {}, "maintenance": {}, "field": {}, "collection": {},
	"security": {}, "support": {}, "spesialis": {}, "teknisi": {}, "bangunan": {},
	"daily": {}, "worker": {}, "domisili": {}, "representative": {},
	"consultant": {}, "administrator": {}, "technology": {}, "systems": {},
	"system": {}, "engineering": {}, "development": {}, "operations": {},
}

var noiseRoleKeywords = []string{
	"satpam", "security guard", "kasir", "cashier", "cook", "chef", "koki",
	"barista", "waiter", "pelayan", "crew outlet", "therapist", "terapis",
	"guru", "teacher", "tutor", "driver", "kurir", "supir", "cleaning service",
	"housekeeping", "maintenance bangunan", "daily worker", "collector",
	"field collector", "penagihan", "hse", "ehs", "k3", "teknisi hp", "teknisi ac",
	"teknisi listrik",
}

func isMismatchedNoiseTitle(title string, roleTokens map[string]struct{}) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	if lower == "" {
		return false
	}
	for _, kw := range noiseRoleKeywords {
		if !containsPhraseBoundary(lower, kw) {
			continue
		}
		if candidateTargetsKeyword(roleTokens, kw) {
			return false
		}
		return true
	}
	return false
}

func containsPhraseBoundary(text, phrase string) bool {
	idx := strings.Index(text, phrase)
	if idx < 0 {
		return false
	}
	beforeOK := idx == 0 || isWordSep(rune(text[idx-1]))
	afterIdx := idx + len(phrase)
	afterOK := afterIdx >= len(text) || isWordSep(rune(text[afterIdx]))
	return beforeOK && afterOK
}

func isWordSep(r rune) bool {
	return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
}

func candidateTargetsKeyword(roleTokens map[string]struct{}, kw string) bool {
	parts := splitMeaningfulWords(kw)
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		if _, ok := roleTokens[p]; ok {
			return true
		}
	}
	return false
}

func matchesPreferredCity(vacLocation string, profile *models.CandidateProfile) bool {
	if profile == nil || strings.TrimSpace(vacLocation) == "" {
		return false
	}
	vacLoc := strings.ToLower(vacLocation)
	var locations []string
	if profile.Preferences != nil {
		locations = append(locations, profile.Preferences.V.TargetLocations...)
	}
	if strings.TrimSpace(profile.Location) != "" {
		locations = append(locations, profile.Location)
	}
	for _, loc := range locations {
		for _, part := range strings.Split(loc, ",") {
			city := strings.ToLower(strings.TrimSpace(part))
			if len(city) < 4 || city == "indonesia" || city == "singapore" || city == "malaysia" || city == "worldwide" || city == "remote" {
				continue
			}
			if strings.Contains(vacLoc, city) {
				return true
			}
		}
	}
	return false
}

func AnnotateVacanciesWithMatchMeta(
	vacancies []models.Vacancy,
	profile *models.CandidateProfile,
	eligibleCVs []models.CVDocument,
) {
	if len(vacancies) == 0 {
		return
	}
	var targetCountries map[string]struct{}
	if profile != nil {
		targetCountries = extractProfileCountries(profile)
	}

	for i := range vacancies {
		if len(eligibleCVs) == 0 {
			score, matchedSkills, roleAligned := ScoreVacancyForCV(vacancies[i], profile, nil, targetCountries)
			vacancies[i].MatchMeta = &models.VacancyMatchMeta{
				Score:         score,
				IsFallback:    !roleAligned,
				MatchedSkills: matchedSkills,
			}
			continue
		}

		bestIdx := 0
		bestScore := -1
		var bestSkills []string
		bestAligned := false
		for j := range eligibleCVs {
			cv := &eligibleCVs[j]
			score, skills, aligned := ScoreVacancyForCV(vacancies[i], profile, cv, targetCountries)
			better := score > bestScore
			if score == bestScore {
				cur := &eligibleCVs[bestIdx]
				if cv.IsPrimary && !cur.IsPrimary {
					better = true
				} else if cv.IsPrimary == cur.IsPrimary && cv.ID < cur.ID {
					better = true
				}
			}
			if better {
				bestIdx = j
				bestScore = score
				bestSkills = skills
				bestAligned = aligned
			}
		}

		winner := eligibleCVs[bestIdx]
		winID := winner.ID
		vacancies[i].MatchMeta = &models.VacancyMatchMeta{
			Score:          bestScore,
			MatchedCVID:    &winID,
			MatchedCVTitle: winner.Title,
			MatchedCVRole:  winner.TargetRole,
			IsFallback:     winner.IsPrimary && !bestAligned,
			MatchedSkills:  bestSkills,
		}
	}
}

func BuildDailyMatchDeck(ctx context.Context, user *models.User, input DailyDeckInput) (*DailyDeckResult, error) {
	profile, eligibleCVs, _, ent, err := LoadUserMatchingCVs(ctx, user, input.CVDocumentID)
	if err != nil {
		return nil, err
	}

	dayKey, resetsAt := deckDateAndReset(date.Now(ctx))
	deckLimit := max(1, ent.DailyDeckLimit)
	actionRows, _ := model.Query[models.UserDeckAction]().
		WhereEq("user_id", user.ID).
		Get(ctx)
	usedToday := 0
	excludedVacancyIDs := make(map[int64]struct{}, len(actionRows))
	for _, row := range actionRows {
		if row.VacancyID > 0 {
			excludedVacancyIDs[row.VacancyID] = struct{}{}
		}
		if row.ActionDate == dayKey {
			usedToday++
		}
	}
	remaining := max(0, deckLimit-usedToday)
	quota := DailyDeckQuota{
		Limit:          deckLimit,
		UsedToday:      usedToday,
		RemainingToday: remaining,
		ResetsAt:       resetsAt,
	}

	summaries := make([]DailyDeckCVSummary, 0, len(eligibleCVs))
	if remaining == 0 {
		for _, d := range eligibleCVs {
			summaries = append(summaries, DailyDeckCVSummary{
				ID:         d.ID,
				Title:      d.Title,
				TargetRole: d.TargetRole,
				IsPrimary:  d.IsPrimary,
			})
		}
		return &DailyDeckResult{
			Items:          []models.Vacancy{},
			ActiveCVs:      summaries,
			MultiCVEnabled: ent.MultiCVMatching && len(eligibleCVs) > 1,
			Quota:          quota,
		}, nil
	}

	limit := remaining
	if input.Limit > 0 && input.Limit < limit {
		limit = input.Limit
	}

	if input.ExcludePipeline {
		if rows, pErr := model.Query[models.PipelineItem]().
			WhereEq("user_id", user.ID).
			Get(ctx); pErr == nil {
			for _, row := range rows {
				if row.VacancyID > 0 {
					excludedVacancyIDs[row.VacancyID] = struct{}{}
				}
			}
		}
	}

	targetCountries := extractProfileCountries(profile)
	pool, err := LoadRelevantCandidatePool(ctx, profile, eligibleCVs, targetCountries, max(limit*4, 200))
	if err != nil {
		return nil, fmt.Errorf("query daily deck pool: %w", err)
	}

	freshShellCutoff := date.Now(ctx).UTC().Add(-3 * time.Minute)
	candidates := make([]models.Vacancy, 0, len(pool))
	freshShellIDs := make(map[int64]struct{})
	for _, v := range pool {
		if _, excluded := excludedVacancyIDs[v.ID]; excluded {
			continue
		}
		if len(targetCountries) > 0 && !vacancyCompatibleWithCountries(v, targetCountries) {
			continue
		}
		if isVacancyUnhydratedOrTeaser(v) && v.HydrationAttempts == 0 && !v.CreatedAt.IsZero() && v.CreatedAt.UTC().After(freshShellCutoff) {
			freshShellIDs[v.ID] = struct{}{}
		}
		candidates = append(candidates, v)
	}

	AnnotateVacanciesWithMatchMeta(candidates, profile, eligibleCVs)
	slices.SortStableFunc(candidates, func(a, b models.Vacancy) int {
		aScore, bScore := 0, 0
		if a.MatchMeta != nil {
			aScore = a.MatchMeta.Score
		}
		if b.MatchMeta != nil {
			bScore = b.MatchMeta.Score
		}
		if aScore != bScore {
			return cmp.Compare(bScore, aScore)
		}
		if a.PostedAtTS != nil || b.PostedAtTS != nil {
			if a.PostedAtTS == nil {
				return 1
			}
			if b.PostedAtTS == nil {
				return -1
			}
			if !a.PostedAtTS.Equal(*b.PostedAtTS) {
				if a.PostedAtTS.After(*b.PostedAtTS) {
					return -1
				}
				return 1
			}
		}
		return cmp.Compare(b.ID, a.ID)
	})

	// Prioritize aligned ready jobs, then aligned fresh shells, then fallback ready, then fallback fresh shells.
	readyAligned := make([]models.Vacancy, 0, len(candidates))
	freshAligned := make([]models.Vacancy, 0)
	readyFallback := make([]models.Vacancy, 0)
	freshFallback := make([]models.Vacancy, 0)
	for _, v := range candidates {
		_, isFresh := freshShellIDs[v.ID]
		isAligned := v.MatchMeta != nil && !v.MatchMeta.IsFallback && v.MatchMeta.Score >= 30
		switch {
		case isAligned && !isFresh:
			readyAligned = append(readyAligned, v)
		case isAligned && isFresh:
			freshAligned = append(freshAligned, v)
		case !isAligned && !isFresh:
			readyFallback = append(readyFallback, v)
		default:
			freshFallback = append(freshFallback, v)
		}
	}
	ordered := make([]models.Vacancy, 0, len(candidates))
	if len(readyAligned)+len(freshAligned) > 0 {
		ordered = append(ordered, readyAligned...)
		ordered = append(ordered, freshAligned...)
	} else {
		ordered = append(ordered, readyFallback...)
		ordered = append(ordered, freshFallback...)
	}
	if ent.MultiCVMatching && input.CVDocumentID == 0 && len(eligibleCVs) > 1 {
		ordered = interleaveVacanciesByCV(ordered, eligibleCVs)
	}
	ordered = CapConsecutiveCompany(ordered, 2)
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}

	countsByCV := make(map[int64]int, len(eligibleCVs))
	for _, v := range ordered {
		if v.MatchMeta != nil && v.MatchMeta.MatchedCVID != nil {
			countsByCV[*v.MatchMeta.MatchedCVID]++
		}
	}

	summaries = make([]DailyDeckCVSummary, 0, len(eligibleCVs))
	for _, d := range eligibleCVs {
		summaries = append(summaries, DailyDeckCVSummary{
			ID:           d.ID,
			Title:        d.Title,
			TargetRole:   d.TargetRole,
			IsPrimary:    d.IsPrimary,
			MatchedCount: countsByCV[d.ID],
		})
	}

	return &DailyDeckResult{
		Items:          ordered,
		ActiveCVs:      summaries,
		MultiCVEnabled: ent.MultiCVMatching && len(eligibleCVs) > 1,
		Quota:          quota,
	}, nil
}

// RecordDeckAction persists a pass/save decision for today's WIB window and enforces the plan's dynamic daily_deck_limit.
func RecordDeckAction(ctx context.Context, user *models.User, vacancyID int64, action string) (DailyDeckQuota, error) {
	if _, err := model.Find[models.Vacancy](ctx, vacancyID); err != nil {
		return DailyDeckQuota{}, err
	}
	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return DailyDeckQuota{}, err
	}
	deckLimit := max(1, ent.DailyDeckLimit)
	now := date.Now(ctx).UTC()
	dayKey, resetsAt := deckDateAndReset(now)

	var quota DailyDeckQuota
	txErr := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		existing, lookupErr := model.Query[models.UserDeckAction]().
			WhereEq("user_id", user.ID).
			WhereEq("vacancy_id", vacancyID).
			LockForUpdate().
			First(tx)
		if lookupErr != nil && !db.IsNotFound(lookupErr) {
			return lookupErr
		}

		todayCount, countErr := model.Query[models.UserDeckAction]().
			WhereEq("user_id", user.ID).
			WhereEq("action_date", dayKey).
			Count(tx)
		if countErr != nil {
			return countErr
		}

		isAlreadyCountedToday := lookupErr == nil && existing.ActionDate == dayKey
		if !isAlreadyCountedToday && int(todayCount) >= deckLimit {
			quota = DailyDeckQuota{
				Limit:          deckLimit,
				UsedToday:      int(todayCount),
				RemainingToday: 0,
				ResetsAt:       resetsAt,
			}
			return ErrDailyDeckLimitReached
		}

		if db.IsNotFound(lookupErr) {
			rec := models.UserDeckAction{
				UserID:     user.ID,
				VacancyID:  vacancyID,
				Action:     action,
				ActionDate: dayKey,
			}
			if cErr := model.Create(tx, &rec); cErr != nil {
				return cErr
			}
			todayCount++
		} else {
			if uErr := model.Update(tx, &existing, db.Values{
				"action":      action,
				"action_date": dayKey,
				"updated_at":  now,
			}); uErr != nil {
				return uErr
			}
			if !isAlreadyCountedToday {
				todayCount++
			}
		}

		quota = DailyDeckQuota{
			Limit:          deckLimit,
			UsedToday:      int(todayCount),
			RemainingToday: max(0, deckLimit-int(todayCount)),
			ResetsAt:       resetsAt,
		}
		return nil
	})
	return quota, txErr
}

// UndoDeckAction removes today's recorded deck action for vacancyID and returns updated quota.
func UndoDeckAction(ctx context.Context, user *models.User, vacancyID int64) (DailyDeckQuota, error) {
	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return DailyDeckQuota{}, err
	}
	deckLimit := max(1, ent.DailyDeckLimit)
	dayKey, resetsAt := deckDateAndReset(date.Now(ctx))

	if _, delErr := db.Table("user_deck_actions").
		WhereEq("user_id", user.ID).
		WhereEq("vacancy_id", vacancyID).
		WhereEq("action_date", dayKey).
		Delete(ctx); delErr != nil {
		return DailyDeckQuota{}, delErr
	}

	todayCount, countErr := model.Query[models.UserDeckAction]().
		WhereEq("user_id", user.ID).
		WhereEq("action_date", dayKey).
		Count(ctx)
	if countErr != nil {
		return DailyDeckQuota{}, countErr
	}
	return DailyDeckQuota{
		Limit:          deckLimit,
		UsedToday:      int(todayCount),
		RemainingToday: max(0, deckLimit-int(todayCount)),
		ResetsAt:       resetsAt,
	}, nil
}

// LoadRelevantCandidatePool pulls targeted category and workplace subsets before falling back to newest listings,
// avoiding pool starvation when a single scrape batch floods the newest 300 rows with On-Site general jobs.
func LoadRelevantCandidatePool(
	ctx context.Context,
	profile *models.CandidateProfile,
	eligibleCVs []models.CVDocument,
	targetCountries map[string]struct{},
	minTarget int,
) ([]models.Vacancy, error) {
	allowedCountries := make([]string, 0, len(targetCountries))
	for cc := range targetCountries {
		allowedCountries = append(allowedCountries, cc)
	}
	slices.Sort(allowedCountries)

	applyCountryFilter := func(q *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
		if len(allowedCountries) == 0 {
			return q
		}
		return q.WhereGroup(func(inner *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
			return inner.WhereIn("country_code", allowedCountries).OrWhereGroup(func(rem *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
				return rem.WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code")
			})
		})
	}

	seen := make(map[int64]struct{})
	out := make([]models.Vacancy, 0, max(minTarget, 240))
	addRows := func(rows []models.Vacancy) {
		for _, r := range rows {
			if _, dup := seen[r.ID]; dup {
				continue
			}
			seen[r.ID] = struct{}{}
			out = append(out, r)
		}
	}

	cats := inferCandidateCategories(profile, eligibleCVs)
	workplaces := collectPreferredWorkplaces(profile, eligibleCVs)

	if len(cats) > 0 && len(workplaces) > 0 {
		q := applyCountryFilter(model.Query[models.Vacancy]().WhereEq("is_active", true)).
			WhereIn("category", cats).
			WhereIn("workplace_type", workplaces).
			OrderByRaw("posted_at_ts DESC NULLS LAST").
			OrderByDesc("id").
			Limit(200)
		if rows, err := q.Get(ctx); err == nil {
			addRows(rows)
		}
	}

	if len(cats) > 0 {
		q := applyCountryFilter(model.Query[models.Vacancy]().WhereEq("is_active", true)).
			WhereIn("category", cats).
			OrderByRaw("posted_at_ts DESC NULLS LAST").
			OrderByDesc("id").
			Limit(200)
		if rows, err := q.Get(ctx); err == nil {
			addRows(rows)
		}
	}

	if len(workplaces) > 0 && len(out) < minTarget {
		q := applyCountryFilter(model.Query[models.Vacancy]().WhereEq("is_active", true)).
			WhereIn("workplace_type", workplaces).
			OrderByRaw("posted_at_ts DESC NULLS LAST").
			OrderByDesc("id").
			Limit(120)
		if rows, err := q.Get(ctx); err == nil {
			addRows(rows)
		}
	}

	if len(out) < minTarget {
		q := applyCountryFilter(model.Query[models.Vacancy]().WhereEq("is_active", true)).
			OrderByRaw("posted_at_ts DESC NULLS LAST").
			OrderByDesc("id").
			Limit(200)
		rows, err := q.Get(ctx)
		if err != nil {
			return nil, err
		}
		addRows(rows)
	}

	return out, nil
}

func inferCandidateCategories(profile *models.CandidateProfile, eligibleCVs []models.CVDocument) []string {
	seen := make(map[string]struct{})
	add := func(cat string) {
		if cat == "" || cat == "general" {
			return
		}
		seen[cat] = struct{}{}
	}
	addText := func(text string) {
		t := strings.TrimSpace(text)
		if t == "" {
			return
		}
		if cat := scraper.InferCategory("", t, ""); cat != "" && cat != "general" {
			add(cat)
		}
		lower := strings.ToLower(t)
		if strings.Contains(lower, "software") || strings.Contains(lower, "fullstack") || strings.Contains(lower, "backend") || strings.Contains(lower, "frontend") {
			add("tech")
		}
		if strings.Contains(lower, "product") || strings.Contains(lower, "project lead") || strings.Contains(lower, "project manager") {
			add("product")
			add("tech")
		}
		if strings.Contains(lower, "barista") || strings.Contains(lower, "chef") || strings.Contains(lower, "cook") {
			seen["general"] = struct{}{}
		}
	}
	for _, cv := range eligibleCVs {
		addText(cv.TargetRole)
		addText(cv.Headline)
		if cv.IsPrimary && profile != nil && profile.Preferences != nil {
			for _, r := range profile.Preferences.V.TargetRoles {
				addText(r)
			}
		}
	}
	if len(eligibleCVs) == 0 && profile != nil {
		addText(profile.Headline)
		if profile.Preferences != nil {
			for _, r := range profile.Preferences.V.TargetRoles {
				addText(r)
			}
		}
	}
	out := make([]string, 0, len(seen))
	for cat := range seen {
		out = append(out, cat)
	}
	slices.Sort(out)
	return out
}

func collectPreferredWorkplaces(profile *models.CandidateProfile, eligibleCVs []models.CVDocument) []string {
	seen := make(map[string]struct{})
	addList := func(items []string) {
		for _, item := range items {
			if t := strings.TrimSpace(item); t != "" {
				seen[t] = struct{}{}
			}
		}
	}
	for _, cv := range eligibleCVs {
		if cv.WorkplaceTypesOverride != nil && len(cv.WorkplaceTypesOverride.V) > 0 {
			addList(cv.WorkplaceTypesOverride.V)
		} else if profile != nil && profile.Preferences != nil {
			addList(profile.Preferences.V.WorkModels)
		}
	}
	if len(eligibleCVs) == 0 && profile != nil && profile.Preferences != nil {
		addList(profile.Preferences.V.WorkModels)
	}
	out := make([]string, 0, len(seen))
	for wm := range seen {
		out = append(out, wm)
	}
	slices.Sort(out)
	return out
}

// interleaveVacanciesByCV round-robins matches across active Role CVs so high-volume roles cannot bury secondary ones.
func interleaveVacanciesByCV(items []models.Vacancy, cvs []models.CVDocument) []models.Vacancy {
	queues := make(map[int64][]models.Vacancy, len(cvs))
	order := make([]int64, 0, len(cvs))
	for _, cv := range cvs {
		order = append(order, cv.ID)
	}
	var unassigned []models.Vacancy
	for _, v := range items {
		if v.MatchMeta != nil && v.MatchMeta.MatchedCVID != nil {
			id := *v.MatchMeta.MatchedCVID
			queues[id] = append(queues[id], v)
		} else {
			unassigned = append(unassigned, v)
		}
	}

	out := make([]models.Vacancy, 0, len(items))
	for len(out)+len(unassigned) < len(items) {
		progressed := false
		for _, id := range order {
			q := queues[id]
			if len(q) == 0 {
				continue
			}
			out = append(out, q[0])
			queues[id] = q[1:]
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return append(out, unassigned...)
}

func CapConsecutiveCompany(items []models.Vacancy, maxConsecutive int) []models.Vacancy {
	if len(items) <= maxConsecutive || maxConsecutive <= 0 {
		return items
	}
	out := make([]models.Vacancy, 0, len(items))
	deferred := make([]models.Vacancy, 0)
	lastCompany := ""
	streak := 0

	for _, item := range items {
		comp := strings.ToLower(strings.TrimSpace(item.Company))
		if comp != "" && comp == lastCompany && streak >= maxConsecutive {
			deferred = append(deferred, item)
			continue
		}
		out = append(out, item)
		if comp == lastCompany {
			streak++
		} else {
			lastCompany = comp
			streak = 1
		}
	}
	return append(out, deferred...)
}
