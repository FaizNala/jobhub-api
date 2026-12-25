package ai

import (
	"encoding/json"
	"strconv"
	"strings"
)

func IsHunterReadTool(name string) bool {
	switch strings.TrimSpace(name) {
	case "get_cv_profile", "list_cv_documents", "get_cv_document", "list_cv_audits", "get_cv_audit", "list_tracked_jobs", "get_vacancy_detail", "score_ats_match":
		return true
	default:
		return false
	}
}

// ParseTypedHandleID parses either a prefixed handle (e.g. "cv_42") or a plain numeric ID,
// rejecting mismatched prefixes so LLM calls never cross entity types.
func ParseTypedHandleID(raw any, expectedPrefix string) (int64, error) {
	switch v := raw.(type) {
	case float64:
		if v <= 0 || v != float64(int64(v)) {
			return 0, ErrInvalidStructuredOutput
		}
		return int64(v), nil
	case int64:
		if v <= 0 {
			return 0, ErrInvalidStructuredOutput
		}
		return v, nil
	case int:
		if v <= 0 {
			return 0, ErrInvalidStructuredOutput
		}
		return int64(v), nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return 0, ErrInvalidStructuredOutput
		}
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "_") {
			if expectedPrefix != "" && !strings.HasPrefix(lower, expectedPrefix) {
				return 0, ErrInvalidStructuredOutput
			}
			lower = strings.TrimPrefix(lower, expectedPrefix)
		}
		id, err := strconv.ParseInt(lower, 10, 64)
		if err != nil || id <= 0 {
			return 0, ErrInvalidStructuredOutput
		}
		return id, nil
	default:
		return 0, ErrInvalidStructuredOutput
	}
}

// NeedsToolExecutionRecovery returns true when a short, unstructured assistant message stops
// without calling any tools while deferring work on the user's CV, tracker, or uploaded PDF.
func NeedsToolExecutionRecovery(content string, hasAttachment bool) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || len([]rune(trimmed)) > 320 {
		return false
	}
	if strings.Contains(trimmed, "?") || strings.Contains(trimmed, "```") ||
		strings.Contains(trimmed, "\n|") || strings.Contains(trimmed, "\n- ") ||
		strings.Contains(trimmed, "\n* ") || strings.HasPrefix(trimmed, "#") {
		return false
	}
	if hasAttachment {
		return true
	}
	lower := strings.ToLower(trimmed)
	deferralVerbs := []string{
		"mari ", "sebentar", "akan saya", "langsung ", "tunggu",
		"let me", "i'll ", "i will ", "going to ", "checking ",
		"fetching ", "loading ", "pulling ", "akan ku",
	}
	targetNouns := []string{
		"cv", "profil", "profile", "tracker", "pipeline", "lowongan",
		"job", "role", "ats", "draft", "email", "detail", "data", "section",
	}
	hasVerb := false
	for _, v := range deferralVerbs {
		if strings.Contains(lower, v) {
			hasVerb = true
			break
		}
	}
	if !hasVerb {
		return false
	}
	for _, n := range targetNouns {
		if strings.Contains(lower, n) {
			return true
		}
	}
	return false
}

// LooksLikePrematureToolNarration keeps backward compatibility for callers checking narration deferrals.
func LooksLikePrematureToolNarration(content string) bool {
	return NeedsToolExecutionRecovery(content, false)
}

func looksLikeJSONObject(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "```")
}

func hasIntentCriteria(intent HunterIntent) bool {
	return len(intent.Keywords) > 0 || intent.WorkplaceType != "" || intent.Category != "" || intent.Location != ""
}

func LooksLikeLegacyIntentJSON(raw string) bool {
	return looksLikeJSONObject(raw)
}

func HasIntentCriteria(intent HunterIntent) bool {
	return hasIntentCriteria(intent)
}

func ParseHunterIntentArgs(raw string) HunterIntent {
	return parseHunterIntentJSON(raw)
}

func ParseHunterCVPatchArgs(raw string) (HunterCVPatch, error) {
	return parseHunterCVPatchJSON(raw)
}

func ParseHunterListTrackedArgs(raw string) HunterListTrackedArgs {
	var parsed HunterListTrackedArgs
	_ = unmarshalCleanedJSON(raw, &parsed)
	parsed.Query = trimToRunes(parsed.Query, 120)
	parsed.Stage = strings.ToLower(strings.TrimSpace(parsed.Stage))
	return parsed
}

func ParseHunterVacancyIDArgs(raw string) (HunterVacancyIDArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterVacancyIDArgs{}, err
	}
	vacID, err := parseHandleFromMap(m, "vac_", "vacancy_handle", "vacancy_id")
	if err != nil {
		return HunterVacancyIDArgs{}, err
	}
	out := HunterVacancyIDArgs{VacancyID: vacID}
	if cvID, cvErr := parseHandleFromMap(m, "cv_", "cv_handle", "cv_document_id"); cvErr == nil {
		out.CVDocumentID = cvID
	}
	return out, nil
}

func ParseHunterCVDocumentIDArgs(raw string) (HunterCVDocumentIDArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterCVDocumentIDArgs{}, err
	}
	cvID, err := parseHandleFromMap(m, "cv_", "cv_handle", "cv_document_id")
	if err != nil {
		return HunterCVDocumentIDArgs{}, err
	}
	return HunterCVDocumentIDArgs{CVDocumentID: cvID}, nil
}

func ParseHunterAuditIDArgs(raw string) (HunterAuditIDArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterAuditIDArgs{}, err
	}
	auditID, err := parseHandleFromMap(m, "audit_", "audit_handle", "audit_id")
	if err != nil {
		return HunterAuditIDArgs{}, err
	}
	return HunterAuditIDArgs{AuditID: auditID}, nil
}

func ParseHunterListAuditsArgs(raw string) HunterListAuditsArgs {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterListAuditsArgs{}
	}
	var out HunterListAuditsArgs
	if cvID, err := parseHandleFromMap(m, "cv_", "cv_handle", "cv_document_id"); err == nil {
		out.CVDocumentID = cvID
	}
	if vacID, err := parseHandleFromMap(m, "vac_", "vacancy_handle", "vacancy_id"); err == nil {
		out.VacancyID = vacID
	}
	return out
}

func ParseHunterApplyAuditArgs(raw string) (HunterApplyAuditArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterApplyAuditArgs{}, err
	}
	auditID, err := parseHandleFromMap(m, "audit_", "audit_handle", "audit_id")
	if err != nil {
		return HunterApplyAuditArgs{}, err
	}
	var parsed struct {
		RewriteIndices []int    `json:"rewrite_indices"`
		AddKeywords    []string `json:"add_keywords"`
	}
	_ = unmarshalCleanedJSON(raw, &parsed)
	return HunterApplyAuditArgs{
		AuditID:        auditID,
		RewriteIndices: parsed.RewriteIndices,
		AddKeywords:    parsed.AddKeywords,
	}, nil
}

func ParseHunterCVDocumentPatchArgs(raw string) (HunterCVDocumentPatch, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterCVDocumentPatch{}, err
	}
	cvID, err := parseHandleFromMap(m, "cv_", "cv_handle", "cv_document_id")
	if err != nil {
		return HunterCVDocumentPatch{}, err
	}
	var patch HunterCVDocumentPatch
	if err := unmarshalCleanedJSON(raw, &patch); err != nil {
		return HunterCVDocumentPatch{}, err
	}
	patch.CVDocumentID = cvID
	if strings.EqualFold(strings.TrimSpace(patch.Mode), "replace") {
		patch.Mode = "replace"
	} else {
		patch.Mode = "merge"
	}
	patch.HighlightsMode = normalizeHighlightsMode(patch.HighlightsMode)
	patch.Title = trimToRunes(patch.Title, 255)
	patch.TargetRole = trimToRunes(patch.TargetRole, 255)
	patch.Headline = trimToRunes(patch.Headline, 255)
	patch.Summary = trimToRunes(patch.Summary, 5000)
	return patch, nil
}

func ParseHunterTailorCVArgs(raw string) (HunterTailorCVArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterTailorCVArgs{}, err
	}
	vacID, err := parseHandleFromMap(m, "vac_", "vacancy_handle", "vacancy_id")
	if err != nil {
		return HunterTailorCVArgs{}, err
	}
	out := HunterTailorCVArgs{VacancyID: vacID}
	if srcID, sErr := parseHandleFromMap(m, "cv_", "source_cv_handle", "source_cv_document_id", "source_cv_id"); sErr == nil {
		out.SourceCVID = srcID
	}
	if inst, ok := m["instructions"].(string); ok {
		out.Instructions = trimToRunes(inst, 400)
	}
	return out, nil
}

func ParseHunterTrackerAddArgs(raw string) (HunterTrackerAddArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterTrackerAddArgs{}, err
	}
	vacID, err := parseHandleFromMap(m, "vac_", "vacancy_handle", "vacancy_id")
	if err != nil {
		return HunterTrackerAddArgs{}, err
	}
	var parsed HunterTrackerAddArgs
	_ = unmarshalCleanedJSON(raw, &parsed)
	parsed.VacancyID = vacID
	if cvID, cvErr := parseHandleFromMap(m, "cv_", "cv_handle", "cv_document_id"); cvErr == nil {
		parsed.CVDocumentID = cvID
	}
	parsed.Stage = strings.ToLower(strings.TrimSpace(parsed.Stage))
	parsed.Note = trimToRunes(parsed.Note, 500)
	return parsed, nil
}

func ParseHunterTrackerUpdateArgs(raw string) (HunterTrackerUpdateArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterTrackerUpdateArgs{}, err
	}
	pipeID, err := parseHandleFromMap(m, "pipe_", "pipeline_handle", "pipeline_item_id")
	if err != nil {
		return HunterTrackerUpdateArgs{}, err
	}
	var parsed HunterTrackerUpdateArgs
	_ = unmarshalCleanedJSON(raw, &parsed)
	parsed.PipelineItemID = pipeID
	parsed.Stage = strings.ToLower(strings.TrimSpace(parsed.Stage))
	parsed.Note = trimToRunes(parsed.Note, 500)
	if parsed.EmailDraft != nil {
		parsed.EmailDraft.To = trimToRunes(parsed.EmailDraft.To, 254)
		parsed.EmailDraft.Subject = trimToRunes(parsed.EmailDraft.Subject, 200)
		parsed.EmailDraft.Body = trimToRunes(parsed.EmailDraft.Body, 4000)
	}
	return parsed, nil
}

func ParseHunterTrackerRemoveArgs(raw string) (HunterTrackerRemoveArgs, error) {
	var m map[string]any
	if err := unmarshalCleanedJSON(raw, &m); err != nil {
		return HunterTrackerRemoveArgs{}, err
	}
	pipeID, err := parseHandleFromMap(m, "pipe_", "pipeline_handle", "pipeline_item_id")
	if err != nil {
		return HunterTrackerRemoveArgs{}, err
	}
	return HunterTrackerRemoveArgs{PipelineItemID: pipeID}, nil
}

func parseHandleFromMap(m map[string]any, prefix string, keys ...string) (int64, error) {
	for _, key := range keys {
		raw, exists := m[key]
		if !exists || raw == nil {
			continue
		}
		if id, err := ParseTypedHandleID(raw, prefix); err == nil {
			return id, nil
		}
	}
	return 0, ErrInvalidStructuredOutput
}

func parseHunterCVPatchJSON(raw string) (HunterCVPatch, error) {
	var patch HunterCVPatch
	if err := unmarshalCleanedJSON(raw, &patch); err != nil {
		return HunterCVPatch{}, err
	}
	normalizeHunterCVPatch(&patch)
	return patch, nil
}

func unmarshalCleanedJSON(raw string, dst any) error {
	trimmed := stripJSONCodeFence(raw)
	if trimmed == "" {
		return ErrInvalidStructuredOutput
	}
	return json.Unmarshal([]byte(trimmed), dst)
}

func stripJSONCodeFence(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "```") {
		trimmed = strings.TrimPrefix(trimmed, "```json")
		trimmed = strings.TrimPrefix(trimmed, "```")
		trimmed = strings.TrimSuffix(trimmed, "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	return trimmed
}

func normalizeHighlightsMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "replace":
		return "replace"
	case "append":
		return "append"
	default:
		return ""
	}
}

func normalizeHunterCVPatch(p *HunterCVPatch) {
	if strings.EqualFold(strings.TrimSpace(p.Mode), "replace") {
		p.Mode = "replace"
	} else {
		p.Mode = "merge"
	}
	p.HighlightsMode = normalizeHighlightsMode(p.HighlightsMode)
	p.FullName = trimToRunes(p.FullName, 255)
	p.Headline = trimToRunes(p.Headline, 255)
	p.Summary = trimToRunes(p.Summary, 5000)
	p.Location = trimToRunes(p.Location, 255)

	if p.Preferences != nil {
		p.Preferences.MinCompensation = trimToRunes(p.Preferences.MinCompensation, 120)
		p.Preferences.SalaryCurrency = trimToRunes(p.Preferences.SalaryCurrency, 12)
		p.Preferences.SalaryPeriod = trimToRunes(p.Preferences.SalaryPeriod, 20)
	}

	// Keep omitted IDs empty so applyHunterCVPatch never collides on synthetic IDs before matching;
	// unique IDs are assigned strictly after merge/dedupe.
	for i := range p.Experiences {
		p.Experiences[i].ID = strings.TrimSpace(p.Experiences[i].ID)
		if p.Experiences[i].Highlights == nil {
			p.Experiences[i].Highlights = []string{}
		}
	}
	for i := range p.Projects {
		p.Projects[i].ID = strings.TrimSpace(p.Projects[i].ID)
		if p.Projects[i].TechStack == nil {
			p.Projects[i].TechStack = []string{}
		}
		if p.Projects[i].Highlights == nil {
			p.Projects[i].Highlights = []string{}
		}
	}
	for i := range p.Organizations {
		p.Organizations[i].ID = strings.TrimSpace(p.Organizations[i].ID)
		if p.Organizations[i].Highlights == nil {
			p.Organizations[i].Highlights = []string{}
		}
	}
	for i := range p.Education {
		p.Education[i].ID = strings.TrimSpace(p.Education[i].ID)
		if p.Education[i].Highlights == nil {
			p.Education[i].Highlights = []string{}
		}
	}
	for i := range p.Certifications {
		p.Certifications[i].ID = strings.TrimSpace(p.Certifications[i].ID)
	}
}

func buildHunterToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"type": "function",
			"function": map[string]any{
				"name":        "get_cv_profile",
				"description": "Load the candidate's full CV Studio dossier JSON (summary, experiences, projects, education, certifications, skills, contact, job preferences).",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"section": map[string]any{
							"type":        "string",
							"enum":        []string{"all", "experiences", "projects", "organizations", "education", "certifications", "skills", "contact", "preferences"},
							"description": "Optional CV section to load (default: all).",
						},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "list_cv_documents",
				"description": "List all active Role CVs and Tailored CVs owned by the user with typed handles (cv_<id>).",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "get_cv_document",
				"description": "Load full JSON content of a specific CV document by cv_handle (e.g. cv_42).",
				"parameters": map[string]any{
					"type":     "object",
					"required": []string{"cv_handle"},
					"properties": map[string]any{
						"cv_handle": map[string]any{"type": "string", "description": "Typed CV handle like cv_42."},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "list_cv_audits",
				"description": "List saved Deep CV Audit results owned by the user, optionally filtered by cv_handle or vacancy_handle.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"cv_handle":      map[string]any{"type": "string", "description": "Optional CV handle like cv_42."},
						"vacancy_handle": map[string]any{"type": "string", "description": "Optional vacancy handle like vac_109."},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "get_cv_audit",
				"description": "Load full saved Deep CV Audit findings (score, gaps, missing_keywords, indexed bullet_rewrites) by audit_handle (e.g. audit_7).",
				"parameters": map[string]any{
					"type":     "object",
					"required": []string{"audit_handle"},
					"properties": map[string]any{
						"audit_handle": map[string]any{"type": "string", "description": "Typed audit handle like audit_7."},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "apply_audit_fixes",
				"description": "Deterministically apply selected bullet_rewrites (by 0-based rewrite_indices) and/or add_keywords from a saved audit_handle in place without duplicating bullets.",
				"parameters": map[string]any{
					"type":     "object",
					"required": []string{"audit_handle"},
					"properties": map[string]any{
						"audit_handle":    map[string]any{"type": "string", "description": "Typed audit handle like audit_7."},
						"rewrite_indices": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
						"add_keywords":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "update_cv_document",
				"description": "Update a specific CV document by cv_handle (e.g. cv_42) without modifying other CVs.",
				"parameters": map[string]any{
					"type":     "object",
					"required": []string{"cv_handle"},
					"properties": map[string]any{
						"cv_handle": map[string]any{"type": "string", "description": "Typed CV handle like cv_42."},
						"mode":      map[string]any{"type": "string", "enum": []string{"merge", "replace"}, "description": "Default merge preserves untouched sections; use replace to overwrite/deduplicate entire provided sections."},
						"highlights_mode": map[string]any{
							"type":        "string",
							"enum":        []string{"replace", "append"},
							"description": "Use replace when rewriting, polishing, or translating bullets on existing entries (prevents duplicate ID+EN bullets); use append only when adding new bullets without resending existing ones.",
						},
						"title":                    map[string]any{"type": "string"},
						"target_role":              map[string]any{"type": "string"},
						"headline":                 map[string]any{"type": "string"},
						"summary":                  map[string]any{"type": "string"},
						"salary_min_override":      map[string]any{"type": "integer"},
						"workplace_types_override": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"hard_skills":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"soft_skills":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"experiences": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"company", "role", "period"},
								"properties": map[string]any{
									"id":         map[string]any{"type": "string"},
									"company":    map[string]any{"type": "string"},
									"role":       map[string]any{"type": "string"},
									"period":     map[string]any{"type": "string"},
									"location":   map[string]any{"type": "string"},
									"highlights": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								},
							},
						},
						"projects": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"name"},
								"properties": map[string]any{
									"id":         map[string]any{"type": "string"},
									"name":       map[string]any{"type": "string"},
									"role":       map[string]any{"type": "string"},
									"period":     map[string]any{"type": "string"},
									"tech_stack": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
									"overview":   map[string]any{"type": "string"},
									"highlights": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
									"url":        map[string]any{"type": "string"},
								},
							},
						},
						"organizations": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"organization", "role"},
								"properties": map[string]any{
									"id":           map[string]any{"type": "string"},
									"organization": map[string]any{"type": "string"},
									"role":         map[string]any{"type": "string"},
									"period":       map[string]any{"type": "string"},
									"description":  map[string]any{"type": "string"},
									"highlights":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								},
							},
						},
						"education": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"school", "degree"},
								"properties": map[string]any{
									"id":         map[string]any{"type": "string"},
									"school":     map[string]any{"type": "string"},
									"degree":     map[string]any{"type": "string"},
									"field":      map[string]any{"type": "string"},
									"year":       map[string]any{"type": "string"},
									"gpa":        map[string]any{"type": "string"},
									"highlights": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								},
							},
						},
						"certifications": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"name", "issuer"},
								"properties": map[string]any{
									"id":             map[string]any{"type": "string"},
									"name":           map[string]any{"type": "string"},
									"issuer":         map[string]any{"type": "string"},
									"issue_date":     map[string]any{"type": "string"},
									"credential_url": map[string]any{"type": "string"},
								},
							},
						},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "tailor_cv_for_vacancy",
				"description": "Generate or refresh a grounded, verified tailored CV for a target vacancy derived from a base Role CV.",
				"parameters": map[string]any{
					"type":     "object",
					"required": []string{"vacancy_handle"},
					"properties": map[string]any{
						"vacancy_handle":   map[string]any{"type": "string", "description": "Target vacancy handle like vac_109."},
						"source_cv_handle": map[string]any{"type": "string", "description": "Optional base Role CV handle like cv_42."},
						"instructions":     map[string]any{"type": "string", "description": "Optional tailoring emphasis (max 400 chars)."},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "list_tracked_jobs",
				"description": "List or search job applications currently saved in the user's Tracker.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string", "description": "Optional company, title, or note keyword filter."},
						"stage": map[string]any{
							"type": "string",
							"enum": []string{"scouted", "shortlisted", "applied", "interviewing", "offered", "rejected", ""},
						},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "get_vacancy_detail",
				"description": "Fetch full details (requirements, description, tags, salary, URL) for a vacancy. Provide vacancy_handle (e.g. vac_109) or vacancy_id.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"vacancy_handle": map[string]any{"type": "string", "description": "Vacancy handle like vac_109."},
						"vacancy_id":     map[string]any{"type": "integer"},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "score_ats_match",
				"description": "Compute exact ATS match score, matched keywords, and missing keywords for a vacancy against the active or specified CV handle. Provide vacancy_handle (e.g. vac_109) or vacancy_id.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"vacancy_handle": map[string]any{"type": "string", "description": "Vacancy handle like vac_109."},
						"vacancy_id":     map[string]any{"type": "integer"},
						"cv_handle":      map[string]any{"type": "string", "description": "Optional CV handle like cv_42."},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "search_vacancies",
				"description": "Search active job vacancies matching keywords across titles, companies, tags, requirements, and descriptions.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"keywords": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"description": "Up to 5 lowercase role, skill, or company search terms.",
						},
						"workplace_type": map[string]any{
							"type": "string",
							"enum": []string{"Remote", "Hybrid", "On-Site", ""},
						},
						"category": map[string]any{
							"type": "string",
							"enum": []string{"tech", "product", "design", "marketing", "sales", "finance", "operations", "general", ""},
						},
						"location": map[string]any{"type": "string"},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "update_cv_profile",
				"description": "Update the candidate's CV Studio profile or job preferences from an attached resume or prompt instructions.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"mode": map[string]any{
							"type":        "string",
							"enum":        []string{"merge", "replace"},
							"description": "Default to merge to update provided scalar/contact fields and match entries by id without wiping omitted sections; use replace when deduplicating or rewriting entire provided sections.",
						},
						"highlights_mode": map[string]any{
							"type":        "string",
							"enum":        []string{"replace", "append"},
							"description": "Use replace when rewriting, polishing, or translating bullets on existing entries (prevents duplicate ID+EN bullets); use append only when adding new bullets without resending existing ones.",
						},
						"full_name": map[string]any{"type": "string"},
						"headline":  map[string]any{"type": "string"},
						"summary":   map[string]any{"type": "string"},
						"location":  map[string]any{"type": "string"},
						"contact": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"email":     map[string]any{"type": "string"},
								"phone":     map[string]any{"type": "string"},
								"location":  map[string]any{"type": "string"},
								"portfolio": map[string]any{"type": "string"},
								"github":    map[string]any{"type": "string"},
								"linkedin":  map[string]any{"type": "string"},
							},
						},
						"preferences": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"target_roles":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								"min_compensation": map[string]any{"type": "string"},
								"salary_currency":  map[string]any{"type": "string"},
								"salary_period":    map[string]any{"type": "string"},
								"work_models":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								"target_locations": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							},
						},
						"hard_skills": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"soft_skills": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"experiences": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"company", "role", "period"},
								"properties": map[string]any{
									"id":         map[string]any{"type": "string", "description": "Existing item id from <candidate_context> to update in place without duplicating."},
									"company":    map[string]any{"type": "string"},
									"role":       map[string]any{"type": "string"},
									"period":     map[string]any{"type": "string"},
									"location":   map[string]any{"type": "string"},
									"highlights": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								},
							},
						},
						"projects": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"name"},
								"properties": map[string]any{
									"id":         map[string]any{"type": "string", "description": "Existing item id from <candidate_context> to update in place without duplicating."},
									"name":       map[string]any{"type": "string"},
									"role":       map[string]any{"type": "string"},
									"period":     map[string]any{"type": "string"},
									"tech_stack": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
									"overview":   map[string]any{"type": "string"},
									"highlights": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
									"url":        map[string]any{"type": "string"},
								},
							},
						},
						"organizations": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"organization", "role"},
								"properties": map[string]any{
									"id":           map[string]any{"type": "string", "description": "Existing item id from <candidate_context> to update in place without duplicating."},
									"organization": map[string]any{"type": "string"},
									"role":         map[string]any{"type": "string"},
									"period":       map[string]any{"type": "string"},
									"description":  map[string]any{"type": "string"},
									"highlights":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								},
							},
						},
						"education": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"school", "degree"},
								"properties": map[string]any{
									"id":         map[string]any{"type": "string", "description": "Existing item id from <candidate_context> to update in place without duplicating."},
									"school":     map[string]any{"type": "string"},
									"degree":     map[string]any{"type": "string"},
									"field":      map[string]any{"type": "string"},
									"year":       map[string]any{"type": "string"},
									"gpa":        map[string]any{"type": "string"},
									"highlights": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								},
							},
						},
						"certifications": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"name", "issuer"},
								"properties": map[string]any{
									"id":             map[string]any{"type": "string", "description": "Existing item id from <candidate_context> to update in place without duplicating."},
									"name":           map[string]any{"type": "string"},
									"issuer":         map[string]any{"type": "string"},
									"issue_date":     map[string]any{"type": "string"},
									"credential_url": map[string]any{"type": "string"},
								},
							},
						},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "add_to_tracker",
				"description": "Add a vacancy to the candidate's application Tracker or update its stage if already tracked. Provide vacancy_handle (e.g. vac_109) or vacancy_id.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"vacancy_handle": map[string]any{"type": "string", "description": "Vacancy handle like vac_109."},
						"vacancy_id":     map[string]any{"type": "integer"},
						"cv_handle":      map[string]any{"type": "string", "description": "Optional CV handle like cv_42."},
						"stage": map[string]any{
							"type": "string",
							"enum": []string{"scouted", "shortlisted", "applied", "interviewing", "offered", "rejected"},
						},
						"note": map[string]any{"type": "string"},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "update_tracker_item",
				"description": "Update an existing tracked application's stage, next interview date, note, or saved email_draft.",
				"parameters": map[string]any{
					"type":     "object",
					"required": []string{"pipeline_item_id"},
					"properties": map[string]any{
						"pipeline_item_id": map[string]any{"type": "integer"},
						"stage": map[string]any{
							"type": "string",
							"enum": []string{"scouted", "shortlisted", "applied", "interviewing", "offered", "rejected"},
						},
						"next_interview_date": map[string]any{"type": "string"},
						"note":                map[string]any{"type": "string"},
						"email_draft": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"to":      map[string]any{"type": "string"},
								"subject": map[string]any{"type": "string"},
								"body":    map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "remove_from_tracker",
				"description": "Remove an existing application entry from the candidate's Application Tracker by pipeline_item_id.",
				"parameters": map[string]any{
					"type":     "object",
					"required": []string{"pipeline_item_id"},
					"properties": map[string]any{
						"pipeline_item_id": map[string]any{"type": "integer"},
					},
				},
			},
		},
	}
}
