package display

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	pdfapi "github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfmodel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	pdftypes "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/lucifer9/icat-go/internal/imgutil"
	"github.com/lucifer9/icat-go/internal/term"
)

const (
	minPDFTextChars                                    = 50
	maxPDFTextBytes                                    = 8 * 1024 * 1024
	maxPDFDecompressedStreamBytes                      = 64 * 1024 * 1024
	rawFallbackFontKey                                 = "__raw_fallback__"
	defaultPDFCmd                 pdfmodel.CommandMode = pdfmodel.EXTRACTIMAGES
)

type cidToUnicode map[uint16]rune

type pdfResult struct {
	warning   string
	text      string
	imageData []byte
}

type pdfTextRun struct {
	text     string
	x        float64
	y        float64
	fontSize float64
	width    float64
	order    int
}

type pdfTextLine struct {
	runs     []pdfTextRun
	y        float64
	fontSize float64
}

var (
	spacesRE  = regexp.MustCompile(`[ \t]+`)
	tokenRE   = regexp.MustCompile(`(?P<et>\bET\b)|(?P<tstar>T\*)|(?P<tm>[-+]?\d+(?:\.\d+)?\s+[-+]?\d+(?:\.\d+)?\s+[-+]?\d+(?:\.\d+)?\s+[-+]?\d+(?:\.\d+)?\s+(?P<tmx>[-+]?\d+(?:\.\d+)?)\s+(?P<tmy>[-+]?\d+(?:\.\d+)?)\s+Tm)|(?P<td>(?P<tdx>[-+]?\d+(?:\.\d+)?)\s+(?P<tdy>[-+]?\d+(?:\.\d+)?)\s+T[Dd])|/(?P<font>\w+)\s+(?P<fontsize>\d+(?:\.\d+)?)\s+Tf|<(?P<hex>[0-9a-fA-F]+)>\s*Tj|\((?P<lit>[^)]*(?:\\.[^)]*)*)\)\s*Tj|\[(?P<arr>[^\]]*)\]\s*TJ`)
	tjTokenRE = regexp.MustCompile(`<([0-9a-fA-F]+)>|\(([^)]*(?:\\.[^)]*)*)\)`)

	cmapSectionRE = regexp.MustCompile(`(?s)beginbfrange\s*(.*?)endbfrange`)
	cmapEntryRE   = regexp.MustCompile(`<([0-9a-fA-F]+)><([0-9a-fA-F]+)><([0-9a-fA-F]+)>`)
	cmapCharSecRE = regexp.MustCompile(`(?s)beginbfchar\s*(.*?)endbfchar`)
	cmapCharRE    = regexp.MustCompile(`<([0-9a-fA-F]+)>\s*<([0-9a-fA-F]+)>`)
)

var tokenSubexp = namedSubexpressions(tokenRE)

func PDF(path string, page *int, ts term.Size, tmux bool) error {
	label := path
	if label == "" {
		label = "<stdin>"
	}
	data, err := imgutil.ReadSource(path)
	if err != nil {
		return fmt.Errorf("failed to read PDF %s: %w", label, err)
	}
	return runPDFStrategies(data, label, pageValue(page), ts, tmux)
}

func PDFFromBytes(data []byte, page *int, ts term.Size, tmux bool) error {
	return runPDFStrategies(data, "<stdin>", pageValue(page), ts, tmux)
}

func runPDFStrategies(data []byte, label string, page int, ts term.Size, tmux bool) error {
	result, err := preparePDF(data, label, page)
	if err != nil {
		return err
	}
	if result.text != "" {
		if result.warning != "" {
			_, _ = fmt.Fprintln(os.Stderr, result.warning)
		}
		_, err := io.WriteString(os.Stdout, sanitizeText(result.text))
		return err
	}
	if result.warning != "" {
		_, _ = fmt.Fprintln(os.Stderr, result.warning)
	}
	return ImageFromBytes(result.imageData, ts, tmux)
}

func preparePDF(data []byte, label string, page int) (pdfResult, error) {
	ctx, err := loadPDFContext(data)
	if err != nil {
		return pdfResult{}, fmt.Errorf("failed to load PDF %s: %w", label, err)
	}

	effectivePage, warning := clampPDFPage(page, ctx.PageCount, label)
	if effectivePage > 0 {
		if err := ensurePDFOptimized(ctx); err != nil {
			return pdfResult{}, fmt.Errorf("failed to prepare PDF %s image data: %w", label, err)
		}
		imageData, imageErr := extractLargestImage(ctx, effectivePage)
		if imageErr == nil {
			return pdfResult{warning: warning, imageData: imageData}, nil
		}

		text, textErr := extractTextPDFCPU(ctx, data, effectivePage)
		if len(strings.TrimSpace(text)) >= minPDFTextChars {
			return pdfResult{warning: warning, text: text}, nil
		}
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			return pdfResult{warning: warning, text: trimmed}, nil
		}
		if textErr != nil {
			return pdfResult{}, fmt.Errorf("failed to extract content from PDF %s: %w", label, textErr)
		}
		return pdfResult{}, fmt.Errorf("failed to extract content from PDF %s: %w", label, imageErr)
	}

	text, textErr := extractTextPDFCPU(ctx, data, effectivePage)
	if len(strings.TrimSpace(text)) >= minPDFTextChars {
		return pdfResult{warning: warning, text: text}, nil
	}

	if err := ensurePDFOptimized(ctx); err != nil {
		return pdfResult{}, fmt.Errorf("failed to prepare PDF %s image data: %w", label, err)
	}
	imageData, imageErr := extractLargestImage(ctx, effectivePage)
	if imageErr == nil {
		return pdfResult{warning: warning, imageData: imageData}, nil
	}

	if trimmed := strings.TrimSpace(text); trimmed != "" {
		return pdfResult{warning: warning, text: trimmed}, nil
	}
	if textErr != nil {
		return pdfResult{}, fmt.Errorf("failed to extract content from PDF %s: %w", label, textErr)
	}
	if imageErr != nil {
		return pdfResult{}, fmt.Errorf("failed to extract content from PDF %s: %w", label, imageErr)
	}
	return pdfResult{}, fmt.Errorf("no extractable content in PDF %s", label)
}

func loadPDFContext(data []byte) (*pdfmodel.Context, error) {
	conf := pdfmodel.NewDefaultConfiguration()
	conf.Cmd = defaultPDFCmd
	conf.ValidationMode = pdfmodel.ValidationRelaxed
	return pdfapi.ReadAndValidate(bytes.NewReader(data), conf)
}

func ensurePDFOptimized(ctx *pdfmodel.Context) error {
	if ctx == nil || ctx.Optimized {
		return nil
	}
	return pdfapi.OptimizeContext(ctx)
}

func extractTextPDFCPU(ctx *pdfmodel.Context, raw []byte, page int) (string, error) {
	rawFallback := scanCMapsFromRaw(raw)
	if page == 0 {
		var out strings.Builder
		for pageNr := 1; pageNr <= ctx.PageCount; pageNr++ {
			text, err := extractPageText(ctx, pageNr, rawFallback)
			if err != nil {
				continue
			}
			pushPageText(&out, text)
			if out.Len() > maxPDFTextBytes {
				return "", fmt.Errorf("extracted PDF text exceeds %d MiB limit", maxPDFTextBytes/(1024*1024))
			}
		}
		return out.String(), nil
	}
	return extractPageText(ctx, page, rawFallback)
}

func clampPDFPage(page int, total int, label string) (int, string) {
	if page == 0 || total == 0 {
		return page, ""
	}
	if page <= total {
		return page, ""
	}
	return total, fmt.Sprintf("warning: page %d out of range for PDF %s, showing last page %d", page, label, total)
}

func extractPageText(ctx *pdfmodel.Context, pageNr int, rawFallback cidToUnicode) (string, error) {
	pageDict, _, inh, err := ctx.PageDict(pageNr, false)
	if err != nil {
		return "", err
	}

	fontCMaps, err := collectFontCMaps(ctx, pageDict, inh)
	if err != nil {
		fontCMaps = map[string]cidToUnicode{}
	}
	if len(rawFallback) > 0 {
		fontCMaps[rawFallbackFontKey] = rawFallback
	}

	content, err := ctx.PageContent(pageDict, pageNr)
	if err != nil {
		return "", err
	}
	if len(content) > maxPDFDecompressedStreamBytes {
		return "", fmt.Errorf("page content exceeds %d MiB limit", maxPDFDecompressedStreamBytes/(1024*1024))
	}

	return extractTextFromContentStream(string(bytes.ToValidUTF8(content, nil)), fontCMaps), nil
}

func collectFontCMaps(ctx *pdfmodel.Context, pageDict pdftypes.Dict, inh *pdfmodel.InheritedPageAttrs) (map[string]cidToUnicode, error) {
	resources := pdftypes.Dict(nil)
	if inh != nil && inh.Resources != nil {
		resources = inh.Resources
	}
	if resources == nil {
		obj, found := pageDict.Find("Resources")
		if !found {
			return nil, fmt.Errorf("no resources")
		}
		resources, _ = ctx.DereferenceDict(obj)
	}
	if resources == nil {
		return nil, fmt.Errorf("no resources")
	}

	fontObj, found := resources.Find("Font")
	if !found {
		return nil, fmt.Errorf("no fonts")
	}
	fontDict, err := ctx.DereferenceDict(fontObj)
	if err != nil || fontDict == nil {
		return nil, fmt.Errorf("no fonts")
	}

	result := map[string]cidToUnicode{}
	for fontName, fontRef := range fontDict {
		fontInner, err := ctx.DereferenceDict(fontRef)
		if err != nil || fontInner == nil {
			continue
		}
		toUnicodeObj, found := fontInner.Find("ToUnicode")
		if !found {
			continue
		}
		sd, _, err := ctx.DereferenceStreamDict(toUnicodeObj)
		if err != nil || sd == nil {
			continue
		}
		if err := sd.Decode(); err != nil {
			continue
		}
		cmap := parseCMap(string(bytes.ToValidUTF8(sd.Content, nil)))
		if len(cmap) > 0 {
			result[fontName] = cmap
		}
	}

	return result, nil
}

func extractLargestImage(ctx *pdfmodel.Context, page int) ([]byte, error) {
	pageNr := page
	if pageNr == 0 {
		pageNr = 1
	}
	images, err := pdfcpu.ExtractPageImages(ctx, pageNr, false)
	if err != nil {
		return nil, err
	}

	var bestData []byte
	bestArea := int64(-1)
	for _, img := range images {
		if img.Reader == nil {
			continue
		}
		data, err := imgutil.ReadLimited(img.Reader)
		if err != nil || len(data) == 0 {
			continue
		}
		area := int64(img.Width) * int64(img.Height)
		if area <= 0 {
			decoded, err := imgutil.DecodeWithLimits(data)
			if err == nil {
				bounds := decoded.Bounds()
				area = int64(bounds.Dx()) * int64(bounds.Dy())
			}
		}
		if area > bestArea {
			bestData = data
			bestArea = area
		}
		if bestArea < 0 && len(bestData) == 0 {
			bestData = data
		}
	}
	if len(bestData) == 0 {
		return nil, fmt.Errorf("no decodable images found on page")
	}
	return bestData, nil
}

func sanitizeText(input string) string {
	var out strings.Builder
	for _, r := range input {
		if r == '\n' || r == '\t' || r == '\r' {
			out.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func scanCMapsFromRaw(data []byte) cidToUnicode {
	if len(data) > maxPDFTextBytes {
		return nil
	}
	return parseCMap(string(bytes.ToValidUTF8(data, nil)))
}

func parseCMap(data string) cidToUnicode {
	const maxCMapEntries = 1_000_000
	m := cidToUnicode{}

	for _, section := range cmapSectionRE.FindAllStringSubmatch(data, -1) {
		for _, entry := range cmapEntryRE.FindAllStringSubmatch(section[1], -1) {
			lo, err1 := strconv.ParseUint(entry[1], 16, 16)
			hi, err2 := strconv.ParseUint(entry[2], 16, 16)
			dst, err3 := strconv.ParseUint(entry[3], 16, 32)
			if err1 != nil || err2 != nil || err3 != nil {
				continue
			}
			for cid := lo; cid <= hi; cid++ {
				if len(m) >= maxCMapEntries {
					return m
				}
				cp := dst + (cid - lo)
				if r := rune(cp); r != utf8.RuneError || cp == utf8.RuneError {
					m[uint16(cid)] = r
				}
			}
		}
	}

	for _, section := range cmapCharSecRE.FindAllStringSubmatch(data, -1) {
		for _, entry := range cmapCharRE.FindAllStringSubmatch(section[1], -1) {
			if len(m) >= maxCMapEntries {
				return m
			}
			src, err1 := strconv.ParseUint(entry[1], 16, 16)
			dst, err2 := strconv.ParseUint(entry[2], 16, 32)
			if err1 != nil || err2 != nil {
				continue
			}
			if r := rune(dst); r != utf8.RuneError || dst == utf8.RuneError {
				m[uint16(src)] = r
			}
		}
	}

	return m
}

func extractTextFromContentStream(content string, fontCMaps map[string]cidToUnicode) string {
	runs := collectPDFTextRuns(content, fontCMaps)
	return renderPDFTextRuns(runs)
}

func collectPDFTextRuns(content string, fontCMaps map[string]cidToUnicode) []pdfTextRun {
	runs := make([]pdfTextRun, 0, 64)
	currentFont := ""
	fontSize := 12.0
	lineLeading := fontSize * 1.2
	curX := math.NaN()
	curY := math.NaN()
	lineStartX := math.NaN()
	lineStartY := math.NaN()
	order := 0

	appendText := func(text string) {
		text = normalizePDFRunText(text)
		if text == "" {
			return
		}
		x := curX
		if math.IsNaN(x) {
			x = lineStartX
		}
		y := curY
		if math.IsNaN(y) {
			y = lineStartY
		}
		width := estimatePDFTextWidth(text, fontSize)
		runs = append(runs, pdfTextRun{text: text, x: x, y: y, fontSize: fontSize, width: width, order: order})
		order++
		if !math.IsNaN(curX) {
			curX += width
		}
	}

	for _, match := range tokenRE.FindAllStringSubmatch(content, -1) {
		switch {
		case submatch(match, "et") != "":
			curX = math.NaN()
			curY = math.NaN()

		case submatch(match, "tstar") != "":
			if !math.IsNaN(lineStartX) {
				curX = lineStartX
			}
			if !math.IsNaN(lineStartY) {
				lineStartY -= lineLeading
				curY = lineStartY
			}

		case submatch(match, "tmy") != "":
			if x, err := strconv.ParseFloat(submatch(match, "tmx"), 64); err == nil {
				curX = x
				lineStartX = x
			}
			if y, err := strconv.ParseFloat(submatch(match, "tmy"), 64); err == nil {
				curY = y
				lineStartY = y
			}

		case submatch(match, "tdy") != "":
			if dx, err := strconv.ParseFloat(submatch(match, "tdx"), 64); err == nil {
				if math.IsNaN(lineStartX) {
					lineStartX = dx
				} else {
					lineStartX += dx
				}
				curX = lineStartX
			}
			if dy, err := strconv.ParseFloat(submatch(match, "tdy"), 64); err == nil {
				if math.IsNaN(lineStartY) {
					lineStartY = dy
				} else {
					lineStartY += dy
				}
				curY = lineStartY
				if dy != 0 {
					lineLeading = math.Abs(dy)
				}
			}

		case submatch(match, "font") != "":
			currentFont = submatch(match, "font")
			if size, err := strconv.ParseFloat(submatch(match, "fontsize"), 64); err == nil && size > 0 {
				fontSize = size
				if lineLeading <= 0 {
					lineLeading = fontSize * 1.2
				}
			}

		case submatch(match, "hex") != "":
			if cmap := currentCMap(fontCMaps, currentFont); cmap != nil {
				appendText(decodeHexString(submatch(match, "hex"), cmap))
			}

		case submatch(match, "lit") != "":
			appendText(decodePDFString(submatch(match, "lit")))

		case submatch(match, "arr") != "":
			appendText(decodeTJArray(submatch(match, "arr"), currentCMap(fontCMaps, currentFont)))
		}
	}

	return runs
}

func renderPDFTextRuns(runs []pdfTextRun) string {
	if len(runs) == 0 {
		return ""
	}

	ordered := append([]pdfTextRun(nil), runs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].order < ordered[j].order
	})

	lines := groupPDFTextRuns(ordered)
	baseX := math.NaN()
	for _, line := range lines {
		if x, ok := firstKnownPDFX(line.runs); ok {
			if math.IsNaN(baseX) || x < baseX {
				baseX = x
			}
		}
	}

	var out strings.Builder
	for i, line := range lines {
		if i > 0 {
			out.WriteByte('\n')
		}
		renderPDFLine(&out, line, baseX)
	}
	return strings.TrimRight(out.String(), "\n")
}

func groupPDFTextRuns(runs []pdfTextRun) []pdfTextLine {
	lines := make([]pdfTextLine, 0, len(runs))
	for _, run := range runs {
		lineIndex := -1
		for i := range lines {
			if samePDFTextLine(lines[i], run) {
				lineIndex = i
				break
			}
		}
		if lineIndex == -1 {
			lines = append(lines, pdfTextLine{runs: []pdfTextRun{run}, y: run.y, fontSize: run.fontSize})
			continue
		}
		line := &lines[lineIndex]
		line.runs = append(line.runs, run)
		if !math.IsNaN(run.y) {
			if math.IsNaN(line.y) {
				line.y = run.y
			} else {
				line.y = (line.y*float64(len(line.runs)-1) + run.y) / float64(len(line.runs))
			}
		}
		if run.fontSize > line.fontSize {
			line.fontSize = run.fontSize
		}
	}
	return lines
}

func samePDFTextLine(line pdfTextLine, run pdfTextRun) bool {
	if math.IsNaN(line.y) || math.IsNaN(run.y) {
		return false
	}
	return math.Abs(line.y-run.y) <= samePDFLineTolerance(line.fontSize, run.fontSize)
}

func samePDFLineTolerance(a, b float64) float64 {
	fontSize := math.Max(a, b)
	if fontSize <= 0 || math.IsNaN(fontSize) {
		fontSize = 12
	}
	return math.Max(1.5, fontSize*0.6)
}

func renderPDFLine(out *strings.Builder, line pdfTextLine, baseX float64) {
	sort.SliceStable(line.runs, func(i, j int) bool {
		xi, xj := line.runs[i].x, line.runs[j].x
		switch {
		case math.IsNaN(xi) && math.IsNaN(xj):
			return line.runs[i].order < line.runs[j].order
		case math.IsNaN(xi):
			return false
		case math.IsNaN(xj):
			return true
		case math.Abs(xi-xj) > 0.25:
			return xi < xj
		default:
			return line.runs[i].order < line.runs[j].order
		}
	})

	fontSize := line.fontSize
	if fontSize <= 0 || math.IsNaN(fontSize) {
		fontSize = 12
	}
	spaceWidth := math.Max(1.0, fontSize*0.5)
	indentWidth := math.Max(1.0, fontSize*4.0)
	if x, ok := firstKnownPDFX(line.runs); ok && !math.IsNaN(baseX) {
		indent := int(math.Round((x - baseX) / indentWidth))
		if indent > 12 {
			indent = 12
		}
		if indent < 0 {
			indent = 0
		}
		for range indent {
			out.WriteByte(' ')
		}
	}

	prevEndX := math.NaN()
	for i, run := range line.runs {
		if i > 0 {
			if !math.IsNaN(prevEndX) && !math.IsNaN(run.x) {
				gap := run.x - prevEndX
				if gap > spaceWidth*0.25 {
					out.WriteByte(' ')
				}
			}
		}
		out.WriteString(run.text)
		if !math.IsNaN(run.x) {
			prevEndX = run.x + run.width
		}
	}
}

func firstKnownPDFX(runs []pdfTextRun) (float64, bool) {
	for _, run := range runs {
		if !math.IsNaN(run.x) {
			return run.x, true
		}
	}
	return 0, false
}

func normalizePDFRunText(s string) string {
	return spacesRE.ReplaceAllString(strings.TrimSpace(s), " ")
}

func estimatePDFTextWidth(text string, fontSize float64) float64 {
	if fontSize <= 0 || math.IsNaN(fontSize) {
		fontSize = 12
	}
	width := 0.0
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			width += fontSize * 0.35
		case r <= unicode.MaxASCII:
			width += fontSize * 0.55
		default:
			width += fontSize
		}
	}
	return width
}

func decodeTJArray(body string, cmap cidToUnicode) string {
	var out strings.Builder
	for _, match := range tjTokenRE.FindAllStringSubmatch(body, -1) {
		if match[1] != "" {
			if cmap != nil {
				out.WriteString(decodeHexString(match[1], cmap))
			}
			continue
		}
		out.WriteString(decodePDFString(match[2]))
	}
	return out.String()
}

func decodeHexString(hex string, cmap cidToUnicode) string {
	if cmap == nil || len(hex)%2 != 0 {
		return ""
	}
	buf, err := decodeHexBytes(hex)
	if err != nil || len(buf)%2 != 0 {
		return ""
	}
	var out strings.Builder
	for i := 0; i+1 < len(buf); i += 2 {
		cid := uint16(buf[i])<<8 | uint16(buf[i+1])
		if r, ok := cmap[cid]; ok {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func decodeHexBytes(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("odd hex length")
	}
	buf := make([]byte, 0, len(s)/2)
	for i := 0; i < len(s); i += 2 {
		v, err := strconv.ParseUint(s[i:i+2], 16, 8)
		if err != nil {
			return nil, err
		}
		buf = append(buf, byte(v))
	}
	return buf, nil
}

func decodePDFString(s string) string {
	var out strings.Builder
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' && i+1 < len(b) {
			i++
			switch b[i] {
			case 'n':
				out.WriteByte('\n')
			case 'r':
				out.WriteByte('\r')
			case 't':
				out.WriteByte('\t')
			case 'b':
				out.WriteByte('\b')
			case 'f':
				out.WriteByte('\f')
			case '(', ')', '\\':
				out.WriteByte(b[i])
			case '0', '1', '2', '3', '4', '5', '6', '7':
				val := uint32(b[i] - '0')
				for j := 0; j < 2 && i+1 < len(b) && b[i+1] >= '0' && b[i+1] <= '7'; j++ {
					i++
					val = val*8 + uint32(b[i]-'0')
				}
				out.WriteRune(rune(byte(val)))
			default:
				out.WriteRune(rune(b[i]))
			}
			continue
		}
		out.WriteRune(rune(b[i]))
	}
	return out.String()
}

func namedSubexpressions(re *regexp.Regexp) map[string]int {
	m := map[string]int{}
	for i, name := range re.SubexpNames() {
		if name != "" {
			m[name] = i
		}
	}
	return m
}

func submatch(match []string, name string) string {
	idx, ok := tokenSubexp[name]
	if !ok || idx >= len(match) {
		return ""
	}
	return match[idx]
}

func currentCMap(fontCMaps map[string]cidToUnicode, currentFont string) cidToUnicode {
	if cmap, ok := fontCMaps[currentFont]; ok {
		return cmap
	}
	return fontCMaps[rawFallbackFontKey]
}

func compactBlock(s string) string {
	return spacesRE.ReplaceAllString(strings.TrimSpace(s), " ")
}

func pushPageText(out *strings.Builder, pageText string) {
	pageText = strings.TrimSpace(pageText)
	if pageText == "" {
		return
	}
	if out.Len() > 0 {
		out.WriteByte('\n')
	}
	out.WriteString(pageText)
}

func pageValue(page *int) int {
	if page == nil {
		return 0
	}
	return *page
}
