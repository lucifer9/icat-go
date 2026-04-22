package imgutil

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"io"
	"math"
	"os"

	"github.com/gameparrot/fastpng"
	"github.com/klauspost/compress/zlib"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	MaxInputBytes = 256 * 1024 * 1024
	MaxPixels     = 100_000_000
	MaxRGBABytes  = 512 * 1024 * 1024
	pngFilterNone = 0
	pngFilterSub  = 1
)

var (
	pngMagic         = [8]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	ErrInputTooLarge = fmt.Errorf("input exceeds %d MiB limit", MaxInputBytes/(1024*1024))
	ErrNotRegular    = errors.New("input path is not a regular file")
)

func IsPNG(data []byte) bool {
	return len(data) >= len(pngMagic) && bytes.Equal(data[:len(pngMagic)], pngMagic[:])
}

func PNGDimensions(data []byte) (uint32, uint32, bool) {
	if len(data) < 24 || !bytes.Equal(data[12:16], []byte("IHDR")) {
		return 0, 0, false
	}
	w := uint32(data[16])<<24 | uint32(data[17])<<16 | uint32(data[18])<<8 | uint32(data[19])
	h := uint32(data[20])<<24 | uint32(data[21])<<16 | uint32(data[22])<<8 | uint32(data[23])
	if w == 0 || h == 0 {
		return 0, 0, false
	}
	return w, h, true
}

func CheckLimits(w, h uint32) bool {
	if w == 0 || h == 0 {
		return false
	}
	pixels := uint64(w) * uint64(h)
	if pixels > MaxPixels {
		return false
	}
	return pixels*4 <= MaxRGBABytes
}

func ReadSource(path string) ([]byte, error) {
	if path == "" {
		return ReadLimited(os.Stdin)
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	if info.Size() > int64(MaxInputBytes) {
		return nil, ErrInputTooLarge
	}

	return readLimitedTrusted(file, info.Size())
}

func ReadLimited(r io.Reader) ([]byte, error) {
	return readLimitedInner(r, -1)
}

func readLimitedTrusted(r io.Reader, sizeHint int64) ([]byte, error) {
	return readLimitedInner(r, sizeHint)
}

func readLimitedInner(r io.Reader, sizeHint int64) ([]byte, error) {
	capacity := 0
	if sizeHint > 0 {
		capacity = minInt64(sizeHint, MaxInputBytes)
	}

	buf := bytes.NewBuffer(make([]byte, 0, capacity))
	limited := &io.LimitedReader{R: r, N: int64(MaxInputBytes) + 1}
	if _, err := buf.ReadFrom(limited); err != nil {
		return nil, err
	}
	if buf.Len() > MaxInputBytes {
		return nil, ErrInputTooLarge
	}
	return buf.Bytes(), nil
}

func DecodeWithLimits(data []byte) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("could not read image dimensions: %w", err)
	}
	if !CheckLimits(uint32(config.Width), uint32(config.Height)) {
		return nil, fmt.Errorf("image dimensions %dx%d exceed limits", config.Width, config.Height)
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("image decode failed: %w", err)
	}
	return img, nil
}

func Scale(src image.Image, dstW, dstH uint32) image.Image {
	src = scaleSource(src)
	dst := image.NewRGBA(image.Rect(0, 0, int(dstW), int(dstH)))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)
	return dst
}

func scaleSource(src image.Image) image.Image {
	switch s := src.(type) {
	case *image.RGBA, *image.NRGBA:
		return src
	case *image.Paletted:
		return palettedToRGBA(s)
	}

	rgba := image.NewRGBA(src.Bounds())
	stddraw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, stddraw.Src)
	return rgba
}

func palettedToRGBA(src *image.Paletted) *image.RGBA {
	bounds := src.Bounds()
	rgba := image.NewRGBA(bounds)
	if len(src.Palette) == 0 {
		return rgba
	}

	palette := make([]color.RGBA, len(src.Palette))
	for i, c := range src.Palette {
		palette[i] = color.RGBAModel.Convert(c).(color.RGBA)
	}

	width := bounds.Dx()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		srcRow := (y - bounds.Min.Y) * src.Stride
		dstRow := (y - bounds.Min.Y) * rgba.Stride
		for x := 0; x < width; x++ {
			c := palette[src.Pix[srcRow+x]]
			o := dstRow + x*4
			rgba.Pix[o+0] = c.R
			rgba.Pix[o+1] = c.G
			rgba.Pix[o+2] = c.B
			rgba.Pix[o+3] = c.A
		}
	}
	return rgba
}

func FitToWidth(imgW, imgH, maxPixelWidth uint32) (uint32, uint32) {
	if imgW <= maxPixelWidth {
		return imgW, imgH
	}
	scale := float64(maxPixelWidth) / float64(imgW)
	newW := uint32(math.Round(float64(imgW) * scale))
	newH := uint32(math.Round(float64(imgH) * scale))
	return maxUint32(newW, 1), maxUint32(newH, 1)
}

func EncodePNG(img image.Image) ([]byte, error) {
	if rgba, ok := img.(*image.RGBA); ok && rgba.Opaque() {
		return encodeOpaqueRGBPNG(rgba, pngFilterSub)
	}

	return encodePNGFast(img)
}

func encodePNGFast(img image.Image) ([]byte, error) {
	bounds := img.Bounds()
	estimated := minInt(bounds.Dx()*bounds.Dy()*4, 16*1024*1024)
	buf := bytes.NewBuffer(make([]byte, 0, estimated))
	encoder := fastpng.Encoder{CompressionLevel: fastpng.BestSpeed}
	if err := encoder.Encode(buf, img); err != nil {
		return nil, fmt.Errorf("PNG encode failed: %w", err)
	}
	return buf.Bytes(), nil
}

func encodeOpaqueRGBPNG(img *image.RGBA, filter byte) ([]byte, error) {
	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	var out bytes.Buffer
	out.Grow(minInt(width*height*3, 16*1024*1024))
	out.WriteString("\x89PNG\r\n\x1a\n")

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8
	ihdr[9] = 2
	writePNGChunk(&out, "IHDR", ihdr[:])

	var compressed bytes.Buffer
	compressed.Grow(minInt(width*height*3, 16*1024*1024))
	zw, err := zlib.NewWriterLevel(&compressed, zlib.BestSpeed)
	if err != nil {
		return nil, fmt.Errorf("PNG encode failed: %w", err)
	}

	row := make([]byte, 1+width*3)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		row[0] = filter
		src := img.Pix[img.PixOffset(bounds.Min.X, y):img.PixOffset(bounds.Max.X, y)]
		dst := row[1:]
		switch filter {
		case pngFilterNone:
			for i, j := 0, 0; i < len(dst); i, j = i+3, j+4 {
				dst[i+0] = src[j+0]
				dst[i+1] = src[j+1]
				dst[i+2] = src[j+2]
			}
		case pngFilterSub:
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
		default:
			return nil, fmt.Errorf("PNG encode failed: unsupported filter %d", filter)
		}
		if _, err := zw.Write(row); err != nil {
			return nil, fmt.Errorf("PNG encode failed: %w", err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("PNG encode failed: %w", err)
	}

	writePNGChunk(&out, "IDAT", compressed.Bytes())
	writePNGChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}

func writePNGChunk(w *bytes.Buffer, name string, data []byte) {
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

func minInt64(a int64, b int) int {
	if a < int64(b) {
		return int(a)
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxUint32(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}
