package display

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arran4/md2png"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extensionAST "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/lucifer9/icat-go/internal/imgutil"
)

type markdownNativeRenderOptions struct {
	Width        int
	Margin       int
	BaseFontSize float64
	BaseDir      string
	Theme        md2png.Theme
	Fonts        *markdownNativeFonts
	Document     ast.Node
	ImageCache   map[string]image.Image
	PageStart    int
	PageEnd      int
	MeasureOnly  bool
}

type markdownNativeFonts struct {
	Regular    *markdownNativeFont
	Bold       *markdownNativeFont
	Italic     *markdownNativeFont
	BoldItalic *markdownNativeFont
	Mono       *markdownNativeFont
}

type markdownNativeFont struct {
	name  string
	font  *opentype.Font
	faces map[uint64]font.Face
}

type markdownNativeCanvas struct {
	img         *image.RGBA
	width       int
	margin      int
	cursorY     int
	pageStart   int
	pageEnd     int
	measureOnly bool
	baseSize    float64
	lineGap     int
	theme       md2png.Theme
	fonts       *markdownNativeFonts
	baseDir     string
	imageCache  map[string]image.Image
}

type markdownNativeFontRole uint8

const (
	markdownNativeRegular markdownNativeFontRole = iota
	markdownNativeBold
	markdownNativeItalic
	markdownNativeBoldItalic
	markdownNativeMono
)

type markdownNativeFontVariant uint8

const (
	markdownNativeVariantRegular markdownNativeFontVariant = iota
	markdownNativeVariantBold
	markdownNativeVariantItalic
	markdownNativeVariantBoldItalic
	markdownNativeVariantMono
)

type markdownNativeToken struct {
	text      string
	role      markdownNativeFontRole
	size      float64
	color     color.Color
	underline bool
	newline   bool
	image     image.Image
	center    bool
}

type markdownNativeSegment struct {
	token   markdownNativeToken
	face    font.Face
	width   int
	ascent  int
	descent int
}

type markdownNativeLineMetric struct {
	baseline int
	height   int
}

type markdownNativeFaceChoice struct {
	font   *opentype.Font
	name   string
	region int
	weight int
	italic bool
	bold   bool
	mono   bool
	index  int
}

type markdownNativeFontPathChoice struct {
	path   string
	name   string
	score  int
	italic bool
	bold   bool
	mono   bool
}

func renderMarkdownNative(data []byte, opts markdownNativeRenderOptions) (image.Image, error) {
	if opts.Width <= 0 {
		opts.Width = defaultMarkdownWidth
	}
	if opts.Margin <= 0 {
		opts.Margin = defaultMarkdownMargin
	}
	if opts.BaseFontSize <= 0 {
		opts.BaseFontSize = defaultMarkdownFontPt
	}
	if opts.Theme == (md2png.Theme{}) {
		opts.Theme = md2png.LightTheme
	}
	if opts.Fonts == nil || opts.Fonts.Regular == nil {
		return nil, fmt.Errorf("missing native Markdown fonts")
	}

	c := newMarkdownNativeCanvas(opts)
	doc := opts.Document
	if doc == nil {
		doc = parseMarkdownDocument(data)
	}
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		c.renderBlock(node, data, 0)
	}
	used := c.cursorY + opts.Margin
	if opts.MeasureOnly {
		return image.NewRGBA(image.Rect(0, 0, opts.Width, used)), nil
	}
	if used < opts.Margin+50 {
		used = opts.Margin + 50
	}
	if opts.PageEnd > opts.PageStart {
		used = opts.PageEnd - opts.PageStart
		used = max(used, 1)
	}
	img := image.NewRGBA(image.Rect(0, 0, opts.Width, used))
	draw.Draw(img, img.Bounds(), c.img, image.Point{}, draw.Src)
	return img, nil
}

func parseMarkdownDocument(data []byte) ast.Node {
	parser := goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
	return parser.Parser().Parse(text.NewReader(data))
}

func newMarkdownNativeCanvas(opts markdownNativeRenderOptions) *markdownNativeCanvas {
	pageStart := opts.PageStart
	pageEnd := opts.PageEnd
	if pageEnd <= pageStart {
		pageStart = 0
		pageEnd = 0
	}
	initialHeight := 4096
	if pageEnd > pageStart {
		initialHeight = pageEnd - pageStart
	}
	img := image.NewRGBA(image.Rect(0, 0, opts.Width, initialHeight))
	if !opts.MeasureOnly {
		draw.Draw(img, img.Bounds(), image.NewUniform(opts.Theme.BG), image.Point{}, draw.Src)
	}
	imageCache := opts.ImageCache
	if imageCache == nil {
		imageCache = make(map[string]image.Image)
	}
	return &markdownNativeCanvas{
		img:         img,
		width:       opts.Width,
		margin:      opts.Margin,
		cursorY:     opts.Margin,
		pageStart:   pageStart,
		pageEnd:     pageEnd,
		measureOnly: opts.MeasureOnly,
		baseSize:    opts.BaseFontSize,
		lineGap:     4,
		theme:       opts.Theme,
		fonts:       opts.Fonts,
		baseDir:     opts.BaseDir,
		imageCache:  imageCache,
	}
}

func (c *markdownNativeCanvas) ensureHeight(required int) {
	if c.measureOnly {
		return
	}
	if required <= c.img.Bounds().Dy() {
		return
	}
	newHeight := c.img.Bounds().Dy()
	if newHeight <= 0 {
		newHeight = 4096
	}
	for newHeight < required {
		newHeight *= 2
	}
	resized := image.NewRGBA(image.Rect(0, 0, c.width, newHeight))
	draw.Draw(resized, resized.Bounds(), image.NewUniform(c.theme.BG), image.Point{}, draw.Src)
	draw.Draw(resized, c.img.Bounds(), c.img, c.img.Bounds().Min, draw.Src)
	c.img = resized
}

func (c *markdownNativeCanvas) pageActive() bool {
	return c.pageEnd > c.pageStart
}

func (c *markdownNativeCanvas) visibleY(y int) int {
	if !c.pageActive() {
		return y
	}
	return y - c.pageStart
}

func (c *markdownNativeCanvas) intersectsPage(top, bottom int) bool {
	if c.measureOnly {
		return false
	}
	if !c.pageActive() {
		return true
	}
	return bottom > c.pageStart && top < c.pageEnd
}

func (c *markdownNativeCanvas) clipRect(rect image.Rectangle) (image.Rectangle, bool) {
	if c.measureOnly {
		return image.Rectangle{}, false
	}
	if !c.pageActive() {
		return rect, !rect.Empty()
	}
	top := max(rect.Min.Y, c.pageStart)
	bottom := min(rect.Max.Y, c.pageEnd)
	if bottom <= top {
		return image.Rectangle{}, false
	}
	clipped := image.Rect(rect.Min.X, c.visibleY(top), rect.Max.X, c.visibleY(bottom))
	return clipped, !clipped.Empty()
}

func (f *markdownNativeFonts) Close() {
	if f == nil {
		return
	}
	seen := map[*markdownNativeFont]struct{}{}
	for _, font := range []*markdownNativeFont{f.Regular, f.Bold, f.Italic, f.BoldItalic, f.Mono} {
		if font == nil {
			continue
		}
		if _, ok := seen[font]; ok {
			continue
		}
		seen[font] = struct{}{}
		font.Close()
	}
}

func (f *markdownNativeFont) Close() {
	if f == nil {
		return
	}
	for _, face := range f.faces {
		_ = face.Close()
	}
	clear(f.faces)
}

func (f *markdownNativeFont) Face(size float64) (font.Face, error) {
	if f == nil || f.font == nil {
		return nil, fmt.Errorf("missing native font")
	}
	if f.faces == nil {
		f.faces = make(map[uint64]font.Face)
	}
	key := math.Float64bits(size)
	if face, ok := f.faces[key]; ok {
		return face, nil
	}
	face, err := opentype.NewFace(f.font, &opentype.FaceOptions{Size: size, DPI: 96, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	f.faces[key] = face
	return face, nil
}

func (f *markdownNativeFont) HasGlyph(r rune) bool {
	if f == nil || f.font == nil {
		return false
	}
	var buf sfnt.Buffer
	index, err := f.font.GlyphIndex(&buf, r)
	return err == nil && index != 0
}

func loadMarkdownNativeFonts(path string) (*markdownNativeFonts, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fonts, err := loadMarkdownNativeFontSet(path, data)
	if err != nil {
		return nil, err
	}
	if !markdownNativeFontsHaveChineseGlyphs(fonts) {
		fonts.Close()
		return nil, fmt.Errorf("selected native font does not contain required Chinese glyphs")
	}
	return fonts, nil
}

func loadMarkdownNativeFontSet(path string, data []byte) (*markdownNativeFonts, error) {
	if strings.EqualFold(filepath.Ext(path), ".ttc") {
		return loadMarkdownNativeFontCollection(data)
	}
	return loadMarkdownNativeFontFamily(path)
}

func loadMarkdownNativeFontFamily(path string) (*markdownNativeFonts, error) {
	root := filepath.Dir(path)
	familyKey := markdownNativeFamilyKey(filepath.Base(path))
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	choices := make(map[markdownNativeFontVariant]markdownNativeFontPathChoice)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !isFontFile(name) {
			continue
		}
		if markdownNativeFamilyKey(name) != familyKey {
			continue
		}
		fullPath := filepath.Join(root, name)
		variant, score := markdownNativePathVariantScore(name)
		choice := markdownNativeFontPathChoice{path: fullPath, score: score, name: name}
		if best, ok := choices[variant]; !ok || markdownNativePathChoiceLess(choice, best) {
			choices[variant] = choice
		}
	}
	regularPath, ok := choicePath(choices, markdownNativeVariantRegular)
	if !ok {
		regularPath = path
	}
	regular, err := loadMarkdownNativeSingleFont(regularPath)
	if err != nil {
		return nil, err
	}
	fonts := &markdownNativeFonts{Regular: regular, Bold: regular, Italic: regular, BoldItalic: regular, Mono: regular}
	if boldPath, ok := choicePath(choices, markdownNativeVariantBold); ok {
		if bold, err := loadMarkdownNativeSingleFont(boldPath); err == nil {
			fonts.Bold = bold
		}
	}
	if italicPath, ok := choicePath(choices, markdownNativeVariantItalic); ok {
		if italic, err := loadMarkdownNativeSingleFont(italicPath); err == nil {
			fonts.Italic = italic
		}
	}
	if boldItalicPath, ok := choicePath(choices, markdownNativeVariantBoldItalic); ok {
		if boldItalic, err := loadMarkdownNativeSingleFont(boldItalicPath); err == nil {
			fonts.BoldItalic = boldItalic
		}
	}
	if monoPath, ok := choicePath(choices, markdownNativeVariantMono); ok {
		if mono, err := loadMarkdownNativeSingleFont(monoPath); err == nil {
			fonts.Mono = mono
		}
	}
	if fonts.BoldItalic == fonts.Regular {
		if fonts.Bold != nil && fonts.Italic != nil && fonts.Bold != fonts.Regular && fonts.Italic != fonts.Regular {
			fonts.BoldItalic = fonts.Bold
		} else if fonts.Bold != nil && fonts.Bold != fonts.Regular {
			fonts.BoldItalic = fonts.Bold
		} else if fonts.Italic != nil && fonts.Italic != fonts.Regular {
			fonts.BoldItalic = fonts.Italic
		}
	}
	if fonts.Italic == fonts.Regular && fonts.BoldItalic != nil && fonts.BoldItalic != fonts.Regular {
		fonts.Italic = fonts.BoldItalic
	}
	return fonts, nil
}

func loadMarkdownNativeSingleFont(path string) (*markdownNativeFont, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := opentype.Parse(data)
	if err != nil {
		return nil, err
	}
	return &markdownNativeFont{name: filepath.Base(path), font: f}, nil
}

func markdownNativeFamilyKey(fileName string) string {
	name := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	normalized := normalizeFontName(name)
	for _, token := range []string{
		"bolditalic", "boldoblique", "semibolditalic", "demibolditalic", "blackitalic", "heavyitalic",
		"regular", "italic", "oblique", "bold", "semibold", "demibold", "medium", "light", "thin", "black", "heavy", "book",
	} {
		normalized = strings.ReplaceAll(normalized, token, "")
	}
	return normalized
}

func markdownNativePathVariantScore(fileName string) (markdownNativeFontVariant, int) {
	normalized := normalizeFontName(fileName)
	italic := strings.Contains(normalized, "italic") || strings.Contains(normalized, "oblique")
	bold := strings.Contains(normalized, "bold") || strings.Contains(normalized, "black") || strings.Contains(normalized, "heavy")
	mono := strings.Contains(normalized, "mono")
	score := 4
	switch {
	case strings.Contains(normalized, "regular") || strings.Contains(normalized, "book"):
		score = 0
	case strings.Contains(normalized, "thin"):
		score = 1
	case strings.Contains(normalized, "light") || strings.Contains(normalized, "medium"):
		score = 2
	case bold:
		score = 3
	}
	if mono {
		return markdownNativeVariantMono, score
	}
	if bold && italic {
		return markdownNativeVariantBoldItalic, score
	}
	if bold {
		return markdownNativeVariantBold, score
	}
	if italic {
		return markdownNativeVariantItalic, score
	}
	return markdownNativeVariantRegular, score
}

func markdownNativePathChoiceLess(left, right markdownNativeFontPathChoice) bool {
	if left.score != right.score {
		return left.score < right.score
	}
	if left.name != right.name {
		return strings.ToLower(left.name) < strings.ToLower(right.name)
	}
	return left.path < right.path
}

func choicePath(choices map[markdownNativeFontVariant]markdownNativeFontPathChoice, variant markdownNativeFontVariant) (string, bool) {
	choice, ok := choices[variant]
	return choice.path, ok
}

func loadMarkdownNativeFontCollection(data []byte) (*markdownNativeFonts, error) {
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, err
	}
	var (
		choices = make(map[markdownNativeFontVariant]markdownNativeFaceChoice)
		buffer  sfnt.Buffer
	)
	for i := 0; i < coll.NumFonts(); i++ {
		f, err := coll.Font(i)
		if err != nil {
			continue
		}
		name, _ := f.Name(&buffer, sfnt.NameIDFull)
		choice := markdownNativeFaceChoice{
			font:   f,
			name:   name,
			region: markdownNativeFaceRegionScore(name),
			weight: markdownNativeFaceWeightScore(name),
			italic: markdownNativeFaceIsItalic(name),
			bold:   markdownNativeFaceIsBold(name),
			mono:   strings.Contains(normalizeFontName(name), "mono"),
			index:  i,
		}
		if !markdownNativeFontHasGlyph(f, '中') {
			continue
		}
		for _, variant := range markdownNativeFaceVariants(choice) {
			if best, ok := choices[variant]; !ok || markdownNativeFaceLess(choice, best, variant) {
				choices[variant] = choice
			}
		}
	}
	regularChoice, ok := choices[markdownNativeVariantRegular]
	if !ok {
		return nil, fmt.Errorf("no suitable face found in TTC collection")
	}
	fonts := &markdownNativeFonts{
		Regular:    &markdownNativeFont{name: regularChoice.name, font: regularChoice.font},
		Bold:       &markdownNativeFont{name: regularChoice.name, font: regularChoice.font},
		Italic:     &markdownNativeFont{name: regularChoice.name, font: regularChoice.font},
		BoldItalic: &markdownNativeFont{name: regularChoice.name, font: regularChoice.font},
		Mono:       &markdownNativeFont{name: regularChoice.name, font: regularChoice.font},
	}
	if choice, ok := choices[markdownNativeVariantBold]; ok {
		fonts.Bold = &markdownNativeFont{name: choice.name, font: choice.font}
	}
	if choice, ok := choices[markdownNativeVariantItalic]; ok {
		fonts.Italic = &markdownNativeFont{name: choice.name, font: choice.font}
	}
	if choice, ok := choices[markdownNativeVariantBoldItalic]; ok {
		fonts.BoldItalic = &markdownNativeFont{name: choice.name, font: choice.font}
	}
	if choice, ok := choices[markdownNativeVariantMono]; ok {
		fonts.Mono = &markdownNativeFont{name: choice.name, font: choice.font}
	} else if fonts.Mono == nil {
		fonts.Mono = fonts.Regular
	}
	if fonts.Italic == nil {
		fonts.Italic = fonts.Regular
	}
	if fonts.Bold == nil {
		fonts.Bold = fonts.Regular
	}
	if fonts.BoldItalic == nil {
		if choice, ok := choices[markdownNativeVariantBold]; ok {
			fonts.BoldItalic = &markdownNativeFont{name: choice.name, font: choice.font}
		} else if choice, ok := choices[markdownNativeVariantItalic]; ok {
			fonts.BoldItalic = &markdownNativeFont{name: choice.name, font: choice.font}
		} else {
			fonts.BoldItalic = fonts.Regular
		}
	}
	return fonts, nil
}

func markdownNativeFontHasGlyph(f *opentype.Font, r rune) bool {
	var buf sfnt.Buffer
	index, err := f.GlyphIndex(&buf, r)
	return err == nil && index != 0
}

func markdownNativeFaceLess(left, right markdownNativeFaceChoice, variant markdownNativeFontVariant) bool {
	leftPenalty := markdownNativeVariantPenalty(left, variant)
	rightPenalty := markdownNativeVariantPenalty(right, variant)
	if leftPenalty != rightPenalty {
		return leftPenalty < rightPenalty
	}
	if left.region != right.region {
		return left.region < right.region
	}
	if left.weight != right.weight {
		return left.weight < right.weight
	}
	if left.mono != right.mono {
		return !left.mono
	}
	if normalizeFontName(left.name) != normalizeFontName(right.name) {
		return normalizeFontName(left.name) < normalizeFontName(right.name)
	}
	return left.index < right.index
}

func markdownNativeFaceVariants(choice markdownNativeFaceChoice) []markdownNativeFontVariant {
	variants := []markdownNativeFontVariant{markdownNativeVariantRegular}
	if choice.bold && choice.italic {
		variants = append(variants, markdownNativeVariantBoldItalic)
	} else if choice.bold {
		variants = append(variants, markdownNativeVariantBold)
	} else if choice.italic {
		variants = append(variants, markdownNativeVariantItalic)
	}
	if choice.mono {
		variants = append(variants, markdownNativeVariantMono)
	}
	return variants
}

func markdownNativeVariantPenalty(choice markdownNativeFaceChoice, variant markdownNativeFontVariant) int {
	switch variant {
	case markdownNativeVariantBold:
		if choice.bold && !choice.italic {
			return 0
		}
		if choice.bold && choice.italic {
			return 1
		}
		return 2
	case markdownNativeVariantItalic:
		if choice.italic && !choice.bold {
			return 0
		}
		if choice.bold && choice.italic {
			return 1
		}
		return 2
	case markdownNativeVariantBoldItalic:
		if choice.bold && choice.italic {
			return 0
		}
		if choice.bold || choice.italic {
			return 1
		}
		return 2
	case markdownNativeVariantMono:
		if choice.mono {
			return 0
		}
		return 1
	default:
		if !choice.bold && !choice.italic {
			return 0
		}
		if choice.italic && !choice.bold {
			return 1
		}
		return 2
	}
}

func markdownNativeFaceIsItalic(name string) bool {
	normalized := normalizeFontName(name)
	return strings.Contains(normalized, "italic") || strings.Contains(normalized, "oblique")
}

func markdownNativeFaceIsBold(name string) bool {
	normalized := normalizeFontName(name)
	return strings.Contains(normalized, "bold") || strings.Contains(normalized, "black") || strings.Contains(normalized, "heavy")
}

func markdownNativeFaceRegionScore(name string) int {
	normalized := normalizeFontName(name)
	switch {
	case markdownNativeFaceHasRegion(name, normalized, "sc"):
		return 0
	case markdownNativeFaceHasRegion(name, normalized, "tc"):
		return 1
	case markdownNativeFaceHasRegion(name, normalized, "hk"):
		return 2
	case markdownNativeFaceHasRegion(name, normalized, "jp"):
		return 3
	case markdownNativeFaceHasRegion(name, normalized, "kr"):
		return 4
	default:
		return 5
	}
}

func markdownNativeFaceHasRegion(name, normalized, region string) bool {
	tokens := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	return slices.Contains(tokens, region) || strings.Contains(normalized, "cjk"+region) || strings.Contains(normalized, "pingfang"+region)
}

func markdownNativeFaceWeightScore(name string) int {
	normalized := normalizeFontName(name)
	switch {
	case strings.Contains(normalized, "regular") || strings.HasSuffix(normalized, "sc") || strings.HasSuffix(normalized, "tc") || strings.HasSuffix(normalized, "hk") || strings.HasSuffix(normalized, "jp") || strings.HasSuffix(normalized, "kr"):
		return 0
	case strings.Contains(normalized, "thin"):
		return 1
	case strings.Contains(normalized, "light") || strings.Contains(normalized, "medium"):
		return 2
	case strings.Contains(normalized, "bold") || strings.Contains(normalized, "black"):
		return 3
	default:
		return 4
	}
}

func markdownNativeFontsHaveChineseGlyphs(fonts *markdownNativeFonts) bool {
	if fonts == nil || fonts.Regular == nil {
		return false
	}
	for _, r := range "中文银行卡号金额" {
		if !fonts.Regular.HasGlyph(r) {
			return false
		}
	}
	return true
}

func (c *markdownNativeCanvas) renderBlock(node ast.Node, md []byte, indent int) {
	switch n := node.(type) {
	case *ast.Heading:
		size := c.baseSize * 1.15
		switch n.Level {
		case 1:
			size = c.baseSize * 1.9
		case 2:
			size = c.baseSize * 1.6
		case 3:
			size = c.baseSize * 1.4
		case 4:
			size = c.baseSize * 1.25
		}
		c.addVSpace(int(c.baseSize * 0.75))
		var tokens []markdownNativeToken
		c.collectInlineTokens(n, md, markdownNativeBold, size, c.theme.FG, &tokens)
		c.drawTokens(tokens, c.margin+indent, c.width-c.margin)
		c.addVSpace(int(c.baseSize * 0.5))
	case *ast.Paragraph, *ast.TextBlock:
		var tokens []markdownNativeToken
		c.collectInlineTokens(n, md, markdownNativeRegular, c.baseSize, c.theme.FG, &tokens)
		if len(tokens) > 0 {
			c.drawTokens(tokens, c.margin+indent, c.width-c.margin)
			c.addVSpace(int(c.baseSize * 0.9))
		}
	case *ast.List:
		c.renderList(n, md, indent, 0)
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		text := strings.TrimRight(string(n.Lines().Value(md)), "\n")
		c.addVSpace(4)
		c.drawCodeBlock(text, c.margin+indent, c.width-c.margin, c.baseSize*0.95)
	case *ast.Blockquote:
		startY := c.cursorY
		for child := n.FirstChild(); child != nil; child = child.NextSibling() {
			c.renderBlock(child, md, indent+14)
		}
		height := c.cursorY - startY
		if height > 0 {
			rect := image.Rect(c.margin+indent, startY+2, c.margin+indent+4, startY+height)
			if clipped, ok := c.clipRect(rect); ok {
				c.ensureHeight(clipped.Max.Y)
				draw.Draw(c.img, clipped, image.NewUniform(c.theme.QuoteBar), image.Point{}, draw.Src)
			}
		}
	case *ast.ThematicBreak:
		y := c.cursorY + 4
		rect := image.Rect(c.margin+indent, y, c.width-c.margin, y+2)
		if clipped, ok := c.clipRect(rect); ok {
			c.ensureHeight(clipped.Max.Y)
			draw.Draw(c.img, clipped, image.NewUniform(c.theme.HRule), image.Point{}, draw.Src)
		}
		c.cursorY = y + 10
	case *extensionAST.Table:
		c.renderTable(n, md, indent)
	case *ast.HTMLBlock:
		// ignore raw html
	default:
		for child := node.FirstChild(); child != nil; child = child.NextSibling() {
			c.renderBlock(child, md, indent)
		}
	}
}

func (c *markdownNativeCanvas) renderList(list *ast.List, md []byte, indent int, level int) {
	markerLeft := c.margin + indent + level*32
	markerRight := markerLeft + 28
	contentLeft := markerRight + 8
	start := list.Start
	if !list.IsOrdered() || start == 0 {
		start = 1
	}
	index := 0
	for item := list.FirstChild(); item != nil; item = item.NextSibling() {
		li, ok := item.(*ast.ListItem)
		if !ok {
			continue
		}
		marker := "•"
		if list.IsOrdered() {
			marker = fmt.Sprintf("%d%c", start+index, list.Marker)
		}
		c.renderListItem(li, md, marker, markerLeft, markerRight, contentLeft, level)
		if item.NextSibling() != nil {
			c.addVSpace(int(c.baseSize * 0.6))
		}
		index++
	}
	c.addVSpace(int(c.baseSize * 0.7))
}

func (c *markdownNativeCanvas) renderListItem(item *ast.ListItem, md []byte, marker string, markerLeft, markerRight, contentLeft, level int) {
	startY := c.cursorY
	markerDrawn := false
	ensureMarker := func(baseline int) {
		if markerDrawn {
			return
		}
		c.drawMarker(marker, baseline, markerLeft, markerRight)
		markerDrawn = true
	}
	for child := item.FirstChild(); child != nil; child = child.NextSibling() {
		switch n := child.(type) {
		case *ast.Paragraph, *ast.TextBlock:
			var tokens []markdownNativeToken
			c.collectInlineTokens(n, md, markdownNativeRegular, c.baseSize, c.theme.FG, &tokens)
			metrics := c.drawTokens(tokens, contentLeft, c.width-c.margin)
			if len(metrics) > 0 {
				ensureMarker(metrics[0].baseline)
			}
		case *ast.List:
			ensureMarker(startY + int(c.baseSize))
			c.addVSpace(int(c.baseSize * 0.3))
			c.renderList(n, md, contentLeft-(c.margin+level*32), level+1)
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			ensureMarker(startY + int(c.baseSize))
			text := strings.TrimRight(string(child.Lines().Value(md)), "\n")
			c.drawCodeBlock(text, contentLeft, c.width-c.margin, c.baseSize*0.95)
		default:
			c.renderBlock(child, md, contentLeft-c.margin)
		}
	}
	if !markerDrawn {
		ensureMarker(startY + int(c.baseSize))
	}
}

func (c *markdownNativeCanvas) drawMarker(marker string, baseline, markerLeft, markerRight int) {
	face, err := c.fonts.Regular.Face(c.baseSize)
	if err != nil {
		return
	}
	width := c.measureString(face, marker)
	x := max(markerRight-width, markerLeft)
	var d font.Drawer
	d.Dst = c.img
	d.Src = image.NewUniform(c.theme.FG)
	d.Face = face
	d.Dot = fixed.P(x, c.visibleY(baseline))
	d.DrawString(marker)
}

func (c *markdownNativeCanvas) renderTable(tbl *extensionAST.Table, md []byte, indent int) {
	var rows [][][]markdownNativeToken
	for node := tbl.FirstChild(); node != nil; node = node.NextSibling() {
		switch n := node.(type) {
		case *extensionAST.TableHeader:
			for row := n.FirstChild(); row != nil; row = row.NextSibling() {
				if tr, ok := row.(*extensionAST.TableRow); ok {
					rows = append(rows, c.collectTableRow(tr, md))
				}
			}
		case *extensionAST.TableRow:
			rows = append(rows, c.collectTableRow(n, md))
		}
	}
	if len(rows) == 0 {
		return
	}
	colCount := 0
	for _, row := range rows {
		if len(row) > colCount {
			colCount = len(row)
		}
	}
	if colCount == 0 {
		return
	}
	border := 1
	padding := max(int(c.baseSize*0.6), 8)
	availableWidth := c.width - c.margin - (c.margin + indent)
	colWidth := max((availableWidth-border*(colCount+1))/colCount, 60)
	tableLeft := c.margin + indent
	tableRight := tableLeft + colCount*colWidth + border*(colCount+1)
	tableRight = min(tableRight, c.width-c.margin)
	borderColor := image.NewUniform(c.theme.HRule)
	lineTop := c.cursorY
	if clipped, ok := c.clipRect(image.Rect(tableLeft, lineTop, tableRight, lineTop+border)); ok {
		c.ensureHeight(clipped.Max.Y)
		draw.Draw(c.img, clipped, borderColor, image.Point{}, draw.Src)
	}
	y := lineTop + border
	for _, row := range rows {
		rowTop := y
		maxHeight := 0
		for col := 0; col < colCount; col++ {
			cellLeft := tableLeft + border + col*(colWidth+border)
			cellRight := cellLeft + colWidth
			contentLeft := cellLeft + padding
			contentRight := cellRight - padding
			start := rowTop + padding
			c.cursorY = start
			var tokens []markdownNativeToken
			if col < len(row) {
				tokens = row[col]
			}
			c.drawTokens(tokens, contentLeft, contentRight)
			height := c.cursorY - start
			if height == 0 {
				height = c.defaultLineHeight(c.baseSize)
			}
			if height > maxHeight {
				maxHeight = height
			}
		}
		rowBottom := rowTop + maxHeight + 2*padding
		if clipped, ok := c.clipRect(image.Rect(tableLeft, rowBottom, tableRight, rowBottom+border)); ok {
			c.ensureHeight(clipped.Max.Y)
			draw.Draw(c.img, clipped, borderColor, image.Point{}, draw.Src)
		}
		y = rowBottom + border
	}
	tableBottom := y - border
	for col := 0; col <= colCount; col++ {
		x := tableLeft + col*(colWidth+border)
		if clipped, ok := c.clipRect(image.Rect(x, lineTop, x+border, tableBottom+border)); ok {
			c.ensureHeight(clipped.Max.Y)
			draw.Draw(c.img, clipped, borderColor, image.Point{}, draw.Src)
		}
	}
	c.cursorY = tableBottom + int(c.baseSize*0.7)
}

func (c *markdownNativeCanvas) collectTableRow(row *extensionAST.TableRow, md []byte) [][]markdownNativeToken {
	var cells [][]markdownNativeToken
	for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
		tc, ok := cell.(*extensionAST.TableCell)
		if !ok {
			continue
		}
		var tokens []markdownNativeToken
		c.collectInlineTokens(tc, md, markdownNativeRegular, c.baseSize, c.theme.FG, &tokens)
		cells = append(cells, tokens)
	}
	return cells
}

func (c *markdownNativeCanvas) collectInlineTokens(node ast.Node, md []byte, role markdownNativeFontRole, size float64, col color.Color, out *[]markdownNativeToken) {
	for child := node.FirstChild(); child != nil; child = child.NextSibling() {
		switch n := child.(type) {
		case *ast.Text:
			text := string(n.Segment.Value(md))
			if text != "" {
				parts := strings.Split(text, "\n")
				for i, part := range parts {
					if part != "" {
						*out = append(*out, markdownNativeToken{text: part, role: role, size: size, color: col})
					}
					if i < len(parts)-1 {
						*out = append(*out, markdownNativeToken{newline: true})
					}
				}
			}
			if n.SoftLineBreak() || n.HardLineBreak() {
				*out = append(*out, markdownNativeToken{newline: true})
			}
		case *ast.Link:
			c.collectInlineTokens(n, md, role, size, color.RGBA{0x06, 0x4F, 0xBD, 0xFF}, out)
			for i := len(*out) - 1; i >= 0; i-- {
				if (*out)[i].newline || (*out)[i].image != nil {
					break
				}
				(*out)[i].underline = true
			}
		case *ast.AutoLink:
			label := string(n.Label(md))
			if label == "" {
				label = string(n.URL(md))
			}
			*out = append(*out, markdownNativeToken{text: label, role: role, size: size, color: color.RGBA{0x06, 0x4F, 0xBD, 0xFF}, underline: true})
		case *ast.Image:
			dest := strings.TrimSpace(string(n.Destination))
			var altBytes []byte
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					altBytes = append(altBytes, t.Segment.Value(md)...)
				}
			}
			alt := strings.TrimSpace(string(altBytes))
			img, err := c.loadImage(dest)
			if err == nil {
				*out = append(*out, markdownNativeToken{image: img, center: true})
			} else if alt != "" {
				*out = append(*out, markdownNativeToken{text: alt, role: role, size: size, color: c.theme.FG})
			} else if dest != "" {
				*out = append(*out, markdownNativeToken{text: dest, role: role, size: size, color: color.RGBA{0xD9, 0x51, 0x2C, 0xFF}})
			}
		case *ast.Emphasis:
			nextRole := role
			switch n.Level {
			case 1:
				switch role {
				case markdownNativeBold:
					nextRole = markdownNativeBoldItalic
				case markdownNativeBoldItalic:
					nextRole = markdownNativeBoldItalic
				default:
					nextRole = markdownNativeItalic
				}
			case 2:
				switch role {
				case markdownNativeItalic:
					nextRole = markdownNativeBoldItalic
				case markdownNativeBoldItalic:
					nextRole = markdownNativeBoldItalic
				default:
					nextRole = markdownNativeBold
				}
			}
			c.collectInlineTokens(n, md, nextRole, size, col, out)
		case *ast.CodeSpan:
			var codeBytes []byte
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					codeBytes = append(codeBytes, t.Segment.Value(md)...)
				}
			}
			*out = append(*out, markdownNativeToken{text: string(codeBytes), role: markdownNativeMono, size: size * 0.95, color: col})
		default:
			if child.HasChildren() {
				c.collectInlineTokens(child, md, role, size, col, out)
			}
		}
	}
}

func (c *markdownNativeCanvas) loadImage(dest string) (image.Image, error) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return nil, fmt.Errorf("empty image destination")
	}
	if img, ok := c.imageCache[dest]; ok {
		return img, nil
	}
	path := dest
	if parsed, err := url.Parse(dest); err == nil && parsed.Scheme == "file" {
		path = parsed.Path
	}
	if !filepath.IsAbs(path) && c.baseDir != "" {
		path = filepath.Join(c.baseDir, path)
	}
	data, err := imgutil.ReadSource(path)
	if err != nil {
		return nil, err
	}
	img, err := imgutil.DecodeWithLimits(data)
	if err != nil {
		return nil, err
	}
	c.imageCache[dest] = img
	return img, nil
}

func (c *markdownNativeCanvas) drawCodeBlock(text string, left, right int, size float64) {
	pad := 10
	top := c.cursorY
	lines, err := c.wrapPlainLines(markdownNativeMono, size, text, float64(right-left-2*pad))
	if err != nil {
		lines = []string{text}
	}
	lineHeight := c.defaultLineHeight(size)
	height := len(lines)*lineHeight + 2*pad + 6
	c.ensureHeight(top + height + 6)
	if clipped, ok := c.clipRect(image.Rect(left, top, right, top+height)); ok {
		c.ensureHeight(clipped.Max.Y)
		draw.Draw(c.img, clipped, image.NewUniform(c.theme.CodeBG), image.Point{}, draw.Src)
	}
	face, err := c.fonts.Mono.Face(size)
	if err != nil {
		c.cursorY = top + height + 6
		return
	}
	y := top + pad + c.faceAscent(face)
	for _, line := range lines {
		if c.intersectsPage(y-lineHeight, y) {
			var d font.Drawer
			d.Dst = c.img
			d.Src = image.NewUniform(c.theme.FG)
			d.Face = face
			d.Dot = fixed.P(left+pad, c.visibleY(y))
			d.DrawString(line)
		}
		y += lineHeight
	}
	c.cursorY = top + height + 6
}

func (c *markdownNativeCanvas) wrapPlainLines(role markdownNativeFontRole, size float64, text string, maxWidth float64) ([]string, error) {
	face, err := c.faceForRole(role, size)
	if err != nil {
		return nil, err
	}
	var lines []string
	for raw := range strings.SplitSeq(text, "\n") {
		if raw == "" {
			lines = append(lines, "")
			continue
		}
		lines = append(lines, c.wrapString(face, raw, maxWidth)...)
	}
	if len(lines) == 0 {
		lines = append(lines, "")
	}
	return lines, nil
}

func (c *markdownNativeCanvas) drawTokens(tokens []markdownNativeToken, left, right int) []markdownNativeLineMetric {
	maxWidth := right - left
	if maxWidth <= 0 {
		return nil
	}
	var (
		metrics []markdownNativeLineMetric
		line    []markdownNativeSegment
		width   int
	)
	flush := func(force bool) {
		if len(line) == 0 {
			if force {
				c.cursorY += c.defaultLineHeight(c.baseSize)
			}
			return
		}
		maxAscent := 0
		maxDescent := 0
		for _, seg := range line {
			if seg.ascent > maxAscent {
				maxAscent = seg.ascent
			}
			if seg.descent > maxDescent {
				maxDescent = seg.descent
			}
		}
		height := maxAscent + maxDescent + c.lineGap
		c.ensureHeight(c.cursorY + height)
		baseline := c.cursorY + maxAscent
		x := left
		for _, seg := range line {
			if c.intersectsPage(c.cursorY, c.cursorY+height) {
				visibleBaseline := c.visibleY(baseline)
				var d font.Drawer
				d.Dst = c.img
				d.Src = image.NewUniform(seg.token.color)
				d.Face = seg.face
				d.Dot = fixed.P(x, visibleBaseline)
				d.DrawString(seg.token.text)
				if seg.token.underline && seg.width > 0 {
					underlineY := visibleBaseline + max(1, int(seg.token.size*0.12))
					rect := image.Rect(x, underlineY, x+seg.width, underlineY+1)
					if clipped, ok := c.clipRect(image.Rect(rect.Min.X, baseline+max(1, int(seg.token.size*0.12)), rect.Max.X, baseline+max(1, int(seg.token.size*0.12))+1)); ok {
						draw.Draw(c.img, clipped, image.NewUniform(seg.token.color), image.Point{}, draw.Src)
					}
				}
			}
			x += seg.width
		}
		metrics = append(metrics, markdownNativeLineMetric{baseline: baseline, height: height})
		c.cursorY += height
		line = line[:0]
		width = 0
	}
	for _, token := range tokens {
		if token.newline {
			flush(true)
			continue
		}
		if token.image != nil {
			flush(false)
			img := token.image
			if bounds := img.Bounds(); bounds.Dx() > maxWidth {
				img = scaleMarkdownImageToWidth(img, maxWidth)
			}
			bounds := img.Bounds()
			x := left
			if token.center && maxWidth > bounds.Dx() {
				x += (maxWidth - bounds.Dx()) / 2
			}
			rect := image.Rect(x, c.cursorY, x+bounds.Dx(), c.cursorY+bounds.Dy())
			if clipped, ok := c.clipRect(rect); ok {
				c.ensureHeight(clipped.Max.Y)
				srcMin := image.Point{X: bounds.Min.X, Y: bounds.Min.Y + (max(rect.Min.Y, c.pageStart) - rect.Min.Y)}
				draw.Draw(c.img, clipped, img, srcMin, draw.Over)
			}
			metrics = append(metrics, markdownNativeLineMetric{baseline: c.cursorY + bounds.Dy(), height: bounds.Dy()})
			c.cursorY += bounds.Dy() + int(token.size*0.6)
			continue
		}
		segments, err := c.segmentToken(token, maxWidth)
		if err != nil {
			continue
		}
		for _, seg := range segments {
			if strings.TrimSpace(seg.token.text) == "" && len(line) == 0 {
				continue
			}
			if width+seg.width > maxWidth && len(line) > 0 {
				flush(false)
			}
			line = append(line, seg)
			width += seg.width
		}
	}
	flush(false)
	return metrics
}

func (c *markdownNativeCanvas) segmentToken(token markdownNativeToken, maxWidth int) ([]markdownNativeSegment, error) {
	face, err := c.faceForRole(token.role, token.size)
	if err != nil {
		return nil, err
	}
	parts := splitMarkdownTextPreserveSpaces(token.text)
	var out []markdownNativeSegment
	for _, part := range parts {
		if part == "" {
			continue
		}
		width := c.measureString(face, part)
		if width > maxWidth {
			broken := c.breakString(face, part, maxWidth)
			for _, piece := range broken {
				out = append(out, markdownNativeSegment{token: markdownNativeToken{text: piece, role: token.role, size: token.size, color: token.color, underline: token.underline}, face: face, width: c.measureString(face, piece), ascent: c.faceAscent(face), descent: c.faceDescent(face)})
			}
			continue
		}
		out = append(out, markdownNativeSegment{token: markdownNativeToken{text: part, role: token.role, size: token.size, color: token.color, underline: token.underline}, face: face, width: width, ascent: c.faceAscent(face), descent: c.faceDescent(face)})
	}
	return out, nil
}

func (c *markdownNativeCanvas) faceForRole(role markdownNativeFontRole, size float64) (font.Face, error) {
	switch role {
	case markdownNativeBold:
		if c.fonts.Bold != nil {
			return c.fonts.Bold.Face(size)
		}
	case markdownNativeItalic:
		if c.fonts.Italic != nil {
			return c.fonts.Italic.Face(size)
		}
	case markdownNativeBoldItalic:
		if c.fonts.BoldItalic != nil {
			return c.fonts.BoldItalic.Face(size)
		}
		if c.fonts.Bold != nil {
			return c.fonts.Bold.Face(size)
		}
		if c.fonts.Italic != nil {
			return c.fonts.Italic.Face(size)
		}
	case markdownNativeMono:
		if c.fonts.Mono != nil {
			return c.fonts.Mono.Face(size)
		}
	}
	return c.fonts.Regular.Face(size)
}

func (c *markdownNativeCanvas) faceAscent(face font.Face) int {
	return face.Metrics().Ascent.Ceil()
}

func (c *markdownNativeCanvas) faceDescent(face font.Face) int {
	return face.Metrics().Descent.Ceil()
}

func (c *markdownNativeCanvas) defaultLineHeight(size float64) int {
	face, err := c.faceForRole(markdownNativeRegular, size)
	if err != nil {
		return int(size*1.4) + c.lineGap
	}
	return c.faceAscent(face) + c.faceDescent(face) + c.lineGap
}

func (c *markdownNativeCanvas) measureString(face font.Face, value string) int {
	var d font.Drawer
	d.Face = face
	return d.MeasureString(value).Round()
}

func (c *markdownNativeCanvas) breakString(face font.Face, value string, maxWidth int) []string {
	var (
		out     []string
		current strings.Builder
		width   int
	)
	for _, r := range value {
		piece := string(r)
		advance := c.measureString(face, piece)
		if width+advance > maxWidth && current.Len() > 0 {
			out = append(out, current.String())
			current.Reset()
			width = 0
		}
		current.WriteRune(r)
		width += advance
	}
	if current.Len() > 0 {
		out = append(out, current.String())
	}
	if len(out) == 0 {
		return []string{value}
	}
	return out
}

func (c *markdownNativeCanvas) wrapString(face font.Face, value string, maxWidth float64) []string {
	parts := splitMarkdownTextPreserveSpaces(value)
	var (
		out     []string
		current strings.Builder
		width   int
	)
	flush := func() {
		out = append(out, current.String())
		current.Reset()
		width = 0
	}
	for _, part := range parts {
		if part == "" {
			continue
		}
		advance := c.measureString(face, part)
		if float64(advance) > maxWidth {
			if current.Len() > 0 {
				flush()
			}
			out = append(out, c.breakString(face, part, int(maxWidth))...)
			continue
		}
		if float64(width+advance) > maxWidth && current.Len() > 0 {
			flush()
		}
		current.WriteString(part)
		width += advance
	}
	if current.Len() > 0 {
		flush()
	}
	if len(out) == 0 {
		out = append(out, value)
	}
	return out
}

func splitMarkdownTextPreserveSpaces(value string) []string {
	if value == "" {
		return nil
	}
	var (
		parts   []string
		current strings.Builder
		kind    int
	)
	for _, r := range value {
		nextKind := 2
		if r == ' ' || r == '\t' {
			nextKind = 1
		}
		if kind == 0 || nextKind == kind {
			current.WriteRune(r)
			kind = nextKind
			continue
		}
		parts = append(parts, current.String())
		current.Reset()
		current.WriteRune(r)
		kind = nextKind
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}
	return parts
}

func scaleMarkdownImageToWidth(img image.Image, maxWidth int) image.Image {
	bounds := img.Bounds()
	if bounds.Dx() <= maxWidth || maxWidth <= 0 {
		return img
	}
	scale := float64(maxWidth) / float64(bounds.Dx())
	height := int(float64(bounds.Dy()) * scale)
	if height <= 0 {
		height = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, maxWidth, height))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, xdraw.Over, nil)
	return dst
}

func (c *markdownNativeCanvas) addVSpace(px int) {
	c.cursorY += px
}
