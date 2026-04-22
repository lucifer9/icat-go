package kitty

import (
	"bytes"
	"encoding/base64"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/lucifer9/icat-go/internal/term"
)

func TestGenerateImageID(t *testing.T) {
	for range 100 {
		id := GenerateImageID()
		if id == 0 {
			t.Fatal("image ID must not be zero")
		}
		if id&0xFF000000 == 0 {
			t.Fatalf("bits 24-31 must be non-zero, got %08x", id)
		}
		if id&0x00FFFF00 == 0 {
			t.Fatalf("bits 8-23 must be non-zero, got %08x", id)
		}
	}
}

func TestGenerateImageIDUniqueness(t *testing.T) {
	seen := make(map[uint32]struct{})
	for range 1000 {
		seen[GenerateImageID()] = struct{}{}
	}
	if len(seen) < 990 {
		t.Fatalf("expected at least 990 unique IDs, got %d", len(seen))
	}
}

func TestRawBase64NoPadding(t *testing.T) {
	for _, length := range []int{1, 2, 3, 4, 5, 6, 10, 100, 1000} {
		data := make([]byte, length)
		for i := range data {
			data[i] = byte(i)
		}
		encoded := base64.RawStdEncoding.EncodeToString(data)
		if strings.Contains(encoded, "=") {
			t.Fatalf("unexpected padding for len=%d: %s", length, encoded)
		}
	}
}

func TestDiacriticsTable(t *testing.T) {
	if len(NumberToDiacritic) != 297 {
		t.Fatalf("expected 297 diacritics, got %d", len(NumberToDiacritic))
	}
	if NumberToDiacritic[0] != 0x0305 {
		t.Fatalf("first diacritic = %U, want U+0305", NumberToDiacritic[0])
	}
	if NumberToDiacritic[296] != 0x1D244 {
		t.Fatalf("last diacritic = %U, want U+1D244", NumberToDiacritic[296])
	}
}

func TestWriteStaticImageNonTmuxSingleChunk(t *testing.T) {
	var buf bytes.Buffer
	png := []byte{0, 1, 2}
	if err := writeStaticImage(&buf, png, 1, 1, term.Size{}, false, 0); err != nil {
		t.Fatalf("writeStaticImage failed: %v", err)
	}
	want := "\x1b_Ga=T,q=2,f=100,m=0;AAEC\x1b\\\n"
	if got := buf.String(); got != want {
		t.Fatalf("unexpected output:\n got: %q\nwant: %q", got, want)
	}
}

func TestWriteStaticImageNonTmuxMultiChunk(t *testing.T) {
	var buf bytes.Buffer
	png := bytes.Repeat([]byte{1}, rawChunkSize+1)
	if err := writeStaticImage(&buf, png, 1, 1, term.Size{}, false, 0); err != nil {
		t.Fatalf("writeStaticImage failed: %v", err)
	}
	got := buf.String()
	if strings.Count(got, "\x1b_G") != 2 {
		t.Fatalf("expected 2 kitty chunks, got output %q", got)
	}
	if !strings.Contains(got, "a=T,q=2,f=100,m=1;") {
		t.Fatalf("missing first chunk header: %q", got)
	}
	if !strings.Contains(got, "\x1b_Gm=0;") {
		t.Fatalf("missing continuation chunk header: %q", got)
	}
}

func TestWriteStaticImageTmuxWithPlaceholders(t *testing.T) {
	var buf bytes.Buffer
	ts := term.Size{PixelWidth: 8, PixelHeight: 16, Cols: 1, Rows: 1}
	imageID := uint32(0x01020304)
	if err := writeStaticImage(&buf, []byte{0, 1, 2}, 8, 16, ts, true, imageID); err != nil {
		t.Fatalf("writeStaticImage failed: %v", err)
	}
	want := "\r\x1bPtmux;\x1b\x1b_Ga=T,q=2,f=100,U=1,c=1,r=1,i=16909060,m=0;AAEC\x1b\x1b\\\x1b\\\x1b[38:2:2:3:4m" +
		string([]rune{PlaceholderChar, NumberToDiacritic[0], NumberToDiacritic[0], NumberToDiacritic[1]}) +
		"\x1b[39m\n"
	if got := buf.String(); got != want {
		t.Fatalf("unexpected tmux output:\n got: %q\nwant: %q", got, want)
	}
}

func TestWriteStaticImageTmuxRejectsOversizedPlaceholderGrid(t *testing.T) {
	var buf bytes.Buffer
	ts := term.Size{PixelWidth: 1, PixelHeight: 1, Cols: 1, Rows: 1}
	err := writeStaticImage(&buf, []byte{0, 1, 2}, uint32(len(NumberToDiacritic)), 1, ts, true, 0x01020304)
	if err == nil {
		t.Fatal("expected oversized placeholder grid to fail")
	}
	if !strings.Contains(err.Error(), "Unicode placeholders") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWriteUnicodePlaceholdersRejectsOversizedGrid(t *testing.T) {
	var buf bytes.Buffer
	err := writeUnicodePlaceholders(&buf, 0x01020304, len(NumberToDiacritic), 1)
	if err == nil {
		t.Fatal("expected oversized placeholder grid to fail")
	}
}

func BenchmarkWriteStaticImageZipFixtureP11(b *testing.B) {
	png, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	ts := term.Size{PixelWidth: 640, PixelHeight: 384, Cols: 80, Rows: 24}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := writeStaticImage(io.Discard, png, 640, 477, ts, false, 0); err != nil {
			b.Fatalf("writeStaticImage failed: %v", err)
		}
	}
}
