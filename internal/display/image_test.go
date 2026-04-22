package display

import (
	"bytes"
	"image"
	"os"
	"testing"

	"github.com/lucifer9/icat-go/internal/imgutil"
)

func makePNG(t *testing.T, w, h uint32) []byte {
	t.Helper()
	blank, err := imgutil.EncodePNG(image.NewRGBA(image.Rect(0, 0, int(w), int(h))))
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	return blank
}

func TestPrepareImageInvalidData(t *testing.T) {
	if _, err := prepareImage([]byte("not an image"), 800); err == nil {
		t.Fatal("expected invalid image data to fail")
	}
}

func TestPrepareImagePNGPassthrough(t *testing.T) {
	png := makePNG(t, 100, 100)
	prepared, err := prepareImage(png, 800)
	if err != nil {
		t.Fatalf("prepareImage failed: %v", err)
	}
	if prepared.width != 100 || prepared.height != 100 {
		t.Fatalf("unexpected prepared size: %d x %d", prepared.width, prepared.height)
	}
	if !bytes.Equal(prepared.pngData, png) {
		t.Fatal("expected PNG passthrough without re-encoding")
	}
}

func TestPrepareImagePNGScaling(t *testing.T) {
	png := makePNG(t, 1600, 1200)
	prepared, err := prepareImage(png, 800)
	if err != nil {
		t.Fatalf("prepareImage failed: %v", err)
	}
	if prepared.width != 800 || prepared.height != 600 {
		t.Fatalf("unexpected scaled size: %d x %d", prepared.width, prepared.height)
	}
	if !imgutil.IsPNG(prepared.pngData) {
		t.Fatal("expected scaled image to be PNG")
	}
	w, h, ok := imgutil.PNGDimensions(prepared.pngData)
	if !ok || w != 800 || h != 600 {
		t.Fatalf("unexpected output PNG dimensions: %d x %d (ok=%v)", w, h, ok)
	}
	if bytes.Equal(prepared.pngData, png) {
		t.Fatal("expected scaled PNG to differ from original bytes")
	}
}

func BenchmarkPrepareImageZipFixtureP11(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		prepared, err := prepareImage(raw, 640)
		if err != nil {
			b.Fatalf("prepareImage failed: %v", err)
		}
		_ = prepared
	}
}

func BenchmarkPrepareImageZipFixtureP11Wide(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		prepared, err := prepareImage(raw, 2400)
		if err != nil {
			b.Fatalf("prepareImage failed: %v", err)
		}
		_ = prepared
	}
}
