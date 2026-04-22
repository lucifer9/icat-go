package archive

import (
	"fmt"
	"os"

	"github.com/bodgit/sevenzip"
	"github.com/lucifer9/icat-go/internal/imgutil"
)

func readSevenZipImageBytes(path string, index *int, randIntn func(int) int) ([]byte, string, error) {
	reader, err := sevenzip.OpenReader(path)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()

	imageFiles := make([]*sevenzip.File, 0, len(reader.File))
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
	if imageFiles[selection.Index].UncompressedSize > uint64(imgutil.MaxInputBytes) {
		return nil, "", fmt.Errorf("archive entry exceeds size limit")
	}

	rc, err := imageFiles[selection.Index].Open()
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()

	data, err := imgutil.ReadLimited(rc)
	return data, selection.Warning, err
}

func sevenZipStreamCounts(path string) (map[int]int, error) {
	reader, err := sevenzip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	counts := make(map[int]int)
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || !hasImageExtension(file.Name) {
			continue
		}
		counts[file.Stream]++
	}
	return counts, nil
}

func openSevenZipReader(path string) (*sevenzip.ReadCloser, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	return sevenzip.OpenReader(path)
}
