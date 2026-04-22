package archive

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"

	"github.com/lucifer9/icat-go/internal/imgutil"
)

type countingReader struct {
	inner io.Reader
	count uint64
	limit uint64
}

func (r *countingReader) Read(buf []byte) (int, error) {
	n, err := r.inner.Read(buf)
	r.count += uint64(n)
	if r.count > r.limit {
		return 0, fmt.Errorf("archive decompressed size exceeds limit")
	}
	return n, err
}

func readTarGzImageBytes(path string, index *int, randIntn func(int) int) ([]byte, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()

	gz, err := gzip.NewReader(file)
	if err != nil {
		return nil, "", err
	}
	defer gz.Close()

	return readTarSinglePass(&countingReader{inner: gz, limit: maxArchiveScanBytes}, index, path, randIntn)
}

func readTarImageBytes(path string, index *int, randIntn func(int) int) ([]byte, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()

	return readTarSinglePass(&countingReader{inner: file, limit: maxArchiveScanBytes}, index, path, randIntn)
}

func readTarSinglePass(r io.Reader, index *int, path string, randIntn func(int) int) ([]byte, string, error) {
	reader := tar.NewReader(r)
	imageCount := 0
	var chosenData []byte
	var lastData []byte
	requestedIndex := 0
	if index != nil {
		requestedIndex = *index
	}

	for {
		hdr, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if hdr.FileInfo().IsDir() || !hasImageExtension(hdr.Name) {
			continue
		}

		imageCount++
		if index != nil {
			data, err := imgutil.ReadLimited(reader)
			if err != nil {
				return nil, "", err
			}
			lastData = data
			if imageCount == requestedIndex {
				return data, "", nil
			}
			continue
		}

		if randIntn(imageCount) == 0 {
			data, err := imgutil.ReadLimited(reader)
			if err != nil {
				return nil, "", err
			}
			chosenData = data
		}
	}

	if index != nil {
		if imageCount == 0 {
			return nil, "", fmt.Errorf("no images found in archive %s", path)
		}
		if lastData == nil {
			return nil, "", fmt.Errorf("no images found in archive %s", path)
		}
		return lastData, fmt.Sprintf("warning: index %d out of range for archive %s, showing last item %d", *index, path, imageCount), nil
	}
	if chosenData == nil {
		return nil, "", fmt.Errorf("no images found in archive %s", path)
	}
	return chosenData, "", nil
}
