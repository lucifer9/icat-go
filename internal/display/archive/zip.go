package archive

import (
	"archive/zip"

	"github.com/lucifer9/icat-go/internal/imgutil"
)

func readZIPImageBytes(path string, index *int, randIntn func(int) int) ([]byte, string, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()

	imageFiles := make([]*zip.File, 0, len(reader.File))
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || !hasImageExtension(file.Name) {
			continue
		}
		imageFiles = append(imageFiles, file)
	}

	selection, err := chooseImageIndex(len(imageFiles), index, path, randIntn)
	if err != nil {
		return nil, "", err
	}

	rc, err := imageFiles[selection.Index].Open()
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()

	data, err := imgutil.ReadLimited(rc)
	return data, selection.Warning, err
}
