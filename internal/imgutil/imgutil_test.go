package imgutil

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/gameparrot/fastpng"
	"github.com/klauspost/compress/zlib"
	xdraw "golang.org/x/image/draw"
)

func makePNGBytes(t *testing.T, w, h uint32) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	bytes, err := EncodePNG(img)
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	return bytes
}

func TestIsPNGValidMagic(t *testing.T) {
	if !IsPNG(makePNGBytes(t, 1, 1)) {
		t.Fatal("expected valid PNG magic")
	}
}

func TestIsPNGNotPNG(t *testing.T) {
	jpegMagic := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0x4A, 0x46, 0x49, 0x46}
	if IsPNG(jpegMagic) {
		t.Fatal("expected JPEG magic not to match PNG")
	}
}

func TestIsPNGTooShort(t *testing.T) {
	if IsPNG([]byte{0x89, 'P', 'N'}) || IsPNG(nil) {
		t.Fatal("short data must not be treated as PNG")
	}
}

func TestIsPNGExactMagicBytes(t *testing.T) {
	if !IsPNG(pngMagic[:]) {
		t.Fatal("expected exact PNG magic to match")
	}
}

func TestPNGDimensionsValid(t *testing.T) {
	w, h, ok := PNGDimensions(makePNGBytes(t, 100, 200))
	if !ok || w != 100 || h != 200 {
		t.Fatalf("unexpected PNG dimensions: %d x %d (ok=%v)", w, h, ok)
	}
}

func TestPNGDimensionsOneByOne(t *testing.T) {
	w, h, ok := PNGDimensions(makePNGBytes(t, 1, 1))
	if !ok || w != 1 || h != 1 {
		t.Fatalf("unexpected PNG dimensions: %d x %d (ok=%v)", w, h, ok)
	}
}

func TestPNGDimensionsTooShort(t *testing.T) {
	data := makePNGBytes(t, 4, 4)
	if _, _, ok := PNGDimensions(data[:20]); ok {
		t.Fatal("expected truncated PNG header to fail")
	}
	if _, _, ok := PNGDimensions(data[:8]); ok {
		t.Fatal("expected short PNG header to fail")
	}
	if _, _, ok := PNGDimensions(nil); ok {
		t.Fatal("expected empty input to fail")
	}
}

func TestPNGDimensionsBadIHDRMarker(t *testing.T) {
	data := makePNGBytes(t, 8, 8)
	data[12] = 'X'
	if _, _, ok := PNGDimensions(data); ok {
		t.Fatal("expected bad IHDR marker to fail")
	}
}

func TestPNGDimensionsZeroWidthInHeader(t *testing.T) {
	data := makePNGBytes(t, 4, 4)
	copy(data[16:20], []byte{0, 0, 0, 0})
	if _, _, ok := PNGDimensions(data); ok {
		t.Fatal("expected zero width to fail")
	}
}

func TestPNGDimensionsZeroHeightInHeader(t *testing.T) {
	data := makePNGBytes(t, 4, 4)
	copy(data[20:24], []byte{0, 0, 0, 0})
	if _, _, ok := PNGDimensions(data); ok {
		t.Fatal("expected zero height to fail")
	}
}

func TestCheckLimits(t *testing.T) {
	if !CheckLimits(1920, 1080) || !CheckLimits(3840, 2160) || !CheckLimits(1, 1) {
		t.Fatal("expected normal image sizes to pass limits")
	}
	if CheckLimits(0, 0) || CheckLimits(0, 100) || CheckLimits(100, 0) {
		t.Fatal("expected zero dimensions to fail")
	}
	if CheckLimits(10001, 10000) {
		t.Fatal("expected >100MP image to fail")
	}
	if !CheckLimits(10000, 10000) {
		t.Fatal("expected exact 100MP image to pass")
	}
	if CheckLimits(^uint32(0), ^uint32(0)) || CheckLimits(^uint32(0), 1) {
		t.Fatal("expected overflow-scale dimensions to fail")
	}
}

func TestScale(t *testing.T) {
	if got := Scale(image.NewRGBA(image.Rect(0, 0, 100, 50)), 50, 25).Bounds(); got.Dx() != 50 || got.Dy() != 25 {
		t.Fatalf("unexpected scaled bounds: %v", got)
	}
	if got := Scale(image.NewRGBA(image.Rect(0, 0, 10, 10)), 100, 100).Bounds(); got.Dx() != 100 || got.Dy() != 100 {
		t.Fatalf("unexpected upscaled bounds: %v", got)
	}
	if got := Scale(image.NewRGBA(image.Rect(0, 0, 64, 64)), 64, 64).Bounds(); got.Dx() != 64 || got.Dy() != 64 {
		t.Fatalf("unexpected same-size bounds: %v", got)
	}
}

func TestScalePaletted(t *testing.T) {
	img := image.NewPaletted(image.Rect(0, 0, 32, 32), color.Palette{color.Black, color.White})
	if got := Scale(img, 16, 16).Bounds(); got.Dx() != 16 || got.Dy() != 16 {
		t.Fatalf("unexpected scaled paletted bounds: %v", got)
	}
}

func TestPalettedToRGBA(t *testing.T) {
	img := image.NewPaletted(image.Rect(0, 0, 2, 1), color.Palette{color.Black, color.RGBA{255, 0, 0, 255}})
	img.Pix[0] = 0
	img.Pix[1] = 1
	rgba := palettedToRGBA(img)
	if got := rgba.RGBAAt(0, 0); got != (color.RGBA{0, 0, 0, 255}) {
		t.Fatalf("unexpected first pixel: %+v", got)
	}
	if got := rgba.RGBAAt(1, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("unexpected second pixel: %+v", got)
	}
}

func TestEncodeRGBFixedFilterForBenchmarkRoundTrip(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 40), G: uint8(y * 80), B: 128, A: 255})
		}
	}
	for _, filter := range []byte{0, 1, 2} {
		pngBytes, err := encodeRGBFixedFilterForBenchmark(img, filter)
		if err != nil {
			t.Fatalf("encodeRGBFixedFilterForBenchmark(%d) failed: %v", filter, err)
		}
		if !IsPNG(pngBytes) {
			t.Fatalf("filter %d did not produce PNG", filter)
		}
		decoded, err := DecodeWithLimits(pngBytes)
		if err != nil {
			t.Fatalf("DecodeWithLimits(%d) failed: %v", filter, err)
		}
		if decoded.Bounds() != img.Bounds() {
			t.Fatalf("filter %d decoded bounds mismatch: got %v want %v", filter, decoded.Bounds(), img.Bounds())
		}
	}
}

func TestFitToWidth(t *testing.T) {
	if w, h := FitToWidth(100, 100, 800); w != 100 || h != 100 {
		t.Fatalf("unexpected small fit result: %d x %d", w, h)
	}
	if w, h := FitToWidth(1600, 400, 800); w != 800 || h != 200 {
		t.Fatalf("unexpected wide fit result: %d x %d", w, h)
	}
	if w, h := FitToWidth(200, 2000, 800); w != 200 || h != 2000 {
		t.Fatalf("unexpected tall fit result: %d x %d", w, h)
	}
	if w, h := FitToWidth(800, 600, 800); w != 800 || h != 600 {
		t.Fatalf("unexpected exact fit result: %d x %d", w, h)
	}
}

func TestEncodePNGRoundTrip(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 64), G: uint8(y * 64), B: 128, A: 255})
		}
	}

	pngBytes, err := EncodePNG(img)
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	if !IsPNG(pngBytes) {
		t.Fatal("expected PNG output")
	}

	decoded, err := DecodeWithLimits(pngBytes)
	if err != nil {
		t.Fatalf("DecodeWithLimits failed: %v", err)
	}
	if decoded.Bounds().Dx() != 4 || decoded.Bounds().Dy() != 4 {
		t.Fatalf("unexpected decoded bounds: %v", decoded.Bounds())
	}

	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			if got := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA); got != (color.RGBA{R: uint8(x * 64), G: uint8(y * 64), B: 128, A: 255}) {
				t.Fatalf("pixel mismatch at %d,%d: %+v", x, y, got)
			}
		}
	}
}

func TestDecodeWithLimitsBadData(t *testing.T) {
	if _, err := DecodeWithLimits([]byte("not an image at all")); err == nil {
		t.Fatal("expected invalid data to fail decode")
	}
}

func TestReadSourceFile(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.png")
	pngBytes := makePNGBytes(t, 2, 2)
	if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	readBack, err := ReadSource(path)
	if err != nil {
		t.Fatalf("ReadSource failed: %v", err)
	}
	if !bytes.Equal(readBack, pngBytes) {
		t.Fatal("read bytes did not match original file")
	}
}

func TestReadSourceMissingFile(t *testing.T) {
	if _, err := ReadSource("/nonexistent/path/that/cannot/exist.png"); err == nil {
		t.Fatal("expected missing file to fail")
	}
}

func TestReadLimitedDoesNotPreallocateForSmallInput(t *testing.T) {
	data, err := ReadLimited(bytes.NewReader([]byte{1, 2, 3}))
	if err != nil {
		t.Fatalf("ReadLimited failed: %v", err)
	}
	if !bytes.Equal(data, []byte{1, 2, 3}) {
		t.Fatalf("unexpected data: %v", data)
	}
	if cap(data) >= 64*1024 {
		t.Fatalf("small input reserved too much capacity: %d", cap(data))
	}
}

func TestReadSourceRejectsDirectory(t *testing.T) {
	if _, err := ReadSource(t.TempDir()); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("expected ErrNotRegular, got %v", err)
	}
}

func TestReadSourceFileTooLarge(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "too-large.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := f.Truncate(int64(MaxInputBytes) + 1); err != nil {
		f.Close()
		t.Fatalf("Truncate failed: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	if _, err := ReadSource(path); !errors.Is(err, ErrInputTooLarge) {
		t.Fatalf("expected ErrInputTooLarge, got %v", err)
	}
}

func BenchmarkDecodeWithLimitsZipFixtureP11(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		img, err := DecodeWithLimits(raw)
		if err != nil {
			b.Fatalf("DecodeWithLimits failed: %v", err)
		}
		_ = img
	}
}

func BenchmarkScaleZipFixtureP11(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scaled := Scale(img, 640, 477)
		_ = scaled
	}
}

func BenchmarkEncodePNGZipFixtureP11(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled := Scale(img, 640, 477)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pngBytes, err := EncodePNG(scaled)
		if err != nil {
			b.Fatalf("EncodePNG failed: %v", err)
		}
		_ = pngBytes
	}
}

func BenchmarkScaleZipFixtureP11Wide(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scaled := Scale(img, 2400, 1790)
		_ = scaled
	}
}

func BenchmarkEncodePNGZipFixtureP11Wide(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled := Scale(img, 2400, 1790)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pngBytes, err := EncodePNG(scaled)
		if err != nil {
			b.Fatalf("EncodePNG failed: %v", err)
		}
		_ = pngBytes
	}
}

func BenchmarkEncodePNGZipFixtureP11WideNoCompression(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled := Scale(img, 2400, 1790)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.NoCompression}
		if err := encoder.Encode(&buf, scaled); err != nil {
			b.Fatalf("Encode failed: %v", err)
		}
	}
}

func BenchmarkEncodePNGZipFixtureP11WideDefaultCompression(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled := Scale(img, 2400, 1790)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.DefaultCompression}
		if err := encoder.Encode(&buf, scaled); err != nil {
			b.Fatalf("Encode failed: %v", err)
		}
	}
}

func BenchmarkEncodePNGZipFixtureP11WideHuffmanOnly(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled := Scale(img, 2400, 1790)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.CompressionLevel(flate.HuffmanOnly)}
		if err := encoder.Encode(&buf, scaled); err != nil {
			b.Fatalf("Encode failed: %v", err)
		}
	}
}

func BenchmarkEncodeFastPNGZipFixtureP11WideNoCompression(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled := Scale(img, 2400, 1790)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		encoder := fastpng.Encoder{CompressionLevel: fastpng.NoCompression}
		if err := encoder.Encode(&buf, scaled); err != nil {
			b.Fatalf("Encode failed: %v", err)
		}
	}
}

func BenchmarkEncodeFastPNGZipFixtureP11WideDefaultCompression(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled := Scale(img, 2400, 1790)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		encoder := fastpng.Encoder{CompressionLevel: fastpng.DefaultCompression}
		if err := encoder.Encode(&buf, scaled); err != nil {
			b.Fatalf("Encode failed: %v", err)
		}
	}
}

func BenchmarkEncodeRGBFixedNoneZipFixtureP11Wide(b *testing.B) {
	benchmarkEncodeRGBFixedFilterZipFixtureP11Wide(b, 0)
}

func BenchmarkEncodeRGBFixedSubZipFixtureP11Wide(b *testing.B) {
	benchmarkEncodeRGBFixedFilterZipFixtureP11Wide(b, 1)
}

func BenchmarkEncodeRGBFixedUpZipFixtureP11Wide(b *testing.B) {
	benchmarkEncodeRGBFixedFilterZipFixtureP11Wide(b, 2)
}

func benchmarkEncodeRGBFixedFilterZipFixtureP11Wide(b *testing.B, filter byte) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	scaled, ok := Scale(img, 2400, 1790).(*image.RGBA)
	if !ok {
		b.Fatal("expected RGBA scaled image")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pngBytes, err := encodeRGBFixedFilterForBenchmark(scaled, filter)
		if err != nil {
			b.Fatalf("encodeRGBFixedFilterForBenchmark failed: %v", err)
		}
		_ = pngBytes
	}
}

func encodeRGBFixedFilterForBenchmark(img *image.RGBA, filter byte) ([]byte, error) {
	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	var out bytes.Buffer
	out.Grow(minInt(width*height*4, 16*1024*1024))
	out.Write([]byte("\x89PNG\r\n\x1a\n"))

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8
	ihdr[9] = 2
	writePNGChunkForBenchmark(&out, "IHDR", ihdr[:])

	var compressed bytes.Buffer
	zw, err := zlib.NewWriterLevel(&compressed, zlib.BestSpeed)
	if err != nil {
		return nil, err
	}
	row := make([]byte, 1+width*3)
	prev := make([]byte, width*3)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		row[0] = filter
		src := img.Pix[img.PixOffset(bounds.Min.X, y):img.PixOffset(bounds.Max.X, y)]
		dst := row[1:]
		switch filter {
		case 0:
			for i, j := 0, 0; i < len(dst); i, j = i+3, j+4 {
				dst[i+0] = src[j+0]
				dst[i+1] = src[j+1]
				dst[i+2] = src[j+2]
			}
		case 1:
			for i, j := 0, 0; i < len(dst); i, j = i+3, j+4 {
				dst[i+0] = src[j+0]
				dst[i+1] = src[j+1]
				dst[i+2] = src[j+2]
				if i >= 3 {
					dst[i+0] -= src[j-4]
					dst[i+1] -= src[j-3]
					dst[i+2] -= src[j-2]
				}
			}
		case 2:
			for i, j := 0, 0; i < len(dst); i, j = i+3, j+4 {
				dst[i+0] = src[j+0] - prev[i+0]
				dst[i+1] = src[j+1] - prev[i+1]
				dst[i+2] = src[j+2] - prev[i+2]
			}
		default:
			panic("unsupported filter")
		}
		if _, err := zw.Write(row); err != nil {
			return nil, err
		}
		if filter == 2 {
			copy(prev, row[1:])
		} else {
			for i, j := 0, 0; i < len(prev); i, j = i+3, j+4 {
				prev[i+0] = src[j+0]
				prev[i+1] = src[j+1]
				prev[i+2] = src[j+2]
			}
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	writePNGChunkForBenchmark(&out, "IDAT", compressed.Bytes())
	writePNGChunkForBenchmark(&out, "IEND", nil)
	return out.Bytes(), nil
}

func writePNGChunkForBenchmark(w *bytes.Buffer, name string, data []byte) {
	var header [8]byte
	binary.BigEndian.PutUint32(header[:4], uint32(len(data)))
	copy(header[4:], name)
	w.Write(header[:])
	w.Write(data)
	crc := crc32.NewIEEE()
	crc.Write(header[4:])
	crc.Write(data)
	var footer [4]byte
	binary.BigEndian.PutUint32(footer[:], crc.Sum32())
	w.Write(footer[:])
}

func BenchmarkScaleZipFixtureP11BiLinear(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := image.NewRGBA(image.Rect(0, 0, 640, 477))
		xdraw.BiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Over, nil)
	}
}

func BenchmarkScaleZipFixtureP11ApproxBiLinear(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := image.NewRGBA(image.Rect(0, 0, 640, 477))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Over, nil)
	}
}

func BenchmarkScaleZipFixtureP11RGBAThenCatmullRom(b *testing.B) {
	raw, err := os.ReadFile("/tmp/icat-bench-p11.png")
	if err != nil {
		b.Skipf("fixture not available: %v", err)
	}
	img, err := DecodeWithLimits(raw)
	if err != nil {
		b.Fatalf("DecodeWithLimits failed: %v", err)
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := image.NewRGBA(image.Rect(0, 0, 640, 477))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), rgba, rgba.Bounds(), xdraw.Over, nil)
	}
}
