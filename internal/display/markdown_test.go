package display

import (
	"errors"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lucifer9/icat-go/internal/imgutil"
	"github.com/lucifer9/icat-go/internal/term"
)

func TestMarkdownRenderWidth(t *testing.T) {
	tests := []struct {
		name  string
		input uint32
		want  int
	}{
		{name: "zero falls back to default", input: 0, want: defaultMarkdownWidth},
		{name: "small width clamps up", input: 320, want: minMarkdownWidth},
		{name: "middle width preserved", input: 800, want: 800},
		{name: "wide width clamps down", input: 1600, want: defaultMarkdownWidth},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := markdownRenderWidth(tc.input); got != tc.want {
				t.Fatalf("markdownRenderWidth(%d) = %d, want %d", tc.input, got, tc.want)
			}
		})
	}
}

func TestRenderMarkdownProducesImage(t *testing.T) {
	img, err := renderMarkdown([]byte("# Hello\n\n- one\n- two\n\n```go\nfmt.Println(\"hi\")\n```\n"), t.TempDir(), 800)
	if err != nil {
		t.Fatalf("renderMarkdown failed: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 800 {
		t.Fatalf("unexpected image width: %d", bounds.Dx())
	}
	if bounds.Dy() <= 0 {
		t.Fatalf("unexpected image height: %d", bounds.Dy())
	}
	encoded, err := imgutil.EncodePNG(img)
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	if !imgutil.IsPNG(encoded) {
		t.Fatal("expected rendered markdown to encode as PNG")
	}
}

func TestRenderMarkdownProducesImageWithChineseText(t *testing.T) {
	img, err := renderMarkdown([]byte("# 中文\n\n| 银行 | 金额 |\n| --- | --- |\n| 建行 | 3381.96 |\n"), t.TempDir(), 800)
	if err != nil {
		t.Fatalf("renderMarkdown failed: %v", err)
	}
	if bounds := img.Bounds(); bounds.Dx() != 800 || bounds.Dy() <= 0 {
		t.Fatalf("unexpected image bounds: %v", bounds)
	}
}

func TestRenderMarkdownWithFontSizeAffectsLayout(t *testing.T) {
	data := []byte("# Title\n\nParagraph text that wraps enough to make font size visible in layout.\n\n- one\n- two\n")
	defaultImg, err := renderMarkdown(data, t.TempDir(), 800)
	if err != nil {
		t.Fatalf("renderMarkdown default failed: %v", err)
	}
	largeImg, err := renderMarkdownWithFontSize(data, t.TempDir(), 800, 24)
	if err != nil {
		t.Fatalf("renderMarkdown large failed: %v", err)
	}
	if largeImg.Bounds().Dy() <= defaultImg.Bounds().Dy() {
		t.Fatalf("expected larger font to increase height, got default=%d large=%d", defaultImg.Bounds().Dy(), largeImg.Bounds().Dy())
	}
}

func TestMarkdownChunkRectsSplitOversizedImage(t *testing.T) {
	bounds := image.Rect(0, 0, 1024, markdownChunkMaxHeight(1024)*2+17)
	rects := markdownChunkRects(bounds)
	if len(rects) < 2 {
		t.Fatalf("expected large Markdown image to be split, got %d chunk(s)", len(rects))
	}
	for _, rect := range rects {
		if !imgutil.CheckLimits(uint32(rect.Dx()), uint32(rect.Dy())) {
			t.Fatalf("chunk exceeds image limits: %v", rect)
		}
	}
	if rects[0].Min.Y != bounds.Min.Y || rects[len(rects)-1].Max.Y != bounds.Max.Y {
		t.Fatalf("chunks do not cover original bounds: %v", rects)
	}
}

func TestMarkdownPaginationHelpers(t *testing.T) {
	ts := term.Size{PixelWidth: 800, PixelHeight: 600, Cols: 100, Rows: 30}
	height := markdownPageHeight(ts)
	if height >= 600 || height <= 0 {
		t.Fatalf("unexpected page height: %d", height)
	}
	if got := markdownTotalPages(height*2+1, height); got != 3 {
		t.Fatalf("unexpected total pages: %d", got)
	}
	if !markdownShouldPaginate(image.Rect(0, 0, 800, height+1), ts) {
		t.Fatal("expected tall Markdown to paginate")
	}
	if markdownShouldPaginate(image.Rect(0, 0, 800, height), ts) {
		t.Fatal("did not expect exact-page Markdown to paginate")
	}
}

func TestSubImageKeepsChunkDimensions(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 200))
	chunk := subImage(img, image.Rect(0, 50, 100, 120))
	if chunk.Bounds().Dx() != 100 || chunk.Bounds().Dy() != 70 {
		t.Fatalf("unexpected chunk bounds: %v", chunk.Bounds())
	}
}

func TestMarkdownPageRectClampsWithinBounds(t *testing.T) {
	bounds := image.Rect(0, 0, 100, 250)
	if got := markdownPageRect(bounds, 0, 100); got != image.Rect(0, 0, 100, 100) {
		t.Fatalf("unexpected first page rect: %v", got)
	}
	if got := markdownPageRect(bounds, 2, 100); got != image.Rect(0, 200, 100, 250) {
		t.Fatalf("unexpected last partial page rect: %v", got)
	}
	if got := markdownPageRect(bounds, 99, 100); got != image.Rect(0, 249, 100, 250) {
		t.Fatalf("unexpected clamped page rect: %v", got)
	}
}

func TestMarkdownSessionMeasurePagesUsesRenderedHeight(t *testing.T) {
	session := newMarkdownSession([]byte("# Title\n\nparagraph\n"), "", 800, 0)
	defer session.Close()

	rendered, err := session.renderFull()
	if err != nil {
		t.Fatalf("renderFull failed: %v", err)
	}
	plan, err := session.measurePages(120)
	if err != nil {
		t.Fatalf("measurePages failed: %v", err)
	}
	if plan.TotalHeight != rendered.Bounds().Dy() {
		t.Fatalf("unexpected total height: got %d want %d", plan.TotalHeight, rendered.Bounds().Dy())
	}
	if plan.TotalPages != markdownTotalPages(rendered.Bounds().Dy(), 120) {
		t.Fatalf("unexpected page count: %d", plan.TotalPages)
	}
}

func TestMarkdownSessionRenderPageUsesMeasuredPageHeight(t *testing.T) {
	data := []byte(strings.Repeat("paragraph line that wraps onto the page width\n\n", 80))
	session := newMarkdownSession(data, "", 800, 0)
	defer session.Close()

	plan, err := session.measurePages(120)
	if err != nil {
		t.Fatalf("measurePages failed: %v", err)
	}
	if plan.TotalPages < 2 {
		t.Fatalf("expected multiple pages, got %d", plan.TotalPages)
	}

	page, err := session.renderPage(1, plan.PageHeight)
	if err != nil {
		t.Fatalf("renderPage failed: %v", err)
	}
	if got := page.Bounds().Dy(); got != plan.PageHeight {
		t.Fatalf("unexpected page height: got %d want %d", got, plan.PageHeight)
	}
}

func TestRenderMarkdownUsesBaseDirForImages(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "inline.png")
	if err := os.WriteFile(imgPath, makePNG(t, 32, 24), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	img, err := renderMarkdown([]byte("![alt](inline.png)\n"), dir, 800)
	if err != nil {
		t.Fatalf("renderMarkdown failed: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 800 {
		t.Fatalf("unexpected image width: %d", bounds.Dx())
	}
	if bounds.Dy() <= 0 {
		t.Fatalf("unexpected image height: %d", bounds.Dy())
	}
}

func TestParseMarkdownDocumentProducesAST(t *testing.T) {
	doc := parseMarkdownDocument([]byte("# Title\n\nbody\n"))
	if doc == nil {
		t.Fatal("expected parsed document")
	}
	if doc.FirstChild() == nil {
		t.Fatal("expected document children")
	}
}

func TestMarkdownBaseDir(t *testing.T) {
	if got := markdownBaseDir(""); got != "" {
		t.Fatalf("unexpected empty base dir: %q", got)
	}
	path := filepath.Join("docs", "README.md")
	if got := markdownBaseDir(path); got != "docs" {
		t.Fatalf("markdownBaseDir(%q) = %q, want %q", path, got, "docs")
	}
}

func TestMarkdownFontSizeDefaultAndOverride(t *testing.T) {
	if got := markdownFontSize(0); got != defaultMarkdownFontPt {
		t.Fatalf("unexpected default Markdown font size: %v", got)
	}
	if got := markdownFontSize(20.5); got != 20.5 {
		t.Fatalf("unexpected override Markdown font size: %v", got)
	}
}

func TestMarkdownFontSearchRootsPrioritizeUserFonts(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "alice")
	macRoots := markdownFontSearchRoots("darwin", home)
	if len(macRoots) < 3 {
		t.Fatalf("unexpected darwin roots: %v", macRoots)
	}
	if want := filepath.Join(home, "Library", "Fonts"); macRoots[0] != want {
		t.Fatalf("expected user font root first, got %q want %q", macRoots[0], want)
	}
	if macRoots[1] != "/Library/Fonts" || macRoots[2] != "/System/Library/Fonts" {
		t.Fatalf("unexpected darwin system roots: %v", macRoots)
	}

	linuxRoots := markdownFontSearchRoots("linux", home)
	if len(linuxRoots) != 2 {
		t.Fatalf("unexpected linux roots: %v", linuxRoots)
	}
	if want := filepath.Join(home, ".local", "share", "fonts"); linuxRoots[0] != want {
		t.Fatalf("expected user font root first, got %q want %q", linuxRoots[0], want)
	}
	if !reflect.DeepEqual(linuxRoots, []string{filepath.Join(home, ".local", "share", "fonts"), "/usr/share/fonts"}) {
		t.Fatalf("unexpected linux roots: %v", linuxRoots)
	}
}

func TestDiscoverMarkdownFontCandidatesOrdering(t *testing.T) {
	userRoot := t.TempDir()
	systemRoot := t.TempDir()
	paths := []string{
		filepath.Join(userRoot, "Noto Sans CJK Bold.otf"),
		filepath.Join(userRoot, "NotoSansCJK-Regular.otf"),
		filepath.Join(systemRoot, "PingFangSC-Regular.otf"),
		filepath.Join(systemRoot, "NotoSansCJK-Regular.otf"),
	}
	for _, path := range paths {
		writeEmptyFile(t, path)
	}

	discovery := discoverMarkdownFontCandidates([]string{userRoot, systemRoot}, []string{"pingfang", "notosanscjk"})
	if discovery.permissionDenied {
		t.Fatal("unexpected permission denied")
	}
	want := []string{
		filepath.Join(userRoot, "NotoSansCJK-Regular.otf"),
		filepath.Join(userRoot, "Noto Sans CJK Bold.otf"),
		filepath.Join(systemRoot, "PingFangSC-Regular.otf"),
		filepath.Join(systemRoot, "NotoSansCJK-Regular.otf"),
	}
	if !reflect.DeepEqual(discovery.paths, want) {
		t.Fatalf("unexpected font candidate order:\n got %v\nwant %v", discovery.paths, want)
	}
}

func TestDiscoverMarkdownFontCandidatesPrefersPingFangWithinRoot(t *testing.T) {
	root := t.TempDir()
	paths := []string{
		filepath.Join(root, "NotoSansCJK-Regular.otf"),
		filepath.Join(root, "PingFangSC-Bold.otf"),
		filepath.Join(root, "PingFangSC-Regular.otf"),
	}
	for _, path := range paths {
		writeEmptyFile(t, path)
	}

	discovery := discoverMarkdownFontCandidates([]string{root}, []string{"pingfang", "notosanscjk"})
	want := []string{
		filepath.Join(root, "PingFangSC-Regular.otf"),
		filepath.Join(root, "PingFangSC-Bold.otf"),
		filepath.Join(root, "NotoSansCJK-Regular.otf"),
	}
	if !reflect.DeepEqual(discovery.paths, want) {
		t.Fatalf("unexpected font candidate order:\n got %v\nwant %v", discovery.paths, want)
	}
}

func TestMarkdownFamilyRankNormalizesFontNames(t *testing.T) {
	if got, ok := markdownFamilyRank("Noto Sans CJK Regular.otf", []string{"pingfang", "notosanscjk"}); !ok || got != 1 {
		t.Fatalf("unexpected Noto Sans CJK rank: %d ok=%v", got, ok)
	}
	if got, ok := markdownFamilyRank("PingFang SC Regular.ttc", []string{"pingfang", "notosanscjk"}); !ok || got != 0 {
		t.Fatalf("unexpected PingFang rank: %d ok=%v", got, ok)
	}
}

func TestMarkdownNativeFaceScoringPrefersSCRegularThenTCThin(t *testing.T) {
	choices := []markdownNativeFaceChoice{
		{name: "Noto Sans CJK TC Thin", region: markdownNativeFaceRegionScore("Noto Sans CJK TC Thin"), weight: markdownNativeFaceWeightScore("Noto Sans CJK TC Thin"), index: 0},
		{name: "Noto Sans CJK SC Thin", region: markdownNativeFaceRegionScore("Noto Sans CJK SC Thin"), weight: markdownNativeFaceWeightScore("Noto Sans CJK SC Thin"), index: 1},
		{name: "Noto Sans CJK SC", region: markdownNativeFaceRegionScore("Noto Sans CJK SC"), weight: markdownNativeFaceWeightScore("Noto Sans CJK SC"), index: 2},
	}
	best := choices[0]
	for _, choice := range choices[1:] {
		if markdownNativeFaceLess(choice, best, markdownNativeVariantRegular) {
			best = choice
		}
	}
	if best.name != "Noto Sans CJK SC" {
		t.Fatalf("unexpected best face: %q", best.name)
	}

	if !markdownNativeFaceLess(markdownNativeFaceChoice{name: "Noto Sans CJK TC Thin", region: markdownNativeFaceRegionScore("Noto Sans CJK TC Thin"), weight: markdownNativeFaceWeightScore("Noto Sans CJK TC Thin")}, markdownNativeFaceChoice{name: "Noto Sans CJK JP Thin", region: markdownNativeFaceRegionScore("Noto Sans CJK JP Thin"), weight: markdownNativeFaceWeightScore("Noto Sans CJK JP Thin")}, markdownNativeVariantRegular) {
		t.Fatal("expected TC Thin to be acceptable before JP Thin")
	}
}

func TestMarkdownNativeVariantPenaltyPrefersExplicitVariant(t *testing.T) {
	italic := markdownNativeFaceChoice{name: "Noto Sans CJK SC Italic", region: markdownNativeFaceRegionScore("Noto Sans CJK SC Italic"), weight: markdownNativeFaceWeightScore("Noto Sans CJK SC Italic"), italic: true}
	regular := markdownNativeFaceChoice{name: "Noto Sans CJK SC", region: markdownNativeFaceRegionScore("Noto Sans CJK SC"), weight: markdownNativeFaceWeightScore("Noto Sans CJK SC")}
	if !markdownNativeFaceLess(italic, regular, markdownNativeVariantItalic) {
		t.Fatal("expected explicit italic face to win for italic variant")
	}

	boldItalic := markdownNativeFaceChoice{name: "Noto Sans CJK SC Bold Italic", region: markdownNativeFaceRegionScore("Noto Sans CJK SC Bold Italic"), weight: markdownNativeFaceWeightScore("Noto Sans CJK SC Bold Italic"), italic: true, bold: true}
	bold := markdownNativeFaceChoice{name: "Noto Sans CJK SC Bold", region: markdownNativeFaceRegionScore("Noto Sans CJK SC Bold"), weight: markdownNativeFaceWeightScore("Noto Sans CJK SC Bold"), bold: true}
	if !markdownNativeFaceLess(boldItalic, bold, markdownNativeVariantBoldItalic) {
		t.Fatal("expected bold italic face to win for bold italic variant")
	}
}

func TestMarkdownNativePathVariantScore(t *testing.T) {
	variant, score := markdownNativePathVariantScore("NotoSansCJK-BoldItalic.otf")
	if variant != markdownNativeVariantBoldItalic {
		t.Fatalf("unexpected variant: %v", variant)
	}
	if score != 3 {
		t.Fatalf("unexpected score: %d", score)
	}

	variant, score = markdownNativePathVariantScore("NotoSansCJK-Regular.otf")
	if variant != markdownNativeVariantRegular || score != 0 {
		t.Fatalf("unexpected regular score: variant=%v score=%d", variant, score)
	}
}

func TestMarkdownNativeFamilyKeyStripsVariantTokens(t *testing.T) {
	if got := markdownNativeFamilyKey("NotoSansCJK-BoldItalic.otf"); got != markdownNativeFamilyKey("NotoSansCJK-Regular.otf") {
		t.Fatalf("expected family keys to match, got %q", got)
	}
}

func TestMarkdownMissingFontWarningMentionsPermissionAndInstall(t *testing.T) {
	warning := markdownMissingFontWarning("linux", true, "", nil)
	if !strings.Contains(warning, "permission") || !strings.Contains(warning, "NotoSansCJK") {
		t.Fatalf("unexpected warning: %q", warning)
	}
}

func TestMarkdownMissingFontWarningMentionsIncompatibleFont(t *testing.T) {
	warning := markdownMissingFontWarning("darwin", false, "", []markdownFontAttempt{{
		path: filepath.Join("fonts", "NotoSansCJK.ttc"),
		err:  errors.New("freetype: invalid TrueType format: bad TTF version"),
	}})
	if !strings.Contains(warning, "found matching font") || !strings.Contains(warning, "cannot load this collection format") {
		t.Fatalf("unexpected warning: %q", warning)
	}
}

func TestRenderMarkdownTightListRendersItemText(t *testing.T) {
	tmp := t.TempDir()
	one, err := renderMarkdown([]byte("- one\n"), tmp, 800)
	if err != nil {
		t.Fatalf("renderMarkdown single failed: %v", err)
	}
	three, err := renderMarkdown([]byte("- one\n- two\n- three\n"), tmp, 800)
	if err != nil {
		t.Fatalf("renderMarkdown triple failed: %v", err)
	}
	delta := three.Bounds().Dy() - one.Bounds().Dy()
	if delta < 20 {
		t.Fatalf("expected tight-list items to add vertical space; one=%d three=%d (delta=%d)",
			one.Bounds().Dy(), three.Bounds().Dy(), delta)
	}
}

func TestErrorsPermission(t *testing.T) {
	if !errorsPermission(&fs.PathError{Op: "open", Path: "fonts", Err: fs.ErrPermission}) {
		t.Fatal("expected fs.ErrPermission to be treated as permission error")
	}
	if !errorsPermission(errors.New("operation not permitted")) {
		t.Fatal("expected operation not permitted to be treated as permission error")
	}
}

func TestMarkdownFontsCanRenderChineseText(t *testing.T) {
	resolution := markdownResolvedFonts(defaultMarkdownFontPt)
	if !resolution.ok {
		t.Skip("no compatible CJK Markdown font on this system")
	}
	if resolution.native != nil {
		defer resolution.native.Close()
		if !markdownNativeFontsHaveChineseGlyphs(resolution.native) {
			t.Fatal("expected selected native Markdown fonts to include Chinese glyphs")
		}
		return
	}
	if !markdownFontsHaveChineseGlyphs(resolution.fonts) {
		t.Fatal("expected selected Markdown fonts to include Chinese glyphs")
	}
	if err := markdownFontsCanRender(resolution.fonts, defaultMarkdownFontPt); err != nil {
		t.Fatalf("expected selected Markdown fonts to render Chinese text: %v", err)
	}
}

func writeEmptyFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) failed: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("WriteFile(%q) failed: %v", path, err)
	}
}
