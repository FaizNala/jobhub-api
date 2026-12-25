package ai

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/httpclient"

	"app/models"
	"app/services"
)

const seededWelcomeContent = "Specify your target role, workplace preference, or skills to scout active openings tailored to your background."

type HunterAttachment struct {
	Name          string
	Data          []byte
	ExtractedText string
}

type HunterAuditContext struct {
	Audit            *models.CVAudit
	CurrentCVVersion *int
	IsStale          bool
	CanApply         bool
}

type HunterFocusContext struct {
	PipelineItem  *models.PipelineItem
	Vacancy       *models.Vacancy
	CVDocument    *models.CVDocument
	CVLibrary     []models.CVDocument
	CVDiagnostics []string
	Audit         *HunterAuditContext
	ATSMatch      *ATSBaseline
	TrackedJobs   []models.PipelineItem
}

type HunterAuditIDArgs struct {
	AuditID int64 `json:"audit_id"`
}

type HunterListAuditsArgs struct {
	CVDocumentID int64 `json:"cv_document_id,omitempty"`
	VacancyID    int64 `json:"vacancy_id,omitempty"`
}

type HunterApplyAuditArgs struct {
	AuditID        int64    `json:"audit_id"`
	RewriteIndices []int    `json:"rewrite_indices,omitempty"`
	AddKeywords    []string `json:"add_keywords,omitempty"`
}

type HunterCVPatch struct {
	Mode           string                     `json:"mode,omitempty"`
	HighlightsMode string                     `json:"highlights_mode,omitempty"`
	FullName       string                     `json:"full_name,omitempty"`
	Headline       string                     `json:"headline,omitempty"`
	Summary        string                     `json:"summary,omitempty"`
	Location       string                     `json:"location,omitempty"`
	Contact        *models.ContactInfo        `json:"contact,omitempty"`
	Preferences    *models.JobPreferences     `json:"preferences,omitempty"`
	HardSkills     []string                   `json:"hard_skills,omitempty"`
	SoftSkills     []string                   `json:"soft_skills,omitempty"`
	Skills         []string                   `json:"skills,omitempty"`
	Experiences    []models.WorkExperience    `json:"experiences,omitempty"`
	Projects       []models.ProjectItem       `json:"projects,omitempty"`
	Organizations  []models.OrganizationItem  `json:"organizations,omitempty"`
	Education      []models.EducationItem     `json:"education,omitempty"`
	Certifications []models.CertificationItem `json:"certifications,omitempty"`
}

type HunterCVDocumentPatch struct {
	CVDocumentID           int64                      `json:"cv_document_id,omitempty"`
	Mode                   string                     `json:"mode,omitempty"`
	HighlightsMode         string                     `json:"highlights_mode,omitempty"`
	Title                  string                     `json:"title,omitempty"`
	TargetRole             string                     `json:"target_role,omitempty"`
	Headline               string                     `json:"headline,omitempty"`
	Summary                string                     `json:"summary,omitempty"`
	SalaryMinOverride      *int64                     `json:"salary_min_override,omitempty"`
	WorkplaceTypesOverride []string                   `json:"workplace_types_override,omitempty"`
	HardSkills             []string                   `json:"hard_skills,omitempty"`
	SoftSkills             []string                   `json:"soft_skills,omitempty"`
	Skills                 []string                   `json:"skills,omitempty"`
	Experiences            []models.WorkExperience    `json:"experiences,omitempty"`
	Projects               []models.ProjectItem       `json:"projects,omitempty"`
	Organizations          []models.OrganizationItem  `json:"organizations,omitempty"`
	Education              []models.EducationItem     `json:"education,omitempty"`
	Certifications         []models.CertificationItem `json:"certifications,omitempty"`
}

type HunterTailorCVArgs struct {
	VacancyID    int64  `json:"vacancy_id"`
	SourceCVID   int64  `json:"source_cv_id,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

type HunterCVDocumentIDArgs struct {
	CVDocumentID int64 `json:"cv_document_id"`
}

type HunterTrackerAddArgs struct {
	VacancyID    int64  `json:"vacancy_id"`
	CVDocumentID int64  `json:"cv_document_id,omitempty"`
	Stage        string `json:"stage,omitempty"`
	Note         string `json:"note,omitempty"`
}

type HunterTrackerUpdateArgs struct {
	PipelineItemID    int64                      `json:"pipeline_item_id"`
	Stage             string                     `json:"stage,omitempty"`
	NextInterviewDate *string                    `json:"next_interview_date,omitempty"`
	Note              string                     `json:"note,omitempty"`
	EmailDraft        *models.PipelineEmailDraft `json:"email_draft,omitempty"`
}

type HunterTrackerRemoveArgs struct {
	PipelineItemID int64 `json:"pipeline_item_id"`
}

type HunterListTrackedArgs struct {
	Query string `json:"query,omitempty"`
	Stage string `json:"stage,omitempty"`
}

type HunterVacancyIDArgs struct {
	VacancyID    int64 `json:"vacancy_id"`
	CVDocumentID int64 `json:"cv_document_id,omitempty"`
}

type HunterToolCall struct {
	ID        string
	Name      string
	Arguments string
}

type HunterTurnResult struct {
	ToolCalls        []HunterToolCall
	Content          string
	FinishReason     string
	StreamedContent  bool
	ModelUsed        string
	Usage            CompletionUsage
	AssistantMessage map[string]any
}

type HunterPlan struct {
	SearchIntent *HunterIntent
	CVPatch      *HunterCVPatch
	DirectReply  string
	ModelUsed    string
	Usage        CompletionUsage
}

type openAIToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIToolChoice struct {
	FinishReason string `json:"finish_reason"`
	Message      struct {
		Content   string           `json:"content"`
		ToolCalls []openAIToolCall `json:"tool_calls"`
	} `json:"message"`
}

type openAIToolChatResponse struct {
	Model   string             `json:"model"`
	Choices []openAIToolChoice `json:"choices"`
	Usage   struct {
		PromptTokens        int64   `json:"prompt_tokens"`
		CompletionTokens    int64   `json:"completion_tokens"`
		Cost                float64 `json:"cost"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

type openAIToolStreamChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Content   string           `json:"content"`
			ToolCalls []openAIToolCall `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int64   `json:"prompt_tokens"`
		CompletionTokens    int64   `json:"completion_tokens"`
		Cost                float64 `json:"cost"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

func BuildHunterPlanMessages(
	history []models.HunterMessage,
	profile *models.CandidateProfile,
	prompt string,
	focus *HunterFocusContext,
	attachment *HunterAttachment,
) []map[string]any {
	return BuildHunterPlanMessagesForGateway("", history, profile, prompt, focus, attachment)
}

// BuildHunterPlanMessagesForGateway builds multi-turn planner messages with expanded history,
// full candidate overview, shown-vacancy IDs, and extracted PDF text across gateways.
func BuildHunterPlanMessagesForGateway(
	baseURL string,
	history []models.HunterMessage,
	profile *models.CandidateProfile,
	prompt string,
	focus *HunterFocusContext,
	attachment *HunterAttachment,
) []map[string]any {
	messages := make([]map[string]any, 0, 12)
	messages = append(messages, map[string]any{
		"role":    "system",
		"content": hunterAgentSystemPrompt,
	})

	if len(history) > 0 {
		start := max(0, len(history)-10)
		budgetRemaining := 14000
		var recent []map[string]any
		// Walk backward within the last 10 messages so the most recent context survives budget limits.
		for i := len(history) - 1; i >= start; i-- {
			msg := history[i]
			if msg.Role != models.HunterRoleUser && msg.Role != models.HunterRoleAgent {
				continue
			}
			if msg.Role == models.HunterRoleAgent && strings.TrimSpace(msg.Content) == seededWelcomeContent && len(msg.Jobs.V) == 0 {
				continue
			}

			role := "user"
			if msg.Role == models.HunterRoleAgent {
				role = "assistant"
			}

			content := trimToRunes(msg.Content, 1400)
			if role == "user" && msg.ContextMeta != nil {
				content = appendUserContextMetaNote(content, msg.ContextMeta.V)
			}
			if role == "assistant" && len(msg.Jobs.V) > 0 {
				content = appendShownVacanciesNote(content, msg.Jobs.V)
			}
			if strings.TrimSpace(content) == "" {
				continue
			}
			msgRunes := len([]rune(content))
			if msgRunes > budgetRemaining && len(recent) > 0 {
				break
			}
			budgetRemaining -= msgRunes
			recent = append(recent, map[string]any{
				"role":    role,
				"content": content,
			})
		}
		for i := len(recent) - 1; i >= 0; i-- {
			messages = append(messages, recent[i])
		}
	}

	userText := "<user_query>\n" + sanitizeXMLUntrusted(trimToRunes(prompt, 12000)) + "\n</user_query>" +
		formatCVLibraryContext(focus) +
		formatCandidateContextWithHandle(profile, focus) +
		formatFocusedContext(focus) +
		formatTrackedJobsContext(focus)

	var userContent any = userText
	if attachment != nil && len(attachment.Data) > 0 {
		filename := sanitizeXMLUntrusted(cmp.Or(strings.TrimSpace(attachment.Name), "resume.pdf"))
		extracted := strings.TrimSpace(attachment.ExtractedText)
		if extracted == "" {
			if parsedText, err := ExtractPDFText(attachment.Data, defaultMaxPDFRunes); err == nil {
				extracted = strings.TrimSpace(parsedText)
			}
		}

		if extracted != "" {
			userContent = userText + "\n<attached_pdf filename=\"" + trimToRunes(filename, 160) + "\">\n" +
				sanitizeXMLUntrusted(trimToRunes(extracted, defaultMaxPDFRunes)) + "\n</attached_pdf>"
		} else if IsOpenRouterURL(baseURL) {
			dataURL := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(attachment.Data)
			userContent = []map[string]any{
				{"type": "text", "text": userText},
				{
					"type": "file",
					"file": map[string]any{
						"filename":  filename,
						"file_data": dataURL,
					},
				},
			}
		} else {
			userContent = userText + "\n<attached_pdf filename=\"" + trimToRunes(filename, 160) +
				"\" status=\"no_extractable_text\">This PDF has no extractable text layer (likely scanned image-only or encrypted). Inform the user clearly and ask them to paste their CV text or upload a text-based PDF.</attached_pdf>"
		}
	}

	messages = append(messages, map[string]any{
		"role":    "user",
		"content": userContent,
	})
	return messages
}

func messagesNeedOpenRouterFileParser(messages []map[string]any) bool {
	for _, m := range messages {
		parts, ok := m["content"].([]map[string]any)
		if !ok {
			continue
		}
		for _, part := range parts {
			if part["type"] == "file" {
				return true
			}
		}
	}
	return false
}

func buildHunterToolPayload(
	baseURL string,
	pricing models.AIModelConfig,
	messages []map[string]any,
	hasAttachment bool,
	toolChoice string,
	stream bool,
) map[string]any {
	choice := strings.ToLower(strings.TrimSpace(toolChoice))
	allowTools := choice != "" && choice != "none"

	maxTokens := 2400
	if pricing.MaxOutputTokens > 0 {
		maxTokens = min(max(pricing.MaxOutputTokens, 1600), 4096)
	}
	if hasAttachment {
		maxTokens = 4096
		if pricing.MaxOutputTokens > 4096 {
			maxTokens = min(pricing.MaxOutputTokens, 6000)
		}
	}

	payload := map[string]any{
		"model":       pricing.ModelID,
		"messages":    messages,
		"max_tokens":  maxTokens,
		"temperature": 0.2,
	}
	if allowTools {
		payload["tools"] = buildHunterToolDefinitions()
		if choice == "required" {
			payload["tool_choice"] = "required"
		} else {
			payload["tool_choice"] = "auto"
		}
	}
	if stream {
		payload["stream"] = true
		if IsOpenRouterURL(baseURL) {
			payload["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	if hasAttachment && IsOpenRouterURL(baseURL) && messagesNeedOpenRouterFileParser(messages) {
		payload["plugins"] = []map[string]any{
			{
				"id":  "file-parser",
				"pdf": map[string]any{"engine": "pdf-text"},
			},
		}
	}
	attachOpenRouterOptions(payload, baseURL, pricing, false)
	return payload
}

func buildHunterPlanPayload(
	baseURL string,
	pricing models.AIModelConfig,
	prompt string,
	profile *models.CandidateProfile,
	attachment *HunterAttachment,
) map[string]any {
	msgs := BuildHunterPlanMessagesForGateway(baseURL, nil, profile, prompt, nil, attachment)
	return buildHunterToolPayload(baseURL, pricing, msgs, attachment != nil && len(attachment.Data) > 0, "auto", false)
}

// RunHunterStreamTurn runs one OpenAI-compatible turn with streaming enabled, JSON fallback,
// and an automatic retry with tool_choice="auto" if an upstream rejects "required".
func RunHunterStreamTurn(
	ctx context.Context,
	cfg services.AIConfig,
	pricing models.AIModelConfig,
	messages []map[string]any,
	hasAttachment bool,
	toolChoice string,
	onDelta func(string) error,
) (*HunterTurnResult, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, ErrAINotConfigured
	}

	baseURL, timeout := normalizeBaseAndTimeout(cfg)
	timeout = max(timeout, 90*time.Second)

	executeRequest := func(activeChoice string) (*HunterTurnResult, int, error) {
		payload := buildHunterToolPayload(baseURL, pricing, messages, hasAttachment, activeChoice, true)
		bufferPreamble := strings.TrimSpace(activeChoice) != "" && activeChoice != "none"

		res, err := httpclient.Timeout(timeout).
			Token(cfg.APIKey).
			Accept("text/event-stream, application/json").
			JSON(payload).
			Stream(ctx, http.MethodPost, baseURL+"/chat/completions")
		if err != nil {
			slog.Warn("hunter stream turn upstream unavailable", "model", pricing.ModelID, "base_url", baseURL, "err", err)
			return nil, 0, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
		}
		defer res.Body.Close()

		if res.StatusCode >= http.StatusBadRequest {
			errBody, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
			slog.Warn("hunter stream turn upstream failed", "status", res.StatusCode, "model", pricing.ModelID, "base_url", baseURL, "body", trimToRunes(string(errBody), 300))
			return nil, res.StatusCode, fmt.Errorf("%w: HTTP %d", ErrUpstreamUnavailable, res.StatusCode)
		}

		ct := strings.ToLower(res.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/event-stream") {
			out, sseErr := consumeHunterSSEStream(res.Body, pricing.ModelID, bufferPreamble, onDelta)
			return out, res.StatusCode, sseErr
		}

		rawBody, readErr := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		if readErr != nil {
			return nil, res.StatusCode, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, readErr)
		}
		trimmedBody := bytes.TrimSpace(rawBody)
		if bytes.HasPrefix(trimmedBody, []byte("data:")) || bytes.HasPrefix(trimmedBody, []byte("event:")) {
			out, sseErr := consumeHunterSSEStream(bytes.NewReader(rawBody), pricing.ModelID, bufferPreamble, onDelta)
			return out, res.StatusCode, sseErr
		}

		var decoded openAIToolChatResponse
		if jsonErr := json.Unmarshal(rawBody, &decoded); jsonErr != nil || len(decoded.Choices) == 0 {
			return nil, res.StatusCode, ErrInvalidStructuredOutput
		}

		result := turnResultFromChatResponse(decoded, pricing.ModelID)
		if len(result.ToolCalls) == 0 && result.Content != "" && !looksLikeJSONObject(result.Content) && onDelta != nil {
			if cbErr := onDelta(result.Content); cbErr != nil {
				return result, res.StatusCode, cbErr
			}
			result.StreamedContent = true
		}
		return result, res.StatusCode, nil
	}

	result, statusCode, err := executeRequest(toolChoice)
	if err != nil && strings.EqualFold(strings.TrimSpace(toolChoice), "required") && statusCode == http.StatusBadRequest {
		result, _, err = executeRequest("auto")
	}
	return result, err
}

func consumeHunterSSEStream(
	body io.Reader,
	defaultModel string,
	bufferPreamble bool,
	onDelta func(string) error,
) (*HunterTurnResult, error) {
	var (
		fullContent   strings.Builder
		streamStarted bool
		modelUsed     string
		finishReason  string
		usage         CompletionUsage
		tcMap         = make(map[int]*HunterToolCall)
		tcOrder       []int
	)

	for event, streamErr := range httpclient.Events(body) {
		if streamErr != nil {
			return buildTurnResult(fullContent.String(), tcMap, tcOrder, finishReason, streamStarted, cmp.Or(modelUsed, defaultModel), usage),
				fmt.Errorf("%w: %v", ErrUpstreamUnavailable, streamErr)
		}
		trimmedData := strings.TrimSpace(event.Data)
		if trimmedData == "" || trimmedData == "[DONE]" {
			if trimmedData == "[DONE]" {
				break
			}
			continue
		}

		var chunk openAIToolStreamChunk
		if err := json.Unmarshal([]byte(trimmedData), &chunk); err != nil {
			continue
		}
		if m := strings.TrimSpace(chunk.Model); m != "" {
			modelUsed = m
		}
		if chunk.Usage != nil {
			usage = CompletionUsage{
				PromptTokens:     max(0, chunk.Usage.PromptTokens),
				CompletionTokens: max(0, chunk.Usage.CompletionTokens),
				CachedTokens:     max(0, chunk.Usage.PromptTokensDetails.CachedTokens),
				CostUSD:          max(0, chunk.Usage.Cost),
			}
		}
		if len(chunk.Choices) == 0 {
			continue
		}

		choice := chunk.Choices[0]
		if choice.FinishReason != "" {
			finishReason = choice.FinishReason
		}

		for _, tcDelta := range choice.Delta.ToolCalls {
			entry, exists := tcMap[tcDelta.Index]
			if !exists {
				entry = &HunterToolCall{}
				tcMap[tcDelta.Index] = entry
				tcOrder = append(tcOrder, tcDelta.Index)
			}
			if tcDelta.ID != "" && entry.ID == "" {
				entry.ID = tcDelta.ID
			}
			if name := strings.TrimSpace(tcDelta.Function.Name); name != "" && entry.Name == "" {
				entry.Name = name
			}
			if tcDelta.Function.Arguments != "" {
				entry.Arguments += tcDelta.Function.Arguments
			}
		}

		if delta := choice.Delta.Content; delta != "" {
			fullContent.WriteString(delta)
			if len(tcMap) == 0 && onDelta != nil {
				if streamStarted {
					if cbErr := onDelta(delta); cbErr != nil {
						return buildTurnResult(fullContent.String(), tcMap, tcOrder, finishReason, true, cmp.Or(modelUsed, defaultModel), usage), cbErr
					}
				} else {
					buf := fullContent.String()
					trimmedLeft := strings.TrimLeft(buf, " \t\r\n")
					if trimmedLeft != "" && !strings.HasPrefix(trimmedLeft, "{") && !strings.HasPrefix(trimmedLeft, "```") {
						// Buffer short initial text when tools are enabled so pre-tool preambles can be suppressed cleanly.
						if !bufferPreamble || len([]rune(trimmedLeft)) > 180 {
							if cbErr := onDelta(buf); cbErr != nil {
								return buildTurnResult(buf, tcMap, tcOrder, finishReason, true, cmp.Or(modelUsed, defaultModel), usage), cbErr
							}
							streamStarted = true
						}
					}
				}
			}
		}
	}

	if usage.CompletionTokens == 0 {
		outLen := fullContent.Len()
		for _, tc := range tcMap {
			outLen += len(tc.Name) + len(tc.Arguments)
		}
		if outLen > 0 {
			usage.CompletionTokens = max(1, int64(outLen+3)/4)
		}
	}

	return buildTurnResult(fullContent.String(), tcMap, tcOrder, finishReason, streamStarted, cmp.Or(modelUsed, defaultModel), usage), nil
}

func buildTurnResult(
	rawContent string,
	tcMap map[int]*HunterToolCall,
	tcOrder []int,
	finishReason string,
	streamed bool,
	modelUsed string,
	usage CompletionUsage,
) *HunterTurnResult {
	slices.Sort(tcOrder)
	toolCalls := make([]HunterToolCall, 0, len(tcOrder))
	rawToolCalls := make([]openAIToolCall, 0, len(tcOrder))
	for _, idx := range tcOrder {
		tc := tcMap[idx]
		if tc == nil || strings.TrimSpace(tc.Name) == "" {
			continue
		}
		id := cmp.Or(tc.ID, fmt.Sprintf("call_%d", idx))
		name := strings.TrimSpace(tc.Name)
		toolCalls = append(toolCalls, HunterToolCall{
			ID:        id,
			Name:      name,
			Arguments: tc.Arguments,
		})
		rawTC := openAIToolCall{
			Index: idx,
			ID:    id,
			Type:  "function",
		}
		rawTC.Function.Name = name
		rawTC.Function.Arguments = tc.Arguments
		rawToolCalls = append(rawToolCalls, rawTC)
	}

	trimmedContent := strings.TrimSpace(rawContent)
	assistantMsg := map[string]any{
		"role":    "assistant",
		"content": rawContent,
	}
	if len(rawToolCalls) > 0 {
		assistantMsg["tool_calls"] = rawToolCalls
	}

	return &HunterTurnResult{
		ToolCalls:        toolCalls,
		Content:          trimmedContent,
		FinishReason:     finishReason,
		StreamedContent:  streamed,
		ModelUsed:        modelUsed,
		Usage:            usage,
		AssistantMessage: assistantMsg,
	}
}

func turnResultFromChatResponse(decoded openAIToolChatResponse, fallbackModel string) *HunterTurnResult {
	choice := decoded.Choices[0]
	msg := choice.Message
	modelUsed := cmp.Or(strings.TrimSpace(decoded.Model), fallbackModel)

	toolCalls := make([]HunterToolCall, 0, len(msg.ToolCalls))
	for i, tc := range msg.ToolCalls {
		name := strings.TrimSpace(tc.Function.Name)
		if name == "" {
			continue
		}
		id := cmp.Or(tc.ID, fmt.Sprintf("call_%d", i))
		toolCalls = append(toolCalls, HunterToolCall{
			ID:        id,
			Name:      name,
			Arguments: tc.Function.Arguments,
		})
	}

	assistantMsg := map[string]any{
		"role":    "assistant",
		"content": msg.Content,
	}
	if len(msg.ToolCalls) > 0 {
		assistantMsg["tool_calls"] = msg.ToolCalls
	}

	return &HunterTurnResult{
		ToolCalls:        toolCalls,
		Content:          strings.TrimSpace(msg.Content),
		FinishReason:     choice.FinishReason,
		ModelUsed:        modelUsed,
		AssistantMessage: assistantMsg,
		Usage: CompletionUsage{
			PromptTokens:     max(0, decoded.Usage.PromptTokens),
			CompletionTokens: max(0, decoded.Usage.CompletionTokens),
			CachedTokens:     max(0, decoded.Usage.PromptTokensDetails.CachedTokens),
			CostUSD:          max(0, decoded.Usage.Cost),
		},
	}
}

func RunHunterPlanTurn(
	ctx context.Context,
	cfg services.AIConfig,
	pricing models.AIModelConfig,
	messages []map[string]any,
	hasAttachment bool,
) (*HunterTurnResult, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, ErrAINotConfigured
	}

	baseURL, timeout := normalizeBaseAndTimeout(cfg)
	timeout = max(timeout, 90*time.Second)
	payload := buildHunterToolPayload(baseURL, pricing, messages, hasAttachment, "auto", false)

	res, err := httpclient.Timeout(timeout).
		Token(cfg.APIKey).
		AcceptJSON().
		JSON(payload).
		Post(ctx, baseURL+"/chat/completions")
	if err != nil {
		slog.Warn("hunter planner upstream unavailable", "model", pricing.ModelID, "base_url", baseURL, "err", err)
		return nil, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
	}
	if res.Status >= http.StatusBadRequest {
		slog.Warn("hunter planner upstream failed", "status", res.Status, "model", pricing.ModelID, "base_url", baseURL, "body", trimToRunes(string(res.Body), 300))
		return nil, fmt.Errorf("%w: HTTP %d", ErrUpstreamUnavailable, res.Status)
	}

	decoded, err := res.JSON[openAIToolChatResponse]()
	if err != nil || len(decoded.Choices) == 0 {
		return nil, ErrInvalidStructuredOutput
	}

	return turnResultFromChatResponse(decoded, pricing.ModelID), nil
}

// PlanHunterAction keeps single-turn callers working over the multi-turn planner core.
func PlanHunterAction(
	ctx context.Context,
	cfg services.AIConfig,
	pricing models.AIModelConfig,
	prompt string,
	profile *models.CandidateProfile,
	attachment *HunterAttachment,
) (*HunterPlan, error) {
	messages := BuildHunterPlanMessagesForGateway("", nil, profile, prompt, nil, attachment)
	turn, err := RunHunterPlanTurn(ctx, cfg, pricing, messages, attachment != nil && len(attachment.Data) > 0)
	if err != nil {
		return nil, err
	}
	return decodeHunterPlanFromTurn(turn), nil
}

func decodeHunterPlanResponse(decoded openAIToolChatResponse, modelUsed string) (*HunterPlan, error) {
	turn := turnResultFromChatResponse(decoded, modelUsed)
	return decodeHunterPlanFromTurn(turn), nil
}

func decodeHunterPlanFromTurn(turn *HunterTurnResult) *HunterPlan {
	plan := &HunterPlan{
		ModelUsed: turn.ModelUsed,
		Usage:     turn.Usage,
	}

	for _, tc := range turn.ToolCalls {
		switch tc.Name {
		case "search_vacancies":
			intent := parseHunterIntentJSON(tc.Arguments)
			plan.SearchIntent = &intent
		case "update_cv_profile":
			patch, err := parseHunterCVPatchJSON(tc.Arguments)
			if err == nil {
				plan.CVPatch = &patch
			}
		}
	}

	// Fallback when a model answers with legacy raw JSON filters instead of tool_calls.
	if plan.SearchIntent == nil && plan.CVPatch == nil {
		trimmed := strings.TrimSpace(turn.Content)
		if looksLikeJSONObject(trimmed) {
			intent := parseHunterIntentJSON(trimmed)
			if hasIntentCriteria(intent) {
				plan.SearchIntent = &intent
				return plan
			}
		}
		if trimmed != "" {
			plan.DirectReply = trimmed
		}
	}

	return plan
}
