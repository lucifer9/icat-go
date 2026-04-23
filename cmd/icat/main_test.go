package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandGlobPlain(t *testing.T) {
	got := expandGlob("image.png")
	if len(got) != 1 || got[0] != "image.png" {
		t.Fatalf("unexpected plain glob result: %v", got)
	}
}

func TestExpandGlobNoMatches(t *testing.T) {
	got := expandGlob("*.nonexistent_xyz_suffix")
	if len(got) != 1 || got[0] != "*.nonexistent_xyz_suffix" {
		t.Fatalf("unexpected no-match glob result: %v", got)
	}
}

func TestExpandGlobExpansion(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "icat_test_glob_a.txt")
	b := filepath.Join(dir, "icat_test_glob_b.txt")
	if err := os.WriteFile(a, nil, 0o644); err != nil {
		t.Fatalf("WriteFile a failed: %v", err)
	}
	if err := os.WriteFile(b, nil, 0o644); err != nil {
		t.Fatalf("WriteFile b failed: %v", err)
	}
	got := expandGlob(filepath.Join(dir, "icat_test_glob_*.txt"))
	if len(got) < 2 {
		t.Fatalf("expected >=2 matches, got %v", got)
	}
}

func TestBuildSourcesStdinDash(t *testing.T) {
	sources := buildSources(cli{files: []string{"-"}})
	if len(sources) != 1 || sources[0].path != "" {
		t.Fatalf("unexpected stdin source: %+v", sources)
	}
}

func TestBuildSourcesMultipleFiles(t *testing.T) {
	sources := buildSources(cli{files: []string{"a.png", "b.jpg"}})
	if len(sources) != 2 || sources[0].path != "a.png" || sources[1].path != "b.jpg" {
		t.Fatalf("unexpected file sources: %+v", sources)
	}
}

func TestBuildSourcesWithPage(t *testing.T) {
	page := 3
	sources := buildSources(cli{page: &page, files: []string{"doc.pdf"}})
	if len(sources) != 1 || sources[0].page == nil || *sources[0].page != 3 {
		t.Fatalf("unexpected paged source: %+v", sources)
	}
}

func TestBuildSourcesWithMarkdownKind(t *testing.T) {
	sources := buildSources(cli{kind: inputKindMarkdown, files: []string{"README.md"}})
	if len(sources) != 1 || sources[0].kind != inputKindMarkdown {
		t.Fatalf("unexpected markdown source: %+v", sources)
	}
}

func TestSafeErr(t *testing.T) {
	if got := safeErr(assertErr("bad\x00err\n")); got != "bad?err\n" {
		t.Fatalf("unexpected safe error string: %q", got)
	}
}

func TestParseCLIWithAttachedPageValue(t *testing.T) {
	cli, err := parseCLI([]string{"-p3", "doc.pdf"})
	if err != nil {
		t.Fatalf("parseCLI failed: %v", err)
	}
	if cli.page == nil || *cli.page != 3 {
		t.Fatalf("unexpected page value: %+v", cli.page)
	}
}

func TestParseCLIWithSeparatedPageValue(t *testing.T) {
	cli, err := parseCLI([]string{"-p", "4", "doc.pdf"})
	if err != nil {
		t.Fatalf("parseCLI failed: %v", err)
	}
	if cli.page == nil || *cli.page != 4 {
		t.Fatalf("unexpected page value: %+v", cli.page)
	}
}

func TestParseCLIWithAttachedPageValueAtEnd(t *testing.T) {
	cli, err := parseCLI([]string{"doc.pdf", "-p3"})
	if err != nil {
		t.Fatalf("parseCLI failed: %v", err)
	}
	if cli.page == nil || *cli.page != 3 {
		t.Fatalf("unexpected page value: %+v", cli.page)
	}
	if len(cli.files) != 1 || cli.files[0] != "doc.pdf" {
		t.Fatalf("unexpected files: %+v", cli.files)
	}
}

func TestParseCLIWithSeparatedPageValueAtEnd(t *testing.T) {
	cli, err := parseCLI([]string{"doc.pdf", "-p", "4"})
	if err != nil {
		t.Fatalf("parseCLI failed: %v", err)
	}
	if cli.page == nil || *cli.page != 4 {
		t.Fatalf("unexpected page value: %+v", cli.page)
	}
	if len(cli.files) != 1 || cli.files[0] != "doc.pdf" {
		t.Fatalf("unexpected files: %+v", cli.files)
	}
}

func TestParseCLIWithMarkdownFlag(t *testing.T) {
	cli, err := parseCLI([]string{"--markdown", "README.md"})
	if err != nil {
		t.Fatalf("parseCLI failed: %v", err)
	}
	if cli.kind != inputKindMarkdown {
		t.Fatalf("unexpected input kind: %v", cli.kind)
	}
	if len(cli.files) != 1 || cli.files[0] != "README.md" {
		t.Fatalf("unexpected files: %+v", cli.files)
	}
}

func TestParseCLIWithMarkdownFontSize(t *testing.T) {
	cli, err := parseCLI([]string{"--md-font-size", "20", "README.md"})
	if err != nil {
		t.Fatalf("parseCLI failed: %v", err)
	}
	if cli.fontSizePt != 20 {
		t.Fatalf("unexpected markdown font size: %v", cli.fontSizePt)
	}
	if len(cli.files) != 1 || cli.files[0] != "README.md" {
		t.Fatalf("unexpected files: %+v", cli.files)
	}
}

func TestParseCLIWithMarkdownFontSizeEquals(t *testing.T) {
	cli, err := parseCLI([]string{"--markdown-font-size=21.5", "README.md"})
	if err != nil {
		t.Fatalf("parseCLI failed: %v", err)
	}
	if cli.fontSizePt != 21.5 {
		t.Fatalf("unexpected markdown font size: %v", cli.fontSizePt)
	}
}

func TestParseCLIRejectsInvalidMarkdownFontSize(t *testing.T) {
	if _, err := parseCLI([]string{"--md-font-size", "0", "README.md"}); err == nil {
		t.Fatal("expected zero Markdown font size to be rejected")
	}
}

func TestIsMarkdownPath(t *testing.T) {
	tests := map[string]bool{
		"README.md":      true,
		"guide.MARKDOWN": true,
		"image.png":      false,
		"document.pdf":   false,
		"notes.markdown": true,
		"archive.tar.gz": false,
	}
	for path, want := range tests {
		if got := isMarkdownPath(path); got != want {
			t.Fatalf("isMarkdownPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestHasImagePathExtension(t *testing.T) {
	tests := map[string]bool{
		"image.png":    true,
		"photo.JPEG":   true,
		"scan.tiff":    true,
		"archive.tar":  false,
		"document.pdf": false,
		"README.md":    false,
		"no-extension": false,
	}
	for path, want := range tests {
		if got := hasImagePathExtension(path); got != want {
			t.Fatalf("hasImagePathExtension(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestBuildSourcesWithMarkdownPage(t *testing.T) {
	page := 7
	sources := buildSources(cli{page: &page, kind: inputKindMarkdown, files: []string{"README.md"}})
	if len(sources) != 1 {
		t.Fatalf("unexpected sources: %+v", sources)
	}
	if sources[0].page == nil || *sources[0].page != 7 {
		t.Fatalf("unexpected markdown page: %+v", sources[0].page)
	}
}

func TestBuildSourcesWithMarkdownFontSize(t *testing.T) {
	sources := buildSources(cli{fontSizePt: 20, kind: inputKindMarkdown, files: []string{"README.md"}})
	if len(sources) != 1 {
		t.Fatalf("unexpected sources: %+v", sources)
	}
	if sources[0].fontSizePt != 20 {
		t.Fatalf("unexpected markdown font size: %v", sources[0].fontSizePt)
	}
}

func TestParseCLIRejectsZeroPage(t *testing.T) {
	if _, err := parseCLI([]string{"-p0", "doc.pdf"}); err == nil {
		t.Fatal("expected -p0 to be rejected")
	}
}

type assertErr string

func (e assertErr) Error() string { return string(e) }
