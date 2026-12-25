package actions

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/cveval"
	"app/models"
)

var ErrAuditTargetCVMissing = errors.New("target CV document for this audit is unavailable")

type ApplyCVAuditFixesInput struct {
	RewriteIndices  []int
	AddKeywords     []string
	ExpectedVersion *int
	ApplyAll        bool
}

type SkippedAuditRewrite struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

type ApplyCVAuditFixesResult struct {
	AuditID         int64                 `json:"audit_id"`
	CVDocument      *models.CVDocument    `json:"cv_document"`
	AppliedRewrites []int                 `json:"applied_rewrites"`
	SkippedRewrites []SkippedAuditRewrite `json:"skipped_rewrites"`
	AddedKeywords   []string              `json:"added_keywords"`
	Version         int                   `json:"version"`
}

// ApplyCVAuditFixes deterministically applies saved audit rewrites and missing keywords to the
// audited CV document at 0 AI credit cost using in-place replacement and optimistic locking.
func ApplyCVAuditFixes(ctx context.Context, user *models.User, auditID int64, input ApplyCVAuditFixesInput) (*ApplyCVAuditFixesResult, error) {
	audit, err := model.Query[models.CVAudit]().
		WhereEq("id", auditID).
		WhereEq("user_id", user.ID).
		First(ctx)
	if err != nil {
		return nil, err
	}

	var doc models.CVDocument
	if audit.CVDocumentID != nil && *audit.CVDocumentID > 0 {
		doc, err = FindOwnedCVDocument(ctx, user, *audit.CVDocumentID)
		if err != nil {
			return nil, ErrAuditTargetCVMissing
		}
	} else {
		// Reject audits whose original CV was deleted instead of applying them to the primary CV.
		if audit.CVTitle != nil && strings.TrimSpace(*audit.CVTitle) != "" {
			return nil, ErrAuditTargetCVMissing
		}
		primary, pErr := findPrimaryCVDocument(ctx, user.ID)
		if pErr != nil || primary == nil {
			return nil, ErrAuditTargetCVMissing
		}
		doc, err = FindOwnedCVDocument(ctx, user, primary.ID)
		if err != nil {
			return nil, ErrAuditTargetCVMissing
		}
	}

	if doc.IsReadOnly {
		return nil, ErrCVDocumentReadOnly
	}
	if input.ExpectedVersion != nil && doc.Version != *input.ExpectedVersion {
		return nil, ErrCVVersionConflict
	}

	rewrites := audit.Result.V.BulletRewrites
	targetIndices := input.RewriteIndices
	if input.ApplyAll {
		targetIndices = make([]int, len(rewrites))
		for i := range rewrites {
			targetIndices[i] = i
		}
	}

	headline := doc.Headline
	summary := doc.Summary
	exps := make([]models.WorkExperience, len(doc.Experiences.V))
	for i, e := range doc.Experiences.V {
		c := e
		c.Highlights = append([]string(nil), e.Highlights...)
		exps[i] = c
	}
	projs := make([]models.ProjectItem, len(doc.Projects.V))
	for i, p := range doc.Projects.V {
		c := p
		c.TechStack = append([]string(nil), p.TechStack...)
		c.Highlights = append([]string(nil), p.Highlights...)
		projs[i] = c
	}

	applied := make([]int, 0, len(targetIndices))
	skipped := make([]SkippedAuditRewrite, 0)
	seenIdx := make(map[int]struct{}, len(targetIndices))
	var (
		headlineChanged bool
		summaryChanged  bool
		expsChanged     bool
		projsChanged    bool
	)

	for _, idx := range targetIndices {
		if _, dup := seenIdx[idx]; dup {
			continue
		}
		seenIdx[idx] = struct{}{}
		if idx < 0 || idx >= len(rewrites) {
			skipped = append(skipped, SkippedAuditRewrite{Index: idx, Reason: "invalid_index"})
			continue
		}
		rw := rewrites[idx]
		// Refuse unverified numeric claims even on explicit clicks so hallucinated metrics are never saved silently.
		if rw.Verified != nil && !*rw.Verified {
			skipped = append(skipped, SkippedAuditRewrite{Index: idx, Reason: "unverified_claim"})
			continue
		}
		suggested := strings.TrimSpace(rw.Suggested)
		if suggested == "" {
			skipped = append(skipped, SkippedAuditRewrite{Index: idx, Reason: "empty_suggestion"})
			continue
		}

		kind, ok := applySingleAuditRewrite(rw, &headline, &summary, exps, projs)
		if !ok {
			skipped = append(skipped, SkippedAuditRewrite{Index: idx, Reason: "original_not_found"})
			continue
		}
		switch kind {
		case "headline":
			headlineChanged = true
		case "summary":
			summaryChanged = true
		case "experience":
			expsChanged = true
		case "project":
			projsChanged = true
		}
		applied = append(applied, idx)
	}

	addedKeywords := make([]string, 0)
	var (
		hardSkills      []string
		allSkills       []string
		keywordsMutated bool
	)
	if len(input.AddKeywords) > 0 {
		existingHard := make(map[string]struct{}, len(doc.HardSkills.V)+len(doc.Skills.V))
		for _, s := range doc.HardSkills.V {
			existingHard[strings.ToLower(strings.TrimSpace(s))] = struct{}{}
		}
		hardSkills = append([]string(nil), doc.HardSkills.V...)
		for _, kw := range input.AddKeywords {
			clean := strings.TrimSpace(kw)
			if clean == "" || len([]rune(clean)) > 48 || len(strings.Fields(clean)) > 5 || cveval.HasPlaceholder(clean) {
				continue
			}
			key := strings.ToLower(clean)
			if _, exists := existingHard[key]; exists {
				continue
			}
			existingHard[key] = struct{}{}
			hardSkills = append(hardSkills, clean)
			addedKeywords = append(addedKeywords, clean)
		}
		if len(addedKeywords) > 0 {
			allSkills = dedupeStrings(doc.Skills.V, addedKeywords)
			keywordsMutated = true
		}
	}

	if len(applied) == 0 && !keywordsMutated {
		return &ApplyCVAuditFixesResult{
			AuditID:         audit.ID,
			CVDocument:      &doc,
			AppliedRewrites: applied,
			SkippedRewrites: skipped,
			AddedKeywords:   addedKeywords,
			Version:         doc.Version,
		}, nil
	}

	expected := doc.Version
	if input.ExpectedVersion != nil {
		expected = *input.ExpectedVersion
	}
	patch := UpdateCVDocumentInput{ExpectedVersion: &expected}
	if headlineChanged {
		patch.Headline = &headline
	}
	if summaryChanged {
		patch.Summary = &summary
	}
	if expsChanged {
		patch.Experiences = &exps
	}
	if projsChanged {
		patch.Projects = &projs
	}
	if keywordsMutated {
		patch.HardSkills = &hardSkills
		patch.Skills = &allSkills
	}

	var updated *models.CVDocument
	txErr := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		lockedDoc, updErr := updateCVDocumentTx(tx, user, doc.ID, patch)
		if updErr != nil {
			return updErr
		}
		updated = lockedDoc

		lockedAudit, findErr := model.Query[models.CVAudit]().
			WhereEq("id", audit.ID).
			WhereEq("user_id", user.ID).
			LockForUpdate().
			First(tx)
		if findErr != nil {
			return findErr
		}
		auditPatch := db.Values{
			"applied_cv_version": updated.Version,
		}
		if len(applied) > 0 {
			merged := mergeAppliedIndices(lockedAudit.AppliedIndices, applied)
			auditPatch["applied_indices"] = db.NewJSON(merged)
		}
		return model.Update(tx, &lockedAudit, auditPatch)
	})
	if txErr != nil {
		return nil, txErr
	}
	if updated.Kind == models.CVKindBase && updated.IncludeInMatching && strings.TrimSpace(updated.TargetRole) != "" {
		enqueueCVScrapeDemand(ctx, user.ID, updated)
	}

	return &ApplyCVAuditFixesResult{
		AuditID:         audit.ID,
		CVDocument:      updated,
		AppliedRewrites: applied,
		SkippedRewrites: skipped,
		AddedKeywords:   addedKeywords,
		Version:         updated.Version,
	}, nil
}

func mergeAppliedIndices(existing *db.JSON[[]int], added []int) []int {
	seen := make(map[int]struct{}, len(added))
	out := make([]int, 0, len(added))
	if existing != nil {
		for _, idx := range existing.V {
			if _, ok := seen[idx]; ok {
				continue
			}
			seen[idx] = struct{}{}
			out = append(out, idx)
		}
	}
	for _, idx := range added {
		if _, ok := seen[idx]; ok {
			continue
		}
		seen[idx] = struct{}{}
		out = append(out, idx)
	}
	slices.Sort(out)
	return out
}

func applySingleAuditRewrite(
	rw models.CVAuditRewrite,
	headline, summary *string,
	exps []models.WorkExperience,
	projs []models.ProjectItem,
) (string, bool) {
	original := normalizeComparableText(rw.Original)
	suggested := strings.TrimSpace(rw.Suggested)
	targetType := strings.ToLower(strings.TrimSpace(rw.TargetType))
	sourceID := strings.TrimSpace(rw.SourceID)

	// 1. Try deterministic address (target_type + source_id + bullet_index) first.
	switch targetType {
	case "headline":
		if strings.TrimSpace(*headline) == "" || (original != "" && textMatchesOriginal(*headline, original)) {
			*headline = suggested
			return "headline", true
		}
	case "summary":
		if strings.TrimSpace(*summary) == "" || (original != "" && textMatchesOriginal(*summary, original)) {
			*summary = suggested
			return "summary", true
		}
		if original != "" && strings.Contains(normalizeComparableText(*summary), original) {
			if replaced, ok := replaceCaseInsensitive(*summary, strings.TrimSpace(rw.Original), suggested); ok {
				*summary = replaced
				return "summary", true
			}
			return "", false
		}
	case "experience":
		if idx := findExperienceIndex(exps, sourceID); idx >= 0 {
			if replaceInHighlights(exps[idx].Highlights, rw.BulletIndex, original, suggested) {
				return "experience", true
			}
		}
	case "project":
		if idx := findProjectIndex(projs, sourceID); idx >= 0 {
			if replaceInHighlights(projs[idx].Highlights, rw.BulletIndex, original, suggested) {
				return "project", true
			}
		}
	}

	// 2. Safe fallback: exact normalized match across the document for legacy audits without source_id.
	if original == "" {
		return "", false
	}
	if textMatchesOriginal(*headline, original) {
		*headline = suggested
		return "headline", true
	}
	if textMatchesOriginal(*summary, original) {
		*summary = suggested
		return "summary", true
	}
	for i := range exps {
		if replaceInHighlights(exps[i].Highlights, nil, original, suggested) {
			return "experience", true
		}
	}
	for i := range projs {
		if replaceInHighlights(projs[i].Highlights, nil, original, suggested) {
			return "project", true
		}
	}
	return "", false
}

func findExperienceIndex(items []models.WorkExperience, sourceID string) int {
	if sourceID == "" {
		return -1
	}
	for i, e := range items {
		id := strings.TrimSpace(e.ID)
		if id == "" {
			id = fmt.Sprintf("exp-%d", i+1)
		}
		if id == sourceID {
			return i
		}
	}
	return -1
}

func findProjectIndex(items []models.ProjectItem, sourceID string) int {
	if sourceID == "" {
		return -1
	}
	for i, p := range items {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = fmt.Sprintf("proj-%d", i+1)
		}
		if id == sourceID {
			return i
		}
	}
	return -1
}

func replaceInHighlights(highlights []string, bulletIdx *int, normalizedOriginal, suggested string) bool {
	if bulletIdx != nil && *bulletIdx >= 0 && *bulletIdx < len(highlights) {
		if normalizedOriginal == "" || textMatchesOriginal(highlights[*bulletIdx], normalizedOriginal) {
			highlights[*bulletIdx] = suggested
			return true
		}
	}
	if normalizedOriginal == "" {
		return false
	}
	for i, h := range highlights {
		if textMatchesOriginal(h, normalizedOriginal) {
			highlights[i] = suggested
			return true
		}
	}
	return false
}

// textMatchesOriginal accepts exact normalized matches and prefix matches for legacy ellipsis-truncated quotes.
func textMatchesOriginal(candidate, normalizedOriginal string) bool {
	normCandidate := normalizeComparableText(candidate)
	if normalizedOriginal == "" || normCandidate == normalizedOriginal {
		return normCandidate == normalizedOriginal
	}
	for _, suffix := range []string{"...", "\u2026"} {
		if strings.HasSuffix(normalizedOriginal, suffix) {
			prefix := strings.TrimSpace(strings.TrimSuffix(normalizedOriginal, suffix))
			if len([]rune(prefix)) >= 40 && strings.HasPrefix(normCandidate, prefix) {
				return true
			}
		}
	}
	return false
}

func normalizeComparableText(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

func replaceCaseInsensitive(haystack, needle, replacement string) (string, bool) {
	if needle == "" {
		return haystack, false
	}
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(needle))
	if err != nil {
		return haystack, false
	}
	loc := re.FindStringIndex(haystack)
	if loc == nil {
		return haystack, false
	}
	return haystack[:loc[0]] + replacement + haystack[loc[1]:], true
}
