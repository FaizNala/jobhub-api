package ai

import (
	"bytes"
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/dslipak/pdf"
)

const (
	defaultMaxPDFRunes = 16000
	maxPDFPages        = 20
	maxFormXObjDepth   = 4
	maxPDFTextRuns     = 20000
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
	if err == nil {
		if trimmed := strings.TrimSpace(plain); trimmed != "" {
			return trimmed
		}
	}

	// Canva, Figma, and similar tools wrap all text and fonts inside Form XObjects (/Subtype /Form).
	return extractPDFXObjectText(page.V, page.Resources())
}

type pdfMatrix struct{ a, b, c, d, e, f float64 }

var identityMatrix = pdfMatrix{1, 0, 0, 1, 0, 0}

// mul multiplies m (local) by parent so transformed points map to parent/page space.
func (m pdfMatrix) mul(parent pdfMatrix) pdfMatrix {
	return pdfMatrix{
		a: m.a*parent.a + m.b*parent.c,
		b: m.a*parent.b + m.b*parent.d,
		c: m.c*parent.a + m.d*parent.c,
		d: m.c*parent.b + m.d*parent.d,
		e: m.e*parent.a + m.f*parent.c + parent.e,
		f: m.e*parent.b + m.f*parent.d + parent.f,
	}
}

func (m pdfMatrix) apply(x, y float64) (float64, float64) {
	return x*m.a + y*m.c + m.e, x*m.b + y*m.d + m.f
}

type pdfTextRun struct {
	x        float64
	y        float64
	fontSize float64
	text     string
}

type pdfGState struct {
	ctm      pdfMatrix
	fontName string
	fontSize float64
	leading  float64
}

func extractPDFXObjectText(pageVal, pageRes pdf.Value) string {
	var runs []pdfTextRun
	contents := pageVal.Key("Contents")
	walkStream := func(strm pdf.Value, res pdf.Value, ctm pdfMatrix, depth int) {}
	walkStream = func(strm pdf.Value, res pdf.Value, ctm pdfMatrix, depth int) {
		if depth > maxFormXObjDepth || len(runs) >= maxPDFTextRuns || strm.IsNull() {
			return
		}
		if strm.Kind() == pdf.Array {
			for i := 0; i < strm.Len(); i++ {
				walkStream(strm.Index(i), res, ctm, depth)
			}
			return
		}

		fontDict := res.Key("Font")
		xobjDict := res.Key("XObject")
		encoders := make(map[string]pdf.TextEncoding)
		getEncoder := func(name string) pdf.TextEncoding {
			if enc, ok := encoders[name]; ok {
				return enc
			}
			if fontDict.IsNull() {
				return nil
			}
			fv := fontDict.Key(name)
			if fv.IsNull() {
				return nil
			}
			enc := (pdf.Font{V: fv}).Encoder()
			encoders[name] = enc
			return enc
		}

		state := pdfGState{ctm: ctm, fontSize: 10}
		var stack []pdfGState
		tm := identityMatrix
		tlm := identityMatrix

		emit := func(raw string) {
			if len(runs) >= maxPDFTextRuns || raw == "" {
				return
			}
			var decoded string
			if enc := getEncoder(state.fontName); enc != nil {
				decoded = enc.Decode(raw)
			} else {
				decoded = raw
			}
			if decoded == "" {
				return
			}
			full := tm.mul(state.ctm)
			x, y := full.apply(0, 0)
			scale := math.Hypot(full.a, full.b)
			fs := math.Abs(state.fontSize) * scale
			if fs <= 0 {
				fs = 10
			}
			runs = append(runs, pdfTextRun{x: x, y: y, fontSize: fs, text: decoded})
		}

		popFloats := func(stk *pdf.Stack, n int) []float64 {
			vals := make([]float64, n)
			for i := n - 1; i >= 0; i-- {
				if stk.Len() > 0 {
					vals[i] = stk.Pop().Float64()
				}
			}
			return vals
		}

		pdf.Interpret(strm, func(stk *pdf.Stack, op string) {
			switch op {
			case "q":
				stack = append(stack, state)
			case "Q":
				if len(stack) > 0 {
					state = stack[len(stack)-1]
					stack = stack[:len(stack)-1]
				}
			case "cm":
				if stk.Len() >= 6 {
					v := popFloats(stk, 6)
					state.ctm = (pdfMatrix{v[0], v[1], v[2], v[3], v[4], v[5]}).mul(state.ctm)
				}
			case "BT":
				tm = identityMatrix
				tlm = identityMatrix
			case "ET":
				tm = identityMatrix
				tlm = identityMatrix
			case "Tm":
				if stk.Len() >= 6 {
					v := popFloats(stk, 6)
					tm = pdfMatrix{v[0], v[1], v[2], v[3], v[4], v[5]}
					tlm = tm
				}
			case "Td":
				if stk.Len() >= 2 {
					v := popFloats(stk, 2)
					tlm = (pdfMatrix{1, 0, 0, 1, v[0], v[1]}).mul(tlm)
					tm = tlm
				}
			case "TD":
				if stk.Len() >= 2 {
					v := popFloats(stk, 2)
					state.leading = -v[1]
					tlm = (pdfMatrix{1, 0, 0, 1, v[0], v[1]}).mul(tlm)
					tm = tlm
				}
			case "TL":
				if stk.Len() >= 1 {
					state.leading = stk.Pop().Float64()
				}
			case "T*":
				tlm = (pdfMatrix{1, 0, 0, 1, 0, -state.leading}).mul(tlm)
				tm = tlm
			case "Tf":
				if stk.Len() >= 2 {
					state.fontSize = stk.Pop().Float64()
					state.fontName = stk.Pop().Name()
				}
			case "Tj":
				if stk.Len() >= 1 {
					emit(stk.Pop().RawString())
				}
			case "'":
				tlm = (pdfMatrix{1, 0, 0, 1, 0, -state.leading}).mul(tlm)
				tm = tlm
				if stk.Len() >= 1 {
					emit(stk.Pop().RawString())
				}
			case "\"":
				if stk.Len() >= 3 {
					s := stk.Pop().RawString()
					_ = stk.Pop()
					_ = stk.Pop()
					tlm = (pdfMatrix{1, 0, 0, 1, 0, -state.leading}).mul(tlm)
					tm = tlm
					emit(s)
				}
			case "TJ":
				if stk.Len() >= 1 {
					arr := stk.Pop()
					if arr.Kind() == pdf.Array {
						var buf strings.Builder
						for i := 0; i < arr.Len(); i++ {
							el := arr.Index(i)
							if el.Kind() == pdf.String {
								buf.WriteString(el.RawString())
							} else if el.Float64() < -180 && buf.Len() > 0 {
								emit(buf.String())
								buf.Reset()
								emit(" ")
							}
						}
						if buf.Len() > 0 {
							emit(buf.String())
						}
					}
				}
			case "Do":
				if stk.Len() >= 1 && !xobjDict.IsNull() {
					name := stk.Pop().Name()
					child := xobjDict.Key(name)
					if child.IsNull() || child.Key("Subtype").Name() != "Form" {
						return
					}
					childCTM := state.ctm
					if mat := child.Key("Matrix"); mat.Kind() == pdf.Array && mat.Len() == 6 {
						childCTM = (pdfMatrix{
							mat.Index(0).Float64(), mat.Index(1).Float64(),
							mat.Index(2).Float64(), mat.Index(3).Float64(),
							mat.Index(4).Float64(), mat.Index(5).Float64(),
						}).mul(childCTM)
					}
					childRes := child.Key("Resources")
					if childRes.IsNull() {
						childRes = res
					}
					walkStream(child, childRes, childCTM, depth+1)
				}
			}
		})
	}

	walkStream(contents, pageRes, identityMatrix, 0)
	if len(runs) == 0 {
		return ""
	}

	// Sort top-to-bottom (higher PDF Y first), then left-to-right within each line bucket.
	slices.SortFunc(runs, func(a, b pdfTextRun) int {
		if math.Abs(a.y-b.y) > 2.5 {
			return cmp.Compare(b.y, a.y)
		}
		return cmp.Compare(a.x, b.x)
	})

	var (
		lines   []string
		lineBuf strings.Builder
		lastY   = runs[0].y
		lastX   = runs[0].x
		lastLen = 0
		lastFS  = runs[0].fontSize
	)
	flush := func() {
		if line := strings.TrimSpace(lineBuf.String()); line != "" {
			lines = append(lines, line)
		}
		lineBuf.Reset()
	}

	for i, r := range runs {
		if i > 0 && math.Abs(r.y-lastY) > max(2.5, lastFS*0.5) {
			flush()
			lastX = r.x
			lastLen = 0
		} else if i > 0 && lineBuf.Len() > 0 {
			estEnd := lastX + estimateRunWidth(lineBufLastRune(lineBuf.String()), lastLen, lastFS)
			gap := r.x - estEnd
			if gap > lastFS*0.32 && !strings.HasSuffix(lineBuf.String(), " ") && !strings.HasPrefix(r.text, " ") {
				lineBuf.WriteByte(' ')
			}
		}
		lineBuf.WriteString(r.text)
		lastY = r.y
		lastX = r.x
		lastLen = len([]rune(r.text))
		lastFS = r.fontSize
	}
	flush()
	return strings.Join(lines, "\n")
}

func lineBufLastRune(s string) rune {
	var last rune
	for _, r := range s {
		last = r
	}
	return last
}

// Wide glyphs (m, w, @, uppercase display letters) exceed 0.52*fs and trigger spurious spaces if underestimated.
func estimateRunWidth(lastRune rune, runeCount int, fontSize float64) float64 {
	if runeCount <= 1 {
		switch {
		case strings.ContainsRune("mMwW@%&_", lastRune):
			return fontSize * 0.92
		case lastRune >= 'A' && lastRune <= 'Z':
			return fontSize * 0.72
		case strings.ContainsRune("iIljtf.,:;!'|", lastRune):
			return fontSize * 0.28
		default:
			return fontSize * 0.56
		}
	}
	return float64(runeCount) * fontSize * 0.56
}
