package archive

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lucifer9/icat-go/internal/display"
	"github.com/lucifer9/icat-go/internal/imgutil"
	"github.com/lucifer9/icat-go/internal/term"
)

const maxArchiveScanBytes = imgutil.MaxInputBytes

type NotArchiveError struct{}

func (e *NotArchiveError) Error() string {
	return "not an archive"
}

type Selection struct {
	Index   int
	Warning string
}

type archiveFormat uint8

const (
	archiveFormatZip archiveFormat = iota + 1
	archiveFormatTarGz
	archiveFormatTar
	archiveFormatSevenZip
	archiveFormatRAR
)

func Archive(path string, index *int, ts term.Size, tmux bool) error {
	data, warning, err := ReadImageBytes(path, index)
	if err != nil {
		return err
	}
	if warning != "" {
		_, _ = fmt.Fprintln(os.Stderr, warning)
	}
	return display.ImageFromBytes(data, ts, tmux)
}

func ReadImageBytes(path string, index *int) ([]byte, string, error) {
	format, ok := detectFormat(path)
	if !ok {
		return nil, "", &NotArchiveError{}
	}

	switch format {
	case archiveFormatZip:
		return readZIPImageBytes(path, index, defaultRandIntn)
	case archiveFormatTarGz:
		return readTarGzImageBytes(path, index, defaultRandIntn)
	case archiveFormatTar:
		return readTarImageBytes(path, index, defaultRandIntn)
	case archiveFormatSevenZip:
		return readSevenZipImageBytes(path, index, defaultRandIntn)
	case archiveFormatRAR:
		return readRARImageBytes(path, index, defaultRandIntn)
	default:
		return nil, "", &NotArchiveError{}
	}
}

func hasImageExtension(name string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	switch ext {
	case "png", "jpg", "jpeg", "gif", "bmp", "webp", "tiff", "tif":
		return true
	default:
		return false
	}
}

func detectFormat(path string) (archiveFormat, bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer file.Close()

	var buf [6]byte
	n, _ := file.Read(buf[:])
	data := buf[:n]

	if len(data) >= 4 && data[0] == 0x50 && data[1] == 0x4B && ((data[2] == 0x03 && data[3] == 0x04) || (data[2] == 0x05 && data[3] == 0x06)) {
		return archiveFormatZip, true
	}
	if len(data) >= 6 && data[0] == 0x37 && data[1] == 0x7A && data[2] == 0xBC && data[3] == 0xAF && data[4] == 0x27 && data[5] == 0x1C {
		return archiveFormatSevenZip, true
	}
	if len(data) >= 4 && data[0] == 0x52 && data[1] == 0x61 && data[2] == 0x72 && data[3] == 0x21 {
		return archiveFormatRAR, true
	}
	if len(data) >= 2 && data[0] == 0x1F && data[1] == 0x8B {
		return archiveFormatTarGz, true
	}
	if strings.HasSuffix(strings.ToLower(path), ".tar") {
		return archiveFormatTar, true
	}
	return 0, false
}

func chooseImageIndex(total int, index *int, path string, randIntn func(int) int) (Selection, error) {
	if total == 0 {
		return Selection{}, fmt.Errorf("no images found in archive %s", path)
	}
	if index != nil {
		if *index <= total {
			return Selection{Index: *index - 1}, nil
		}
		return Selection{
			Index:   total - 1,
			Warning: fmt.Sprintf("warning: index %d out of range for archive %s, showing last item %d", *index, path, total),
		}, nil
	}
	return Selection{Index: randIntn(total)}, nil
}

func defaultRandIntn(n int) int {
	return randIntN(n)
}
