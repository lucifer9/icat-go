package kitty

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"

	"github.com/lucifer9/icat-go/internal/term"
)

const (
	PlaceholderChar = '\U0010EEEE'
	ChunkSize       = 4096
	rawChunkSize    = ChunkSize / 4 * 3
	stdoutBufSize   = 128 * 1024
)

func GenerateImageID() uint32 {
	for {
		var buf [4]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return 0x01010101
		}
		id := binary.LittleEndian.Uint32(buf[:])
		if id == 0 || id&0xFF000000 == 0 || id&0x00FFFF00 == 0 {
			continue
		}
		return id
	}
}

func SendStaticImage(pngData []byte, imgW, imgH uint32, ts term.Size, tmux bool) error {
	stdout := bufio.NewWriterSize(os.Stdout, stdoutBufSize)
	defer stdout.Flush()

	imageID := uint32(0)
	if tmux {
		imageID = GenerateImageID()
	}

	return writeStaticImage(stdout, pngData, imgW, imgH, ts, tmux, imageID)
}

func writeStaticImage(w io.Writer, pngData []byte, imgW, imgH uint32, ts term.Size, tmux bool, imageID uint32) error {
	cols, rows := 0, 0
	if tmux {
		cellW := max(1, int(ts.PixelWidth/max(ts.Cols, 1)))
		cellH := max(1, int(ts.PixelHeight/max(ts.Rows, 1)))
		cols = int(math.Ceil(float64(imgW) / float64(cellW)))
		rows = int(math.Ceil(float64(imgH) / float64(cellH)))
		if max(cols, rows) >= len(NumberToDiacritic) {
			return fmt.Errorf("image too large for Unicode placeholders: maximum size is %dx%d cells", len(NumberToDiacritic)-1, len(NumberToDiacritic)-1)
		}
		if _, err := io.WriteString(w, "\r"); err != nil {
			return err
		}
	}

	firstHeader := "a=T,q=2,f=100,"
	if tmux {
		firstHeader = fmt.Sprintf("a=T,q=2,f=100,U=1,c=%d,r=%d,i=%d,", cols, rows, imageID)
	}

	escPrefix, escSuffix := "\x1b_G", "\x1b\\"
	if tmux {
		escPrefix, escSuffix = "\x1bPtmux;\x1b\x1b_G", "\x1b\x1b\\\x1b\\"
	}

	first := true
	b64Buf := make([]byte, 0, base64.RawStdEncoding.EncodedLen(rawChunkSize))
	for offset := 0; offset < len(pngData); offset += rawChunkSize {
		end := min(offset+rawChunkSize, len(pngData))
		chunk := pngData[offset:end]
		more := 0
		if end < len(pngData) {
			more = 1
		}

		b64Buf = b64Buf[:0]
		b64Buf = base64.RawStdEncoding.AppendEncode(b64Buf, chunk)
		if _, err := io.WriteString(w, escPrefix); err != nil {
			return err
		}
		if first {
			if _, err := io.WriteString(w, firstHeader); err != nil {
				return err
			}
			first = false
		}
		if _, err := io.WriteString(w, "m="); err != nil {
			return err
		}
		if _, err := io.WriteString(w, strconv.Itoa(more)); err != nil {
			return err
		}
		if _, err := io.WriteString(w, ";"); err != nil {
			return err
		}
		if _, err := w.Write(b64Buf); err != nil {
			return err
		}
		if _, err := io.WriteString(w, escSuffix); err != nil {
			return err
		}
	}

	if tmux {
		if err := writeUnicodePlaceholders(w, imageID, cols, rows); err != nil {
			return err
		}
	}

	_, err := io.WriteString(w, "\n")
	return err
}

func writeUnicodePlaceholders(w io.Writer, imageID uint32, cols, rows int) error {
	if cols < 0 || rows < 0 || max(cols, rows) >= len(NumberToDiacritic) {
		return fmt.Errorf("image too large for Unicode placeholders: maximum size is %dx%d cells", len(NumberToDiacritic)-1, len(NumberToDiacritic)-1)
	}
	r := (imageID >> 16) & 0xFF
	g := (imageID >> 8) & 0xFF
	b := imageID & 0xFF
	idIdx := (imageID >> 24) & 0xFF

	idDiac := NumberToDiacritic[0]
	if int(idIdx) < len(NumberToDiacritic) {
		idDiac = NumberToDiacritic[idIdx]
	}

	var buf bytes.Buffer
	buf.Grow(32 + rows*(cols*16+4) + 8)
	_, _ = fmt.Fprintf(&buf, "\x1b[38:2:%d:%d:%dm", r, g, b)

	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			buf.WriteRune(PlaceholderChar)
			buf.WriteRune(NumberToDiacritic[row])
			buf.WriteRune(NumberToDiacritic[col])
			buf.WriteRune(idDiac)
		}
		if row < rows-1 {
			buf.WriteString("\n\r")
		}
	}

	buf.WriteString("\x1b[39m")
	_, err := w.Write(buf.Bytes())
	return err
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max[T ~int | ~uint32](a, b T) T {
	if a > b {
		return a
	}
	return b
}
