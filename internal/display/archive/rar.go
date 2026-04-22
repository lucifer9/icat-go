package archive

import (
	"errors"
	"fmt"
	"io"

	"github.com/lucifer9/icat-go/internal/imgutil"
	rardecode "github.com/nwaples/rardecode/v2"
)

func readRARImageBytes(path string, index *int, randIntn func(int) int) ([]byte, string, error) {
	files, err := rardecode.List(path)
	if err != nil {
		return nil, "", err
	}

	imageFiles := make([]*rardecode.File, 0, len(files))
	for _, file := range files {
		if file.IsDir || !hasImageExtension(file.Name) {
			continue
		}
		imageFiles = append(imageFiles, file)
	}

	selection, err := chooseImageIndex(len(imageFiles), index, path, randIntn)
	if err != nil {
		return nil, "", err
	}
	target := imageFiles[selection.Index]
	if target.UnKnownSize {
		return nil, "", fmt.Errorf("archive entry size is unknown")
	}
	if target.UnPackedSize > int64(imgutil.MaxInputBytes) {
		return nil, "", fmt.Errorf("archive entry exceeds size limit")
	}

	if !target.Solid {
		rc, err := target.Open()
		if err == nil {
			defer rc.Close()
			data, err := imgutil.ReadLimited(rc)
			return data, selection.Warning, err
		}
		if !errors.Is(err, rardecode.ErrSolidOpen) {
			return nil, "", err
		}
	}

	data, err := readRARSolidImageBytes(path, selection.Index)
	return data, selection.Warning, err
}

func readRARSolidImageBytes(path string, chosen int) ([]byte, error) {
	reader, err := rardecode.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	imageCount := 0
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if header.IsDir || !hasImageExtension(header.Name) {
			continue
		}
		if header.UnKnownSize {
			return nil, fmt.Errorf("archive entry size is unknown")
		}
		if header.UnPackedSize > int64(imgutil.MaxInputBytes) {
			return nil, fmt.Errorf("archive entry exceeds size limit")
		}
		if imageCount == chosen {
			return imgutil.ReadLimited(reader)
		}
		imageCount++
	}

	return nil, fmt.Errorf("index %d out of range: archive %s has %d image(s)", chosen+1, path, imageCount)
}

func rarSolidFlags(path string) ([]bool, error) {
	files, err := rardecode.List(path)
	if err != nil {
		return nil, err
	}
	flags := make([]bool, 0, len(files))
	for _, file := range files {
		if file.IsDir || !hasImageExtension(file.Name) {
			continue
		}
		flags = append(flags, file.Solid)
	}
	return flags, nil
}
