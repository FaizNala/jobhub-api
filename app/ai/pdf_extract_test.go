package ai

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func buildMinimalTestPDF(contentStream string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	offsets := make([]int, 0, 6)
	writeObj := func(num int, body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>")
	writeObj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	writeObj(5, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(contentStream), contentStream))

	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefOffset)
	return buf.Bytes()
}

func TestExtractPDFText(t *testing.T) {
	pdfBytes := buildMinimalTestPDF("BT /F1 12 Tf 72 720 Td (Faiz Nala Senior Engineer) Tj ET")
	text, err := ExtractPDFText(pdfBytes, 0)
	if err != nil {
		t.Fatalf("ExtractPDFText() error = %v", err)
	}
	if !strings.Contains(text, "Faiz Nala Senior Engineer") {
		t.Fatalf("expected extracted text to contain resume line, got %q", text)
	}

	scannedPDF := buildMinimalTestPDF("")
	emptyText, err := ExtractPDFText(scannedPDF, 0)
	if err != nil {
		t.Fatalf("ExtractPDFText(empty page) error = %v", err)
	}
	if emptyText != "" {
		t.Fatalf("expected empty text for image-only/empty PDF, got %q", emptyText)
	}

	if _, err := ExtractPDFText([]byte("not a valid pdf"), 0); err == nil {
		t.Fatal("expected error for corrupt non-PDF bytes")
	}
}

func buildFormXObjectTestPDF(xobjStream string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	offsets := make([]int, 0, 6)
	writeObj := func(num int, body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}

	pageStream := "q /X7 Do Q"
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /X7 6 0 R >> >> /Contents 5 0 R >>")
	writeObj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	writeObj(5, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(pageStream), pageStream))
	writeObj(6, fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Length %d >>\nstream\n%s\nendstream", len(xobjStream), xobjStream))

	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefOffset)
	return buf.Bytes()
}

func TestExtractPDFTextRecursesIntoFormXObject(t *testing.T) {
	xobj := "BT /F1 14 Tf 1 0 0 1 40 700 Tm (M) Tj 12 0 Td (a) Tj 8 0 Td (l) Tj 4 0 Td (a) Tj 8 0 Td (n) Tj 8 0 Td (g) Tj ET"
	pdfBytes := buildFormXObjectTestPDF(xobj)
	text, err := ExtractPDFText(pdfBytes, 0)
	if err != nil {
		t.Fatalf("ExtractPDFText(form xobject) error = %v", err)
	}
	if !strings.Contains(text, "Malang") {
		t.Fatalf("expected Form XObject text without spurious spaces, got %q", text)
	}
}
