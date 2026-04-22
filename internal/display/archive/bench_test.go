package archive

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/lucifer9/icat-go/internal/display"
)

func BenchmarkZipFixtureP11ReadImageBytes(b *testing.B) {
	path := benchmarkZipPath(b)
	page := 11
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		data, warning, err := ReadImageBytes(path, &page)
		if err != nil {
			b.Fatalf("ReadImageBytes failed: %v", err)
		}
		if warning != "" {
			b.Fatalf("unexpected warning: %s", warning)
		}
		_ = data
	}
}

func BenchmarkZipFixtureP11PrepareWide(b *testing.B) {
	path := benchmarkZipPath(b)
	page := 11
	raw, warning, err := ReadImageBytes(path, &page)
	if err != nil {
		b.Fatalf("ReadImageBytes failed: %v", err)
	}
	if warning != "" {
		b.Fatalf("unexpected warning: %s", warning)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		prepared, err := display.PrepareImageForBenchmark(raw, 2400)
		if err != nil {
			b.Fatalf("PrepareImageForBenchmark failed: %v", err)
		}
		_ = prepared
	}
}

func benchmarkZipPath(b *testing.B) string {
	b.Helper()
	path := filepath.Join(b.TempDir(), "sample.zip")
	files := make([]fixtureEntry, 0, 11)
	for i := 1; i <= 11; i++ {
		files = append(files, fixtureEntry{name: filepath.Join("images", fmt.Sprintf("sample-%02d.png", i)), data: pngBytes(b, i, 1)})
	}
	writeZIPFixture(b, path, files)
	return path
}
