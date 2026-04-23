package display

import (
	"fmt"
	"image"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/arran4/md2png"
	"github.com/yuin/goldmark/ast"

	"github.com/lucifer9/icat-go/internal/imgutil"
	"github.com/lucifer9/icat-go/internal/kitty"
	"github.com/lucifer9/icat-go/internal/term"
)

const (
	defaultMarkdownWidth  = 1024
	defaultMarkdownMargin = 48
	defaultMarkdownFontPt = 18
	minMarkdownWidth      = 480
	markdownChunkHeight   = 8192

	markdownMacFallbackFont = "/Library/Fonts/Arial Unicode.ttf"
)

type markdownFontCandidate struct {
	path       string
	rootIndex  int
	familyRank int
	singleFont bool
	regular    bool
	fileName   string
}

type markdownFontDiscovery struct {
	paths            []string
	permissionDenied bool
}

type markdownFontResolution struct {
	fonts   md2png.Fonts
	native  *markdownNativeFonts
	path    string
	warning string
	ok      bool
}

type markdownFontAttempt struct {
	path string
	err  error
}

type markdownPagePlan struct {
	TotalHeight int
	PageHeight  int
	TotalPages  int
}

type markdownSession struct {
	data            []byte
	baseDir         string
	width           int
	fontSize        float64
	imageCache      map[string]image.Image
	resolution      markdownFontResolution
	resolutionReady bool
	nativeDoc       ast.Node
	nativeDocReady  bool
	rendered        image.Image
	renderErr       error
	renderedReady   bool
	pagePlan        markdownPagePlan
	pagePlanReady   bool
	pageHeight      int
}

type MarkdownOptions struct {
	Page       *int
	FontSizePt float64
}

func Markdown(path string, ts term.Size, tmux bool) error {
	return MarkdownWithOptions(path, ts, tmux, MarkdownOptions{})
}

func MarkdownWithOptions(path string, ts term.Size, tmux bool, opts MarkdownOptions) error {
	raw, err := imgutil.ReadSource(path)
	if err != nil {
		label := path
		if label == "" {
			label = "<stdin>"
		}
		return fmt.Errorf("failed to read Markdown %s: %w", label, err)
	}
	return markdownFromBytes(raw, markdownBaseDir(path), opts, ts, tmux)
}

func MarkdownFromBytes(data []byte, ts term.Size, tmux bool) error {
	return MarkdownFromBytesWithOptions(data, ts, tmux, MarkdownOptions{})
}

func MarkdownFromBytesWithOptions(data []byte, ts term.Size, tmux bool, opts MarkdownOptions) error {
	return markdownFromBytes(data, "", opts, ts, tmux)
}

func MarkdownPage(path string, page *int, ts term.Size, tmux bool) error {
	return MarkdownWithOptions(path, ts, tmux, MarkdownOptions{Page: page})
}

func MarkdownPageWithOptions(path string, opts MarkdownOptions, ts term.Size, tmux bool) error {
	raw, err := imgutil.ReadSource(path)
	if err != nil {
		return fmt.Errorf("failed to read Markdown %s: %w", path, err)
	}
	return markdownFromBytes(raw, markdownBaseDir(path), opts, ts, tmux)
}

func MarkdownFromBytesPage(data []byte, page *int, ts term.Size, tmux bool) error {
	return MarkdownFromBytesWithOptions(data, ts, tmux, MarkdownOptions{Page: page})
}

func MarkdownFromBytesPageWithOptions(data []byte, opts MarkdownOptions, ts term.Size, tmux bool) error {
	return markdownFromBytes(data, "", opts, ts, tmux)
}

func markdownFromBytes(data []byte, baseDir string, opts MarkdownOptions, ts term.Size, tmux bool) error {
	session := newMarkdownSession(data, baseDir, ts.PixelWidth, opts.FontSizePt)
	defer session.Close()

	pageHeight := markdownPageHeight(ts)
	plan, err := session.measurePages(pageHeight)
	if warning := session.Warning(); warning != "" {
		_, _ = fmt.Fprintln(os.Stderr, warning)
	}
	if err != nil {
		return err
	}

	if plan.TotalPages <= 1 {
		rendered, err := session.renderFull()
		if err != nil {
			return err
		}
		return sendRenderedMarkdown(rendered, ts, tmux)
	}

	return runPagedMarkdown(session, opts, ts, tmux, plan)
}

func renderMarkdown(data []byte, baseDir string, maxPixelWidth uint32) (image.Image, error) {
	rendered, _, err := renderMarkdownDetailed(data, baseDir, maxPixelWidth, 0)
	return rendered, err
}

func renderMarkdownWithFontSize(data []byte, baseDir string, maxPixelWidth uint32, fontSizePt float64) (image.Image, error) {
	rendered, _, err := renderMarkdownDetailed(data, baseDir, maxPixelWidth, fontSizePt)
	return rendered, err
}

func renderMarkdownDetailed(data []byte, baseDir string, maxPixelWidth uint32, fontSizePt float64) (image.Image, string, error) {
	session := newMarkdownSession(data, baseDir, maxPixelWidth, fontSizePt)
	defer session.Close()

	rendered, err := session.renderFull()
	if err != nil {
		return nil, session.Warning(), err
	}
	return rendered, session.Warning(), nil
}

func renderMarkdownPageDetailed(data []byte, baseDir string, maxPixelWidth uint32, pageIndex int, pageHeight int, fontSizePt float64) (image.Image, string, error) {
	session := newMarkdownSession(data, baseDir, maxPixelWidth, fontSizePt)
	defer session.Close()

	rendered, err := session.renderPage(pageIndex, pageHeight)
	if err != nil {
		return nil, session.Warning(), err
	}
	return rendered, session.Warning(), nil
}

func measureMarkdownPages(data []byte, baseDir string, maxPixelWidth uint32, pageHeight int, fontSizePt float64) (markdownPagePlan, string, error) {
	session := newMarkdownSession(data, baseDir, maxPixelWidth, fontSizePt)
	defer session.Close()

	plan, err := session.measurePages(pageHeight)
	if err != nil {
		return markdownPagePlan{}, session.Warning(), err
	}
	return plan, session.Warning(), nil
}

func safeRenderMarkdown(data []byte, opts md2png.RenderOptions) (img *image.RGBA, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("Markdown renderer panicked: %v", recovered)
		}
	}()
	return md2png.Render(data, opts)
}

func runPagedMarkdown(session *markdownSession, opts MarkdownOptions, ts term.Size, tmux bool, plan markdownPagePlan) error {
	if plan.TotalPages <= 1 {
		rendered, err := session.renderFull()
		if err != nil {
			return err
		}
		return sendRenderedMarkdown(rendered, ts, tmux)
	}

	current := 1
	if opts.Page != nil {
		current = clampInt(*opts.Page, 1, plan.TotalPages)
	}
	interactive := term.IsTerminal(os.Stdout.Fd())
	for {
		if err := renderAndSendMarkdownPage(session, current, plan, ts, tmux); err != nil {
			return err
		}
		if opts.Page != nil || !interactive || current >= plan.TotalPages {
			return nil
		}
		next, ok, err := readMarkdownPageCommand(current, plan.TotalPages)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		current = next
	}
}

func renderAndSendMarkdownPage(session *markdownSession, page int, plan markdownPagePlan, ts term.Size, tmux bool) error {
	rendered, err := session.renderPage(page-1, plan.PageHeight)
	if err != nil {
		return err
	}
	return sendRenderedMarkdown(rendered, ts, tmux)
}

func markdownFontSize(value float64) float64 {
	if value <= 0 {
		return defaultMarkdownFontPt
	}
	return value
}

func readMarkdownPageCommand(current, total int) (int, bool, error) {
	prompt := fmt.Sprintf("-- Markdown page %d/%d -- SPACE+Enter next, number+Enter jump, q+Enter quit: ", current, total)
	line, err := term.ReadInteractiveLine(prompt)
	if err != nil {
		return 0, false, err
	}
	input := strings.TrimSpace(line)
	if input == "" || input == " " {
		return minInt(current+1, total), true, nil
	}
	if input == "q" || input == "Q" {
		return 0, false, nil
	}
	n, err := strconv.Atoi(input)
	if err != nil {
		return current, true, nil
	}
	return clampInt(n, 1, total), true, nil
}

func markdownShouldPaginate(bounds image.Rectangle, ts term.Size) bool {
	return bounds.Dy() > markdownPageHeight(ts)
}

func markdownPageHeight(ts term.Size) int {
	height := int(ts.PixelHeight)
	if height <= 0 {
		height = int(ts.Rows) * int(term.DefaultCellHeight)
	}
	if height <= 0 {
		height = 384
	}
	reservedRows := 2
	if ts.Rows > 0 && ts.PixelHeight > 0 {
		cellHeight := int(math.Max(1, float64(ts.PixelHeight)/float64(ts.Rows)))
		height -= reservedRows * cellHeight
	} else {
		height -= reservedRows * int(term.DefaultCellHeight)
	}
	if height < 120 {
		return 120
	}
	return height
}

func markdownTotalPages(totalHeight, pageHeight int) int {
	if totalHeight <= 0 || pageHeight <= 0 {
		return 1
	}
	return (totalHeight + pageHeight - 1) / pageHeight
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func markdownRenderWidth(maxPixelWidth uint32) int {
	if maxPixelWidth == 0 {
		return defaultMarkdownWidth
	}
	width := int(maxPixelWidth)
	if width < minMarkdownWidth {
		return minMarkdownWidth
	}
	if width > defaultMarkdownWidth {
		return defaultMarkdownWidth
	}
	return width
}

func markdownBaseDir(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Dir(path)
}

func markdownFonts() (md2png.Fonts, bool) {
	resolution := markdownResolvedFonts(defaultMarkdownFontPt)
	if resolution.native != nil {
		resolution.native.Close()
		return md2png.Fonts{}, false
	}
	return resolution.fonts, resolution.ok
}

func markdownResolvedFonts(fontSizePt float64) markdownFontResolution {
	fontSize := markdownFontSize(fontSizePt)
	home, _ := os.UserHomeDir()
	goos := runtime.GOOS
	discovery := discoverMarkdownFontCandidates(markdownFontSearchRoots(goos, home), markdownPreferredFontFamilies(goos))
	attempts := make([]markdownFontAttempt, 0, len(discovery.paths))
	for _, fontPath := range discovery.paths {
		nativeFonts, nativeErr := loadMarkdownNativeFonts(fontPath)
		if nativeErr == nil {
			return markdownFontResolution{native: nativeFonts, path: fontPath, ok: true}
		}
		attempts = append(attempts, markdownFontAttempt{path: fontPath, err: nativeErr})

		fonts, err := loadMarkdownFonts(fontPath, fontSize)
		if err == nil {
			if err := markdownFontsCanRender(fonts, fontSize); err == nil {
				return markdownFontResolution{fonts: fonts, path: fontPath, ok: true}
			} else {
				attempts = append(attempts, markdownFontAttempt{path: fontPath, err: err})
			}
		} else {
			attempts = append(attempts, markdownFontAttempt{path: fontPath, err: err})
		}
	}

	if goos == "darwin" {
		if fonts, err := loadMarkdownFonts(markdownMacFallbackFont, fontSize); err == nil && markdownFontsCanRender(fonts, fontSize) == nil {
			return markdownFontResolution{
				fonts:   fonts,
				path:    markdownMacFallbackFont,
				warning: markdownMissingFontWarning(goos, discovery.permissionDenied, markdownMacFallbackFont, attempts),
				ok:      true,
			}
		}
	}

	return markdownFontResolution{warning: markdownMissingFontWarning(goos, discovery.permissionDenied, "", attempts)}
}

func loadMarkdownFonts(path string, fontSizePt float64) (md2png.Fonts, error) {
	fonts, err := md2png.LoadFonts(md2png.FontConfig{
		RegularPath: path,
		BoldPath:    path,
		MonoPath:    path,
		SizeBase:    markdownFontSize(fontSizePt),
	})
	if err != nil {
		return md2png.Fonts{}, err
	}
	return fonts, nil
}

func markdownFontSearchRoots(goos, home string) []string {
	roots := make([]string, 0, 3)
	if home != "" {
		if goos == "darwin" {
			roots = append(roots, filepath.Join(home, "Library", "Fonts"))
		} else {
			roots = append(roots, filepath.Join(home, ".local", "share", "fonts"))
		}
	}
	if goos == "darwin" {
		roots = append(roots, "/Library/Fonts", "/System/Library/Fonts")
	} else {
		roots = append(roots, "/usr/share/fonts")
	}
	return dedupeStrings(roots)
}

func markdownPreferredFontFamilies(goos string) []string {
	_ = goos
	return []string{"pingfang", "notosanscjk"}
}

func discoverMarkdownFontCandidates(roots, preferredFamilies []string) markdownFontDiscovery {
	var (
		candidates       []markdownFontCandidate
		permissionDenied bool
	)

	for rootIndex, root := range roots {
		if root == "" {
			continue
		}
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errorsPermission(err) {
					permissionDenied = true
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || !isFontFile(path) {
				return nil
			}
			baseName := filepath.Base(path)
			familyRank, ok := markdownFamilyRank(baseName, preferredFamilies)
			if !ok {
				return nil
			}
			candidates = append(candidates, markdownFontCandidate{
				path:       path,
				rootIndex:  rootIndex,
				familyRank: familyRank,
				singleFont: !strings.EqualFold(filepath.Ext(path), ".ttc"),
				regular:    strings.Contains(strings.ToLower(baseName), "regular"),
				fileName:   strings.ToLower(baseName),
			})
			return nil
		})
		if walkErr != nil && errorsPermission(walkErr) {
			permissionDenied = true
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		left := candidates[i]
		right := candidates[j]
		if left.rootIndex != right.rootIndex {
			return left.rootIndex < right.rootIndex
		}
		if left.familyRank != right.familyRank {
			return left.familyRank < right.familyRank
		}
		if left.singleFont != right.singleFont {
			return left.singleFont
		}
		if left.regular != right.regular {
			return left.regular
		}
		if left.fileName != right.fileName {
			return left.fileName < right.fileName
		}
		return left.path < right.path
	})

	paths := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if _, ok := seen[candidate.path]; ok {
			continue
		}
		seen[candidate.path] = struct{}{}
		paths = append(paths, candidate.path)
	}
	return markdownFontDiscovery{paths: paths, permissionDenied: permissionDenied}
}

func markdownFamilyRank(fileName string, preferredFamilies []string) (int, bool) {
	normalizedName := normalizeFontName(fileName)
	for i, family := range preferredFamilies {
		if strings.Contains(normalizedName, normalizeFontName(family)) {
			return i, true
		}
	}
	return 0, false
}

func normalizeFontName(name string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func markdownFontsCanRender(fonts md2png.Fonts, fontSizePt float64) error {
	if !markdownFontsHaveChineseGlyphs(fonts) {
		return fmt.Errorf("selected font does not contain required Chinese glyphs")
	}
	_, err := safeRenderMarkdown([]byte("中文"), md2png.RenderOptions{
		Width:        minMarkdownWidth,
		Margin:       defaultMarkdownMargin,
		BaseFontSize: markdownFontSize(fontSizePt),
		Fonts:        fonts,
	})
	if err != nil {
		return err
	}
	return nil
}

func markdownFontsHaveChineseGlyphs(fonts md2png.Fonts) bool {
	if fonts.Regular == nil || fonts.Regular.Font == nil {
		return false
	}
	for _, r := range "中文银行卡号金额" {
		if fonts.Regular.Font.Index(r) == 0 {
			return false
		}
	}
	return true
}

func markdownMissingFontWarning(goos string, permissionDenied bool, fallbackPath string, attempts []markdownFontAttempt) string {
	var out strings.Builder
	out.WriteString("warning: ")
	if permissionDenied {
		out.WriteString("font discovery hit permission errors, so icat could not fully search for a suitable Chinese font")
	} else {
		out.WriteString("could not find a suitable Chinese font for Markdown rendering")
	}
	if detail := markdownAttemptSummary(attempts); detail != "" {
		out.WriteString("; ")
		out.WriteString(detail)
	}
	if fallbackPath != "" {
		out.WriteString("; using ")
		out.WriteString(fallbackPath)
		return out.String()
	}
	if goos == "darwin" {
		out.WriteString("; using the renderer default font")
		return out.String()
	}
	out.WriteString("; using the renderer default font. Install NotoSansCJK in ~/.local/share/fonts or a system font directory")
	return out.String()
}

func markdownAttemptSummary(attempts []markdownFontAttempt) string {
	if len(attempts) == 0 {
		return ""
	}
	first := attempts[0]
	message := first.err.Error()
	if strings.Contains(strings.ToLower(message), "bad ttf version") && strings.HasSuffix(strings.ToLower(first.path), ".ttc") {
		message = "found a matching TTC font but the current pure-Go renderer cannot load this collection format"
	}
	return fmt.Sprintf("found matching font %s, but it is incompatible: %s", first.path, message)
}

func appendMarkdownWarning(base, extra string) string {
	if base == "" {
		return extra
	}
	if extra == "" || extra == base {
		return base
	}
	return base + "\n" + extra
}

func isFontFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ttf", ".ttc", ".otf":
		return true
	default:
		return false
	}
}

func errorsPermission(err error) bool {
	return err != nil && (os.IsPermission(err) || strings.Contains(strings.ToLower(err.Error()), "operation not permitted"))
}

func dedupeStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		cleaned := filepath.Clean(value)
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

func newMarkdownSession(data []byte, baseDir string, maxPixelWidth uint32, fontSizePt float64) *markdownSession {
	return &markdownSession{
		data:       data,
		baseDir:    baseDir,
		width:      markdownRenderWidth(maxPixelWidth),
		fontSize:   markdownFontSize(fontSizePt),
		imageCache: make(map[string]image.Image),
	}
}

func (s *markdownSession) Close() {
	if !s.resolutionReady || s.resolution.native == nil {
		return
	}
	s.resolution.native.Close()
	s.resolution.native = nil
}

func (s *markdownSession) Warning() string {
	if !s.resolutionReady {
		return ""
	}
	return s.resolution.warning
}

func (s *markdownSession) ensureResolution() {
	if s.resolutionReady {
		return
	}
	s.resolution = markdownResolvedFonts(s.fontSize)
	s.resolutionReady = true
}

func (s *markdownSession) ensureNativeDocument() {
	if s.nativeDocReady {
		return
	}
	s.nativeDoc = parseMarkdownDocument(s.data)
	s.nativeDocReady = true
}

func (s *markdownSession) renderFull() (image.Image, error) {
	if s.renderedReady {
		return s.rendered, s.renderErr
	}
	s.ensureResolution()

	if s.resolution.native != nil {
		s.ensureNativeDocument()
		rendered, err := renderMarkdownNative(s.data, markdownNativeRenderOptions{
			Width:        s.width,
			Margin:       defaultMarkdownMargin,
			BaseFontSize: s.fontSize,
			BaseDir:      s.baseDir,
			Fonts:        s.resolution.native,
			Document:     s.nativeDoc,
			ImageCache:   s.imageCache,
		})
		if err != nil {
			s.renderErr = fmt.Errorf("failed to render Markdown: %w", err)
		} else {
			s.rendered = rendered
		}
		s.renderedReady = true
		return s.rendered, s.renderErr
	}

	opts := md2png.RenderOptions{
		Width:        s.width,
		Margin:       defaultMarkdownMargin,
		BaseFontSize: s.fontSize,
		BaseDir:      s.baseDir,
	}
	if s.resolution.ok {
		opts.Fonts = s.resolution.fonts
	}
	rendered, err := safeRenderMarkdown(s.data, opts)
	if err != nil && opts.Fonts != (md2png.Fonts{}) {
		s.resolution.warning = appendMarkdownWarning(s.resolution.warning, fmt.Sprintf("warning: Markdown font %s failed during rendering, falling back to the renderer default font", s.resolution.path))
		opts.Fonts = md2png.Fonts{}
		rendered, err = safeRenderMarkdown(s.data, opts)
	}
	if err != nil {
		s.renderErr = fmt.Errorf("failed to render Markdown: %w", err)
	} else {
		s.rendered = rendered
	}
	s.renderedReady = true
	return s.rendered, s.renderErr
}

func (s *markdownSession) measurePages(pageHeight int) (markdownPagePlan, error) {
	if s.pagePlanReady && s.pageHeight == pageHeight {
		return s.pagePlan, nil
	}
	s.ensureResolution()

	height := 0
	if s.resolution.native != nil {
		s.ensureNativeDocument()
		measured, err := renderMarkdownNative(s.data, markdownNativeRenderOptions{
			Width:        s.width,
			Margin:       defaultMarkdownMargin,
			BaseFontSize: s.fontSize,
			BaseDir:      s.baseDir,
			Fonts:        s.resolution.native,
			Document:     s.nativeDoc,
			ImageCache:   s.imageCache,
			MeasureOnly:  true,
		})
		if err != nil {
			return markdownPagePlan{}, fmt.Errorf("failed to measure Markdown: %w", err)
		}
		height = measured.Bounds().Dy()
	} else {
		rendered, err := s.renderFull()
		if err != nil {
			return markdownPagePlan{}, err
		}
		height = rendered.Bounds().Dy()
	}

	s.pagePlan = markdownPagePlan{
		TotalHeight: height,
		PageHeight:  pageHeight,
		TotalPages:  markdownTotalPages(height, pageHeight),
	}
	s.pageHeight = pageHeight
	s.pagePlanReady = true
	return s.pagePlan, nil
}

func (s *markdownSession) renderPage(pageIndex int, pageHeight int) (image.Image, error) {
	s.ensureResolution()
	if s.resolution.native != nil {
		s.ensureNativeDocument()
		start := pageIndex * pageHeight
		end := start + pageHeight
		rendered, err := renderMarkdownNative(s.data, markdownNativeRenderOptions{
			Width:        s.width,
			Margin:       defaultMarkdownMargin,
			BaseFontSize: s.fontSize,
			BaseDir:      s.baseDir,
			Fonts:        s.resolution.native,
			Document:     s.nativeDoc,
			ImageCache:   s.imageCache,
			PageStart:    start,
			PageEnd:      end,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to render Markdown page: %w", err)
		}
		return rendered, nil
	}

	rendered, err := s.renderFull()
	if err != nil {
		return nil, err
	}
	return subImage(rendered, markdownPageRect(rendered.Bounds(), pageIndex, pageHeight)), nil
}

func markdownPageRect(bounds image.Rectangle, pageIndex int, pageHeight int) image.Rectangle {
	if bounds.Empty() || pageHeight <= 0 {
		return bounds
	}
	if pageIndex < 0 {
		pageIndex = 0
	}
	top := bounds.Min.Y + pageIndex*pageHeight
	if top >= bounds.Max.Y {
		top = max(bounds.Max.Y-1, bounds.Min.Y)
	}
	bottom := minInt(top+pageHeight, bounds.Max.Y)
	if bottom <= top {
		bottom = minInt(top+1, bounds.Max.Y)
	}
	return image.Rect(bounds.Min.X, top, bounds.Max.X, bottom)
}

func sendRenderedMarkdown(img image.Image, ts term.Size, tmux bool) error {
	for _, rect := range markdownChunkRects(img.Bounds()) {
		chunk := subImage(img, rect)
		pngData, err := imgutil.EncodePNG(chunk)
		if err != nil {
			return fmt.Errorf("failed to encode rendered Markdown: %w", err)
		}
		prepared, err := prepareImage(pngData, ts.PixelWidth)
		if err != nil {
			return err
		}
		if err := kitty.SendStaticImage(prepared.pngData, prepared.width, prepared.height, ts, tmux); err != nil {
			return err
		}
	}
	return nil
}

func markdownChunkRects(bounds image.Rectangle) []image.Rectangle {
	if bounds.Empty() {
		return nil
	}
	maxHeight := markdownChunkMaxHeight(bounds.Dx())
	if bounds.Dy() <= maxHeight {
		return []image.Rectangle{bounds}
	}
	rects := make([]image.Rectangle, 0, (bounds.Dy()+maxHeight-1)/maxHeight)
	for top := bounds.Min.Y; top < bounds.Max.Y; top += maxHeight {
		bottom := minInt(top+maxHeight, bounds.Max.Y)
		rects = append(rects, image.Rect(bounds.Min.X, top, bounds.Max.X, bottom))
	}
	return rects
}

func markdownChunkMaxHeight(width int) int {
	if width <= 0 {
		return 1
	}
	byPixels := imgutil.MaxPixels / width
	byBytes := imgutil.MaxRGBABytes / 4 / width
	maxHeight := minInt(byPixels, byBytes)
	if maxHeight <= 0 {
		return 1
	}
	if maxHeight > markdownChunkHeight {
		return markdownChunkHeight
	}
	return maxHeight
}

func subImage(img image.Image, rect image.Rectangle) image.Image {
	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	if src, ok := img.(subImager); ok {
		return src.SubImage(rect)
	}
	dst := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			dst.Set(x-rect.Min.X, y-rect.Min.Y, img.At(x, y))
		}
	}
	return dst
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
