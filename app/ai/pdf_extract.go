package ai

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/dslipak/pdf"
)

const (
	defaultMaxPDFRunes = 16000
	maxPDFPages        = 20
)

var multiNewlinePattern = regexp.MustCompile(`\n{3,}`)

// ExtractPDFText extracts readable plain text from an uploaded PDF without CGO.
func ExtractPDFText(data []byte, maxRunes int) (text string, err error) {
	if len(data) == 0 {
		return "", fmt.Errorf("empty pdf payload")
	}
	if maxRunes <= 0 {
		maxRunes = defaultMaxPDFRunes
	}

	defer func() {
		if r := recover(); r != nil {
			text = ""
			err = fmt.Errorf("pdf parser panic: %v", r)
		}
	}()

	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("open pdf: %w", err)
	}

	totalPages := min(reader.NumPage(), maxPDFPages)
	if totalPages == 0 {
		return "", nil
	}

	var pages []string
	for i := 1; i <= totalPages; i++ {
		page := reader.Page(i)
		if page.V.IsNull() {
			continue
		}
		pageText := extractPDFPageText(page)
		if pageText != "" {
			pages = append(pages, pageText)
		}
	}

	joined := strings.Join(pages, "\n\n")
	joined = strings.ReplaceAll(joined, "\r\n", "\n")
	joined = multiNewlinePattern.ReplaceAllString(joined, "\n\n")
	return trimToRunes(strings.TrimSpace(joined), maxRunes), nil
}

func extractPDFPageText(page pdf.Page) string {
	rows, rowErr := page.GetTextByRow()
	if rowErr == nil && len(rows) > 0 {
		lines := make([]string, 0, len(rows))
		for _, row := range rows {
			parts := make([]string, 0, len(row.Content))
			for _, token := range row.Content {
				if trimmed := strings.TrimSpace(token.S); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
			if len(parts) > 0 {
				lines = append(lines, strings.Join(parts, " "))
			}
		}
		if len(lines) > 0 {
			return strings.Join(lines, "\n")
		}
	}

	plain, err := page.GetPlainText(nil)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(plain)
}
