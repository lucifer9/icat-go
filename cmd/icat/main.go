package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lucifer9/icat-go/internal/display"
	archiveview "github.com/lucifer9/icat-go/internal/display/archive"
	"github.com/lucifer9/icat-go/internal/imgutil"
	"github.com/lucifer9/icat-go/internal/term"
)

type cli struct {
	page       *int
	fontSizePt float64
	kind       inputKind
	files      []string
}

type source struct {
	path       string
	page       *int
	fontSizePt float64
	kind       inputKind
}

type inputKind uint8

const (
	inputKindAuto inputKind = iota
	inputKindMarkdown
)

var errHelpRequested = errors.New("help requested")

func main() {
	cli, err := parseCLI(os.Args[1:])
	if err != nil {
		if errors.Is(err, errHelpRequested) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "error: %s\n", safeErr(err))
		os.Exit(1)
	}

	ts := term.GetSize()
	tmux := term.InTmux()
	if tmux {
		if err := term.EnableTmuxPassthrough(); err != nil {
			fmt.Fprintf(os.Stderr, "error: %s\n", safeErr(err))
			os.Exit(1)
		}
	}

	sources := buildSources(cli)
	if len(sources) == 0 {
		if !term.IsTerminal(os.Stdin.Fd()) {
			if err := dispatch(source{page: cli.page, fontSizePt: cli.fontSizePt, kind: cli.kind}, ts, tmux); err != nil {
				fmt.Fprintf(os.Stderr, "error: %s\n", safeErr(err))
				os.Exit(1)
			}
			return
		}
		printUsage()
		os.Exit(1)
	}

	anyFailed := false
	for _, src := range sources {
		if err := dispatch(src, ts, tmux); err != nil {
			fmt.Fprintf(os.Stderr, "error: %s\n", safeErr(err))
			anyFailed = true
		}
	}
	if anyFailed {
		os.Exit(1)
	}
}

func parseCLI(args []string) (cli, error) {
	args = normalizePageArgs(args)
	var parsed cli
	var page pageFlag
	var fontSize markdownFontSizeFlag
	files := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if value, ok := strings.CutPrefix(arg, "--md-font-size="); ok {
			if err := fontSize.Set(value); err != nil {
				return cli{}, err
			}
			continue
		}
		if value, ok := strings.CutPrefix(arg, "--markdown-font-size="); ok {
			if err := fontSize.Set(value); err != nil {
				return cli{}, err
			}
			continue
		}
		switch arg {
		case "-h", "--help":
			printUsage()
			return cli{}, errHelpRequested
		case "--markdown":
			parsed.kind = inputKindMarkdown
		case "--md-font-size", "--markdown-font-size":
			if i+1 >= len(args) {
				return cli{}, fmt.Errorf("missing value for %s", arg)
			}
			i++
			if err := fontSize.Set(args[i]); err != nil {
				return cli{}, err
			}
		case "-p":
			if i+1 >= len(args) {
				return cli{}, fmt.Errorf("missing value for -p")
			}
			i++
			if err := page.Set(args[i]); err != nil {
				return cli{}, err
			}
		default:
			if strings.HasPrefix(arg, "-") {
				return cli{}, fmt.Errorf("unknown option %s", arg)
			}
			files = append(files, arg)
		}
	}
	var pagePtr *int
	if page.set {
		pageValue := page.value
		pagePtr = &pageValue
	}
	parsed.page = pagePtr
	parsed.fontSizePt = fontSize.value
	parsed.files = files
	return parsed, nil
}

type pageFlag struct {
	value int
	set   bool
}

func (p *pageFlag) String() string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(p.value)
}

func (p *pageFlag) Set(s string) error {
	v, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("invalid -p value %q", s)
	}
	if v < 1 {
		return fmt.Errorf("-p must be >= 1")
	}
	p.value = v
	p.set = true
	return nil
}

type markdownFontSizeFlag struct {
	value float64
}

func (f *markdownFontSizeFlag) Set(s string) error {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("invalid --md-font-size value %q", s)
	}
	if v <= 0 {
		return fmt.Errorf("--md-font-size must be > 0")
	}
	f.value = v
	return nil
}

func normalizePageArgs(args []string) []string {
	normalized := make([]string, 0, len(args))
	for _, arg := range args {
		if len(arg) > 2 && strings.HasPrefix(arg, "-p") && allDigits(arg[2:]) {
			normalized = append(normalized, "-p", arg[2:])
			continue
		}
		normalized = append(normalized, arg)
	}
	return normalized
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func buildSources(cli cli) []source {
	sources := make([]source, 0, len(cli.files))
	for _, arg := range cli.files {
		if arg == "-" {
			sources = append(sources, source{page: cli.page, fontSizePt: cli.fontSizePt, kind: cli.kind})
			continue
		}
		for _, path := range expandGlob(arg) {
			sources = append(sources, source{path: path, page: cli.page, fontSizePt: cli.fontSizePt, kind: cli.kind})
		}
	}
	return sources
}

func expandGlob(arg string) []string {
	if !strings.ContainsAny(arg, "*?[") {
		return []string{arg}
	}
	matches, err := filepath.Glob(arg)
	if err != nil || len(matches) == 0 {
		return []string{arg}
	}
	return matches
}

func dispatch(src source, ts term.Size, tmux bool) error {
	markdownOpts := display.MarkdownOptions{Page: src.page, FontSizePt: src.fontSizePt}
	if src.path != "" {
		if src.kind == inputKindMarkdown || isMarkdownPath(src.path) {
			return display.MarkdownWithOptions(src.path, ts, tmux, markdownOpts)
		}
		if strings.EqualFold(filepath.Ext(src.path), ".pdf") {
			return display.PDF(src.path, src.page, ts, tmux)
		}
		if hasImagePathExtension(src.path) {
			return display.Image(src.path, ts, tmux)
		}
		if err := archiveview.Archive(src.path, src.page, ts, tmux); err == nil {
			return nil
		} else {
			var notArchive *archiveview.NotArchiveError
			if !errors.As(err, &notArchive) {
				return err
			}
		}
		return display.Image(src.path, ts, tmux)
	}

	data, err := imgutil.ReadSource("")
	if err != nil {
		return fmt.Errorf("failed to read stdin: %w", err)
	}
	if src.kind == inputKindMarkdown {
		return display.MarkdownFromBytesWithOptions(data, ts, tmux, markdownOpts)
	}
	if bytesHasPrefix(data, []byte("%PDF-")) {
		return display.PDFFromBytes(data, src.page, ts, tmux)
	}
	return display.ImageFromBytes(data, ts, tmux)
}

func isMarkdownPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return true
	default:
		return false
	}
}

func hasImagePathExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".tiff", ".tif":
		return true
	default:
		return false
	}
}

func safeErr(err error) string {
	var out strings.Builder
	for _, r := range err.Error() {
		if (r < 0x20 || r == 0x7f) && r != '\n' && r != '\t' {
			out.WriteRune('?')
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Usage: icat [--markdown] [--md-font-size N] [-pN | -p N] [files/patterns...]

Display images in the terminal using Kitty graphics protocol.

Options:
  --markdown         Treat input as Markdown and render it to an image
  --md-font-size N   Markdown base font size in points (default 18)
  -p N               PDF page, archive index, or Markdown page (1-based)
  -                  Read from stdin
  -h                 Show this help

Examples:
  icat image.png
  icat *.jpg
  icat document.pdf
  icat README.md
  cat README.md | icat --markdown
  icat -p3 document.pdf
  icat photos.zip
  icat -p 2 photos.zip
  cat image.png | icat`)
}

func bytesHasPrefix(data, prefix []byte) bool {
	if len(data) < len(prefix) {
		return false
	}
	for i := range prefix {
		if data[i] != prefix[i] {
			return false
		}
	}
	return true
}
