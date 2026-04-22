package display

import (
	"errors"
	"fmt"

	"github.com/lucifer9/icat-go/internal/imgutil"
	"github.com/lucifer9/icat-go/internal/kitty"
	"github.com/lucifer9/icat-go/internal/term"
)

var errInvalidPNG = errors.New("invalid PNG data")

type preparedImage struct {
	pngData []byte
	width   uint32
	height  uint32
}

func Image(path string, ts term.Size, tmux bool) error {
	raw, err := imgutil.ReadSource(path)
	if err != nil {
		label := path
		if label == "" {
			label = "<stdin>"
		}
		return fmt.Errorf("failed to read image %s: %w", label, err)
	}
	return encodeAndSend(raw, ts, tmux)
}

func ImageFromBytes(data []byte, ts term.Size, tmux bool) error {
	return encodeAndSend(data, ts, tmux)
}

func encodeAndSend(raw []byte, ts term.Size, tmux bool) error {
	prepared, err := prepareImage(raw, ts.PixelWidth)
	if err != nil {
		return err
	}
	return kitty.SendStaticImage(prepared.pngData, prepared.width, prepared.height, ts, tmux)
}

func prepareImage(raw []byte, maxPixelWidth uint32) (preparedImage, error) {
	if imgutil.IsPNG(raw) {
		w, h, ok := imgutil.PNGDimensions(raw)
		if !ok {
			return preparedImage{}, errInvalidPNG
		}
		if !imgutil.CheckLimits(w, h) {
			return preparedImage{}, fmt.Errorf("image too large")
		}
		scaledW, scaledH := imgutil.FitToWidth(w, h, maxPixelWidth)
		if scaledW == w && scaledH == h {
			return preparedImage{pngData: raw, width: w, height: h}, nil
		}
	}

	img, err := imgutil.DecodeWithLimits(raw)
	if err != nil {
		return preparedImage{}, fmt.Errorf("failed to decode image: %w", err)
	}

	bounds := img.Bounds()
	w := uint32(bounds.Dx())
	h := uint32(bounds.Dy())
	scaledW, scaledH := imgutil.FitToWidth(w, h, maxPixelWidth)
	if scaledW != w || scaledH != h {
		img = imgutil.Scale(img, scaledW, scaledH)
	}

	pngData, err := imgutil.EncodePNG(img)
	if err != nil {
		return preparedImage{}, fmt.Errorf("failed to encode PNG: %w", err)
	}
	return preparedImage{pngData: pngData, width: scaledW, height: scaledH}, nil
}

func PrepareImageForBenchmark(raw []byte, maxPixelWidth uint32) (preparedImage, error) {
	return prepareImage(raw, maxPixelWidth)
}
