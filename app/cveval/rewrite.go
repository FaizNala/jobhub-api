package cveval

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/models"
)

// FinalizeAuditRewrites canonicalizes rewrite targets against the CV, drops Tier-1 invalid rewrites,
// and flags Tier-2 unverified numeric and unowned tech claims.
func FinalizeAuditRewrites(
	profile *models.CandidateProfile,
	doc *models.CVDocument,
	matchedATSKeywords []string,
	missingKeywords []string,
	rewrites []models.CVAuditRewrite,
) ([]models.CVAuditRewrite, []string) {
	v := resolveCVView(profile, doc)
	fullCorpus := BuildGroundingCorpus(profile, doc)
	out := make([]models.CVAuditRewrite, 0, min(len(rewrites), 3))
	dropped := make([]string, 0)

	for i, rw := range rewrites {
		if len(out) >= 3 {
			break
		}
		rw.Section = strings.TrimSpace(rw.Section)
		rw.TargetType = strings.ToLower(strings.TrimSpace(rw.TargetType))
		rw.SourceID = strings.TrimSpace(rw.SourceID)
		rw.Original = strings.TrimSpace(rw.Original)
		rw.Suggested = strings.TrimSpace(rw.Suggested)
		rw.Reason = strings.TrimSpace(rw.Reason)

		if rw.Suggested == "" {
			dropped = append(dropped, fmt.Sprintf("rewrite[%d]:empty_suggestion", i))
			continue
		}
		if HasPlaceholder(rw.Suggested) || hasTrailingEllipsis(rw.Suggested) {
			dropped = append(dropped, fmt.Sprintf("rewrite[%d]:placeholder_in_suggestion", i))
			continue
		}

		canonicalOrig, resolvedType, resolvedID, resolvedBulletIdx, ok := resolveRewriteTarget(v, rw)
		if !ok {
			dropped = append(dropped, fmt.Sprintf("rewrite[%d]:target_not_found", i))
			continue
		}
		rw.Original = canonicalOrig
		rw.TargetType = resolvedType
		rw.SourceID = resolvedID
		if resolvedBulletIdx != nil {
			idxCopy := *resolvedBulletIdx
			rw.BulletIndex = &idxCopy
		}

		if normalizeBulletKey(rw.Suggested) == normalizeBulletKey(rw.Original) {
			dropped = append(dropped, fmt.Sprintf("rewrite[%d]:noop_rewrite", i))
			continue
		}

		if droppedKW := findDroppedMatchedKeyword(rw.Original, rw.Suggested, matchedATSKeywords); droppedKW != "" {
			dropped = append(dropped, fmt.Sprintf("rewrite[%d]:dropped_keyword:%s", i, droppedKW))
			continue
		}

		entityCorpus := BuildEntityCorpus(profile, doc, rw.TargetType, rw.SourceID)
		unverified := FindUnverifiedClaims(entityCorpus, rw.Suggested)
		techClaims := FindUnverifiedTechClaims(fullCorpus, rw.Suggested, missingKeywords)
		rw.UnverifiedClaims = dedupeStringsCI(append(unverified, techClaims...))
		verified := len(rw.UnverifiedClaims) == 0
		rw.Verified = &verified

		out = append(out, rw)
	}

	return out, dropped
}

func dedupeStringsCI(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		k := strings.ToLower(trimmed)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func resolveRewriteTarget(v cvView, rw models.CVAuditRewrite) (canonicalOrig, targetType, sourceID string, bulletIdx *int, ok bool) {
	normOrig := normalizeComparable(rw.Original)

	switch rw.TargetType {
	case "headline":
		if strings.TrimSpace(v.headline) != "" && (normOrig == "" || matchesOrig(v.headline, normOrig)) {
			return v.headline, "headline", "", nil, true
		}
	case "summary":
		if strings.TrimSpace(v.summary) != "" && (normOrig == "" || matchesOrig(v.summary, normOrig)) {
			return v.summary, "summary", "", nil, true
		}
	case "experience":
		if normOrig != "" || (rw.SourceID != "" && rw.BulletIndex != nil) {
			if orig, id, bIdx, hit := matchEntryHighlight(v.experiences, rw.SourceID, rw.BulletIndex, normOrig); hit {
				return orig, "experience", id, &bIdx, true
			}
		}
	case "project":
		if normOrig != "" || (rw.SourceID != "" && rw.BulletIndex != nil) {
			if orig, id, bIdx, hit := matchProjectHighlight(v.projects, rw.SourceID, rw.BulletIndex, normOrig); hit {
				return orig, "project", id, &bIdx, true
			}
		}
	}

	// Fallback: unique normalized match across the whole CV.
	if normOrig == "" {
		return "", "", "", nil, false
	}
	if matchesOrig(v.headline, normOrig) {
		return v.headline, "headline", "", nil, true
	}
	if matchesOrig(v.summary, normOrig) {
		return v.summary, "summary", "", nil, true
	}
	for i, e := range v.experiences {
		for j, h := range e.Highlights {
			if matchesOrig(h, normOrig) {
				bIdx := j
				return h, "experience", entryID(e.ID, "exp", i), &bIdx, true
			}
		}
	}
	for i, p := range v.projects {
		for j, h := range p.Highlights {
			if matchesOrig(h, normOrig) {
				bIdx := j
				return h, "project", entryID(p.ID, "proj", i), &bIdx, true
			}
		}
	}
	return "", "", "", nil, false
}

func matchEntryHighlight(exps []models.WorkExperience, sourceID string, bulletIdx *int, normOrig string) (string, string, int, bool) {
	for i, e := range exps {
		id := entryID(e.ID, "exp", i)
		if sourceID != "" && id != sourceID {
			continue
		}
		if h, idx, hit := pickHighlight(e.Highlights, bulletIdx, normOrig); hit {
			return h, id, idx, true
		}
	}
	return "", "", -1, false
}

func matchProjectHighlight(projs []models.ProjectItem, sourceID string, bulletIdx *int, normOrig string) (string, string, int, bool) {
	for i, p := range projs {
		id := entryID(p.ID, "proj", i)
		if sourceID != "" && id != sourceID {
			continue
		}
		if h, idx, hit := pickHighlight(p.Highlights, bulletIdx, normOrig); hit {
			return h, id, idx, true
		}
	}
	return "", "", -1, false
}

func pickHighlight(highlights []string, bulletIdx *int, normOrig string) (string, int, bool) {
	if bulletIdx != nil && *bulletIdx >= 0 && *bulletIdx < len(highlights) {
		if normOrig == "" || matchesOrig(highlights[*bulletIdx], normOrig) {
			return highlights[*bulletIdx], *bulletIdx, true
		}
	}
	if normOrig == "" {
		return "", -1, false
	}
	for i, h := range highlights {
		if matchesOrig(h, normOrig) {
			return h, i, true
		}
	}
	return "", -1, false
}

func matchesOrig(candidate, normOrig string) bool {
	normCand := normalizeComparable(candidate)
	if normOrig == "" {
		return false
	}
	if normCand == normOrig {
		return true
	}
	for _, suffix := range []string{"...", "\u2026"} {
		if strings.HasSuffix(normOrig, suffix) {
			prefix := strings.TrimSpace(strings.TrimSuffix(normOrig, suffix))
			if len([]rune(prefix)) >= 20 && strings.HasPrefix(normCand, prefix) {
				return true
			}
		}
	}
	return false
}

func normalizeComparable(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

func findDroppedMatchedKeyword(original, suggested string, matchedKeywords []string) string {
	if len(matchedKeywords) == 0 {
		return ""
	}
	origLower := strings.ToLower(original)
	sugLower := strings.ToLower(suggested)
	for _, kw := range matchedKeywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if len([]rune(k)) < 2 {
			continue
		}
		if HasWholeWord(origLower, k) && !HasWholeWord(sugLower, k) {
			return kw
		}
	}
	return ""
}

// HasWholeWord checks whether needle appears in haystack without adjacent word/tech chars.
func HasWholeWord(haystack, needle string) bool {
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)
		beforeOK := true
		if start > 0 {
			r, _ := utf8.DecodeLastRuneInString(haystack[:start])
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#' {
				beforeOK = false
			}
		}
		afterOK := true
		if end < len(haystack) {
			r, _ := utf8.DecodeRuneInString(haystack[end:])
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#' {
				afterOK = false
			}
		}
		if beforeOK && afterOK {
			return true
		}
		_, size := utf8.DecodeRuneInString(haystack[start:])
		offset = start + size
	}
}
