package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/lucifer9/icat-go/internal/imgutil"
)

type fixtureEntry struct {
	name string
	data []byte
}

func pngBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	data, err := imgutil.EncodePNG(image.NewRGBA(image.Rect(0, 0, w, h)))
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	return data
}

func pngSize(t testing.TB, data []byte) (uint32, uint32) {
	t.Helper()
	w, h, ok := imgutil.PNGDimensions(data)
	if !ok {
		t.Fatal("expected PNG data")
	}
	return w, h
}

func writeZIPFixture(t testing.TB, path string, files []fixtureEntry) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	defer file.Close()

	zw := zip.NewWriter(file)
	for _, entry := range files {
		writer, err := zw.Create(entry.name)
		if err != nil {
			zw.Close()
			t.Fatalf("Create zip entry failed: %v", err)
		}
		if _, err := writer.Write(entry.data); err != nil {
			zw.Close()
			t.Fatalf("Write zip entry failed: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close zip writer failed: %v", err)
	}
}

func writeTarFixture(t *testing.T, path string, gzipEnabled bool, files []fixtureEntry) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	defer file.Close()

	var writer io.Writer = file
	var gz *gzip.Writer
	if gzipEnabled {
		gz = gzip.NewWriter(file)
		writer = gz
	}

	tw := tar.NewWriter(writer)
	for _, entry := range files {
		hdr := &tar.Header{Name: entry.name, Mode: 0o644, Size: int64(len(entry.data))}
		if err := tw.WriteHeader(hdr); err != nil {
			tw.Close()
			if gz != nil {
				gz.Close()
			}
			t.Fatalf("WriteHeader failed: %v", err)
		}
		if _, err := tw.Write(entry.data); err != nil {
			tw.Close()
			if gz != nil {
				gz.Close()
			}
			t.Fatalf("Write tar entry failed: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("Close tar writer failed: %v", err)
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatalf("Close gzip writer failed: %v", err)
		}
	}
}

func intPtr(v int) *int { return &v }

func writeSampleFiles(t *testing.T, dir string) (first, second []byte) {
	t.Helper()
	first = pngBytes(t, 1, 1)
	second = pngBytes(t, 2, 1)
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("ignore me"), 0o644); err != nil {
		t.Fatalf("WriteFile note failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.png"), first, 0o644); err != nil {
		t.Fatalf("WriteFile a.png failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.png"), second, 0o644); err != nil {
		t.Fatalf("WriteFile b.png failed: %v", err)
	}
	return first, second
}

func TestHasImageExtension(t *testing.T) {
	for _, name := range []string{"a.png", "a.jpg", "a.jpeg", "a.gif", "a.bmp", "a.webp", "a.tiff", "a.tif", "photo.PNG", "photo.WebP"} {
		if !hasImageExtension(name) {
			t.Fatalf("expected %s to be recognized as image", name)
		}
	}
	for _, name := range []string{"doc.txt", "file.pdf", "app.exe", "arch.zip", "src.rs", "noext"} {
		if hasImageExtension(name) {
			t.Fatalf("expected %s not to be recognized as image", name)
		}
	}
}

func TestChooseImageIndex(t *testing.T) {
	if sel, err := chooseImageIndex(5, intPtr(2), "test.zip", func(n int) int { return 0 }); err != nil || sel.Index != 1 || sel.Warning != "" {
		t.Fatalf("unexpected explicit index result: sel=%+v err=%v", sel, err)
	}
	if sel, err := chooseImageIndex(5, nil, "test.zip", func(n int) int { return 3 }); err != nil || sel.Index != 3 || sel.Warning != "" {
		t.Fatalf("unexpected random index result: sel=%+v err=%v", sel, err)
	}
	if _, err := chooseImageIndex(0, nil, "test.zip", func(n int) int { return 0 }); err == nil {
		t.Fatal("expected empty archive selection to fail")
	}
	if sel, err := chooseImageIndex(2, intPtr(3), "test.zip", func(n int) int { return 0 }); err != nil || sel.Index != 1 || sel.Warning == "" {
		t.Fatalf("expected clamped out-of-range selection, got sel=%+v err=%v", sel, err)
	}
}

func TestDetectFormat(t *testing.T) {
	tempDir := t.TempDir()
	zipPath := filepath.Join(tempDir, "sample.zip")
	writeZIPFixture(t, zipPath, []fixtureEntry{{name: "a.png", data: pngBytes(t, 1, 1)}})
	if format, ok := detectFormat(zipPath); !ok || format != archiveFormatZip {
		t.Fatalf("unexpected zip format detection: %v ok=%v", format, ok)
	}

	tarGzPath := filepath.Join(tempDir, "sample.tar.gz")
	writeTarFixture(t, tarGzPath, true, []fixtureEntry{{name: "a.png", data: pngBytes(t, 1, 1)}})
	if format, ok := detectFormat(tarGzPath); !ok || format != archiveFormatTarGz {
		t.Fatalf("unexpected tar.gz format detection: %v ok=%v", format, ok)
	}

	tarPath := filepath.Join(tempDir, "sample.tar")
	writeTarFixture(t, tarPath, false, []fixtureEntry{{name: "a.png", data: pngBytes(t, 1, 1)}})
	if format, ok := detectFormat(tarPath); !ok || format != archiveFormatTar {
		t.Fatalf("unexpected tar format detection: %v ok=%v", format, ok)
	}

	plainPath := filepath.Join(tempDir, "plain.bin")
	if err := os.WriteFile(plainPath, []byte("not an archive"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if _, ok := detectFormat(plainPath); ok {
		t.Fatal("expected plain file not to be detected as archive")
	}
}

func TestReadImageBytesNotArchive(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "plain.bin")
	if err := os.WriteFile(path, []byte("definitely not an archive"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	_, _, err := ReadImageBytes(path, nil)
	var notArchive *NotArchiveError
	if !errors.As(err, &notArchive) {
		t.Fatalf("expected NotArchiveError, got %v", err)
	}
}

func TestReadZIPImageBytesByIndex(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.zip")
	first := pngBytes(t, 1, 1)
	second := pngBytes(t, 2, 1)
	writeZIPFixture(t, path, []fixtureEntry{
		{name: "note.txt", data: []byte("ignore me")},
		{name: "images/a.png", data: first},
		{name: "images/b.jpg", data: second},
	})

	data, warning, err := readZIPImageBytes(path, intPtr(2), func(n int) int { return 0 })
	if err != nil {
		t.Fatalf("readZIPImageBytes failed: %v", err)
	}
	if warning != "" {
		t.Fatalf("unexpected warning: %s", warning)
	}
	if !bytes.Equal(data, second) {
		t.Fatal("expected second image entry to be selected")
	}
}

func TestReadZIPImageBytesRandomSelection(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.zip")
	first := pngBytes(t, 1, 1)
	second := pngBytes(t, 2, 1)
	writeZIPFixture(t, path, []fixtureEntry{
		{name: "images/a.png", data: first},
		{name: "images/b.png", data: second},
	})

	data, warning, err := readZIPImageBytes(path, nil, func(n int) int { return 1 })
	if err != nil {
		t.Fatalf("readZIPImageBytes failed: %v", err)
	}
	if warning != "" {
		t.Fatalf("unexpected warning: %s", warning)
	}
	if !bytes.Equal(data, second) {
		t.Fatal("expected injected random chooser to select second entry")
	}
}

func TestReadZIPImageBytesOutOfRangeClampsLast(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.zip")
	first := pngBytes(t, 1, 1)
	second := pngBytes(t, 2, 1)
	writeZIPFixture(t, path, []fixtureEntry{
		{name: "images/a.png", data: first},
		{name: "images/b.png", data: second},
	})

	data, warning, err := readZIPImageBytes(path, intPtr(3), func(n int) int { return 0 })
	if err != nil {
		t.Fatalf("readZIPImageBytes failed: %v", err)
	}
	if warning == "" {
		t.Fatal("expected out-of-range ZIP warning")
	}
	if !bytes.Equal(data, second) {
		t.Fatal("expected out-of-range ZIP selection to clamp to last image")
	}
}

func TestReadTarImageBytesByIndex(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.tar")
	first := pngBytes(t, 1, 1)
	second := pngBytes(t, 2, 1)
	writeTarFixture(t, path, false, []fixtureEntry{
		{name: "note.txt", data: []byte("ignore me")},
		{name: "a.png", data: first},
		{name: "b.webp", data: second},
	})

	data, warning, err := readTarImageBytes(path, intPtr(2), func(n int) int { return 0 })
	if err != nil {
		t.Fatalf("readTarImageBytes failed: %v", err)
	}
	if warning != "" {
		t.Fatalf("unexpected warning: %s", warning)
	}
	if !bytes.Equal(data, second) {
		t.Fatal("expected second tar image to be selected")
	}
}

func TestReadTarGzImageBytesRoundTrip(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.tar.gz")
	expected := pngBytes(t, 3, 2)
	writeTarFixture(t, path, true, []fixtureEntry{{name: "a.png", data: expected}})

	data, warning, err := readTarGzImageBytes(path, nil, func(n int) int { return 0 })
	if err != nil {
		t.Fatalf("readTarGzImageBytes failed: %v", err)
	}
	if warning != "" {
		t.Fatalf("unexpected warning: %s", warning)
	}
	if !bytes.Equal(data, expected) {
		t.Fatal("expected tar.gz payload to round-trip")
	}
}

func TestReadTarImageBytesIndexOutOfRangeClampsLast(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.tar")
	first := pngBytes(t, 1, 1)
	second := pngBytes(t, 2, 1)
	writeTarFixture(t, path, false, []fixtureEntry{
		{name: "a.png", data: first},
		{name: "b.png", data: second},
	})

	data, warning, err := readTarImageBytes(path, intPtr(3), func(n int) int { return 0 })
	if err != nil {
		t.Fatalf("readTarImageBytes failed: %v", err)
	}
	if warning == "" {
		t.Fatal("expected out-of-range tar selection warning")
	}
	if !bytes.Equal(data, second) {
		t.Fatal("expected out-of-range tar selection to clamp to last image")
	}
}
