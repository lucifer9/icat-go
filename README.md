# icat-go

Go rewrite of `icat`, a terminal image viewer using the Kitty graphics protocol.

## Features

- PNG, JPEG, BMP, WebP, TIFF, GIF first-frame display
- PDF text extraction with embedded image fallback
- ZIP, TAR, 7z, and RAR archive image browsing
- Markdown rendering, including CJK font discovery and paged output
- tmux passthrough with unicode placeholders
- Fit-to-width scaling
- Stdin and file input

## Requirements

- Go 1.26+
- Kitty graphics protocol compatible terminal
- tmux 3.3+ for passthrough support

The Go implementation is intended to build without cgo.

## Build

From this directory:

```bash
CGO_ENABLED=0 go build -o icat ./cmd/icat
```

This writes the binary to `./icat`.

## Test

```bash
CGO_ENABLED=0 go test ./...
```

Tests generate their own fixtures and do not require sample files in the repository root. RAR archive tests run only when `rar` is available in `PATH` or `ICAT_RAR` points to the binary.

## Usage

```bash
# Display an image
./icat image.png

# Multiple files
./icat '*.jpg'

# Stdin
cat photo.png | ./icat

# PDF
./icat document.pdf
./icat -p 2 document.pdf

# Archive
./icat photos.zip
./icat -p 3 photos.zip

# Markdown
./icat README.md
./icat --md-font-size 20 README.md
cat README.md | ./icat --markdown
```

## Markdown Notes

Markdown uses an 18pt base font size by default. Override it with `--md-font-size N` or `--markdown-font-size N`.

For CJK text, the renderer searches user fonts before system fonts and prefers PingFang or Noto Sans CJK when available.

## Layout

- `cmd/icat`: CLI entry point
- `internal/display`: image, PDF, Markdown, and archive display pipeline
- `internal/imgutil`: image decoding, scaling, and PNG encoding helpers
- `internal/kitty`: Kitty graphics protocol output
- `internal/term`: terminal and tmux helpers
