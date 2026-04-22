package display

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	pdfapi "github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfmodel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"github.com/lucifer9/icat-go/internal/imgutil"
)

func sampleTextPDFData(t testing.TB) []byte {
	t.Helper()
	content := strings.Join([]string{
		"BT",
		"/F1 12 Tf",
		"1 0 0 1 72 720 Tm",
		"<000100020003000400050006000700080009000A000B000C000D000E000F0010" +
			"000100020003000400050006000700080009000A000B000C000D000E000F0010" +
			"000100020003000400050006000700080009000A000B000C000D000E000F0010" +
			"000100020003000400050006000700080009000A000B000C000D000E000F0010> Tj",
		"ET",
	}, "\n")

	cmap := strings.Join([]string{
		"/CIDInit /ProcSet findresource begin",
		"12 dict begin",
		"begincmap",
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> def",
		"/CMapName /Adobe-Identity-UCS def",
		"/CMapType 2 def",
		"1 begincodespacerange",
		"<0001> <0010>",
		"endcodespacerange",
		"16 beginbfchar",
		"<0001> <4F60>",
		"<0002> <597D>",
		"<0003> <4E16>",
		"<0004> <754C>",
		"<0005> <6B22>",
		"<0006> <8FCE>",
		"<0007> <4F7F>",
		"<0008> <7528>",
		"<0009> <732B>",
		"<000A> <7EC8>",
		"<000B> <7AEF>",
		"<000C> <56FE>",
		"<000D> <50CF>",
		"<000E> <9884>",
		"<000F> <89C8>",
		"<0010> <5668>",
		"endbfchar",
		"endcmap",
		"CMapName currentdict /CMap defineresource pop",
		"end",
		"end",
	}, "\n")

	return buildTestPDF(content, streamObject(cmap))
}

func sampleImagePDFData(t testing.TB) []byte {
	t.Helper()
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "sample.png")
	pdfPath := filepath.Join(dir, "sample.pdf")
	png, err := imgutil.EncodePNG(image.NewRGBA(image.Rect(0, 0, 32, 24)))
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	if err := os.WriteFile(imgPath, png, 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := pdfapi.ImportImagesFile([]string{imgPath}, pdfPath, pdfcpu.DefaultImportConfig(), nil); err != nil {
		t.Fatalf("ImportImagesFile failed: %v", err)
	}
	data, err := os.ReadFile(pdfPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	return data
}

func buildTestPDF(content string, extraObjects ...string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		streamObject(content),
	}
	objects = append(objects, extraObjects...)

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF", len(objects)+1, xrefOffset)
	return buf.Bytes()
}

func streamObject(body string) string {
	return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(body), body)
}

func TestSanitizeText(t *testing.T) {
	if got := sanitizeText("Hello, world!"); got != "Hello, world!" {
		t.Fatalf("unexpected sanitized text: %q", got)
	}
	if got := sanitizeText("line1\nline2\ttab\r"); got != "line1\nline2\ttab\r" {
		t.Fatalf("unexpected sanitized multiline text: %q", got)
	}
	if got := sanitizeText("\x1b[31mred\x1b[0m"); got != "[31mred[0m" {
		t.Fatalf("unexpected escape-stripped text: %q", got)
	}
	if got := sanitizeText("hel\x00lo"); got != "hello" {
		t.Fatalf("unexpected control-stripped text: %q", got)
	}
}

func TestParseCMap(t *testing.T) {
	cmap := parseCMap("beginbfrange\n<0001><0002><4F60>\nendbfrange\nbeginbfchar\n<0003> <597D>\nendbfchar")
	if cmap[0x0001] != '你' || cmap[0x0002] != '佡' || cmap[0x0003] != '好' {
		t.Fatalf("unexpected cmap values: %#v", cmap)
	}
}

func TestDecodePDFString(t *testing.T) {
	if got := decodePDFString(`hello\nworld`); got != "hello\nworld" {
		t.Fatalf("unexpected decoded string: %q", got)
	}
	if got := decodePDFString(`\101\102`); got != "AB" {
		t.Fatalf("unexpected octal decoded string: %q", got)
	}
}

func TestExtractTextFromContentStream(t *testing.T) {
	fontCMaps := map[string]cidToUnicode{"F1": {0x4F60: '你', 0x597D: '好'}}
	content := `/F1 12 Tf <4F60597D> Tj ET`
	if got := extractTextFromContentStream(content, fontCMaps); got != "你好" {
		t.Fatalf("unexpected extracted text: %q", got)
	}
}

func TestExtractTextFromContentStreamPreservesTmLineBreaks(t *testing.T) {
	content := `/F1 12 Tf 1 0 0 1 0 100 Tm (first) Tj 1 0 0 1 0 80 Tm (second) Tj ET`
	if got := extractTextFromContentStream(content, nil); got != "first\nsecond" {
		t.Fatalf("unexpected extracted text with Tm line breaks: %q", got)
	}
}

func TestExtractTextFromContentStreamPreservesIndent(t *testing.T) {
	content := `/F1 12 Tf 1 0 0 1 0 100 Tm (base) Tj 1 0 0 1 24 80 Tm (indented) Tj ET`
	if got := extractTextFromContentStream(content, nil); got != "base\n indented" {
		t.Fatalf("unexpected extracted text with indent: %q", got)
	}
}

func TestExtractTextFromContentStreamPreservesTStarLineBreaks(t *testing.T) {
	content := `/F1 12 Tf 1 0 0 1 0 100 Tm (first) Tj T* (second) Tj ET`
	if got := extractTextFromContentStream(content, nil); got != "first\nsecond" {
		t.Fatalf("unexpected extracted text with T* line breaks: %q", got)
	}
}

func TestPreparePDF1SampleText(t *testing.T) {
	data := sampleTextPDFData(t)
	result, err := preparePDF(data, "sample-text.pdf", 0)
	if err != nil {
		t.Fatalf("preparePDF failed: %v", err)
	}
	text := strings.TrimSpace(result.text)
	if len(text) < minPDFTextChars {
		t.Fatalf("expected at least %d chars of extracted text, got %d", minPDFTextChars, len(text))
	}
	if len(result.imageData) != 0 {
		t.Fatal("expected text result, got image fallback")
	}
	hasNonASCII := false
	for _, r := range text {
		if r > unicode.MaxASCII {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		t.Fatal("expected extracted text to include non-ASCII characters")
	}
}

func TestPreparePDF2SampleImageFallback(t *testing.T) {
	data := sampleImagePDFData(t)
	result, err := preparePDF(data, "sample-image.pdf", 0)
	if err != nil {
		t.Fatalf("preparePDF failed: %v", err)
	}
	if result.text != "" {
		t.Fatalf("expected image fallback, got text: %q", result.text)
	}
	if len(result.imageData) == 0 {
		t.Fatal("expected extracted image bytes")
	}
	if _, err := imgutil.DecodeWithLimits(result.imageData); err != nil {
		t.Fatalf("expected fallback image to be decodable: %v", err)
	}
}

func TestPreparePDFOutOfRangeClampsToLastPage(t *testing.T) {
	data := sampleTextPDFData(t)
	result, err := preparePDF(data, "sample-text.pdf", 999999)
	if err != nil {
		t.Fatalf("preparePDF failed: %v", err)
	}
	if result.warning == "" {
		t.Fatal("expected out-of-range PDF warning")
	}
	if !strings.Contains(result.warning, "showing last page") {
		t.Fatalf("unexpected warning: %q", result.warning)
	}
}

func BenchmarkLoadPDFContext2SampleP100(b *testing.B) {
	data := sampleImagePDFData(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctx, err := loadPDFContext(data)
		if err != nil {
			b.Fatalf("loadPDFContext failed: %v", err)
		}
		_ = ctx
	}
}

func BenchmarkReadPDFContext2SampleP100(b *testing.B) {
	data := sampleImagePDFData(b)
	conf := pdfmodel.NewDefaultConfiguration()
	conf.Cmd = defaultPDFCmd
	conf.ValidationMode = pdfmodel.ValidationRelaxed
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctx, err := pdfapi.ReadContext(bytes.NewReader(data), conf)
		if err != nil {
			b.Fatalf("ReadContext failed: %v", err)
		}
		_ = ctx
	}
}

func BenchmarkReadValidatePDFContext2SampleP100(b *testing.B) {
	data := sampleImagePDFData(b)
	conf := pdfmodel.NewDefaultConfiguration()
	conf.Cmd = defaultPDFCmd
	conf.ValidationMode = pdfmodel.ValidationRelaxed
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctx, err := pdfapi.ReadAndValidate(bytes.NewReader(data), conf)
		if err != nil {
			b.Fatalf("ReadAndValidate failed: %v", err)
		}
		_ = ctx
	}
}

func BenchmarkPreparePDF2SampleP100(b *testing.B) {
	data := sampleImagePDFData(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := preparePDF(data, "sample-image.pdf", 100)
		if err != nil {
			b.Fatalf("preparePDF failed: %v", err)
		}
		_ = result
	}
}
