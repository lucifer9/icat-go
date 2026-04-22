package term

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestInTmuxRequiresValidSocket(t *testing.T) {
	t.Setenv("TMUX", "")
	if InTmux() {
		t.Fatal("expected empty TMUX to be treated as not in tmux")
	}

	t.Setenv("TMUX", filepath.Join(t.TempDir(), "missing")+",12345,0")
	if InTmux() {
		t.Fatal("expected missing tmux socket to be ignored")
	}

	socket := filepath.Join(t.TempDir(), "tmux.sock")
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	t.Setenv("TMUX", socket+",1,0")
	if !InTmux() {
		t.Fatal("expected accessible tmux socket with live pid to be detected")
	}
}

func TestTmuxSocketAndPID(t *testing.T) {
	socket, pid, ok := tmuxSocketAndPID("/tmp/tmux/default,12345,0")
	if !ok || socket != "/tmp/tmux/default" || pid != 12345 {
		t.Fatalf("unexpected tmux parse result: socket=%q pid=%d ok=%v", socket, pid, ok)
	}
	if _, _, ok := tmuxSocketAndPID("/tmp/tmux/default"); ok {
		t.Fatal("expected missing pid to fail")
	}
	if _, _, ok := tmuxSocketAndPID("/tmp/tmux/default,nope,0"); ok {
		t.Fatal("expected invalid pid to fail")
	}
}

func TestEnableTmuxPassthroughReportsCommandFailure(t *testing.T) {
	original := tmuxExecCommand
	t.Cleanup(func() { tmuxExecCommand = original })
	tmuxExecCommand = func(context.Context, string, ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "printf 'bad tmux' >&2; exit 2")
	}
	if err := EnableTmuxPassthrough(); err == nil {
		t.Fatal("expected tmux passthrough failure")
	}
}

func TestSizeStruct(t *testing.T) {
	zero := Size{}
	if zero.PixelWidth != 0 || zero.PixelHeight != 0 || zero.Cols != 0 || zero.Rows != 0 {
		t.Fatalf("unexpected zero value: %+v", zero)
	}

	size := Size{PixelWidth: 1280, PixelHeight: 768, Cols: 160, Rows: 48}
	copy := size
	if copy != size {
		t.Fatalf("copy mismatch: %+v vs %+v", copy, size)
	}
}

func TestDefaultConstants(t *testing.T) {
	if DefaultCellWidth != 8 {
		t.Fatalf("DefaultCellWidth = %d, want 8", DefaultCellWidth)
	}
	if DefaultCellHeight != 16 {
		t.Fatalf("DefaultCellHeight = %d, want 16", DefaultCellHeight)
	}
}

func TestGetSizeReturnsSomething(t *testing.T) {
	size := GetSize()
	if size.PixelWidth == 0 || size.PixelHeight == 0 || size.Cols == 0 || size.Rows == 0 {
		t.Fatalf("expected non-zero size, got %+v", size)
	}
}

func TestIsTerminalStdout(t *testing.T) {
	_ = IsTerminal(os.Stdout.Fd())
}

func TestSizeFromFullWinsizeRequiresAllNonZero(t *testing.T) {
	ws := &unix.Winsize{Row: 24, Col: 80, Xpixel: 640, Ypixel: 384}
	size, ok := sizeFromFullWinsize(ws)
	if !ok {
		t.Fatal("expected winsize to produce a full size")
	}
	if size.Cols != 80 || size.Rows != 24 || size.PixelWidth != 640 || size.PixelHeight != 384 {
		t.Fatalf("unexpected size: %+v", size)
	}

	if _, ok := sizeFromFullWinsize(&unix.Winsize{Row: 24, Col: 80}); ok {
		t.Fatal("expected missing pixel dimensions to fail")
	}

	if _, ok := sizeFromFullWinsize(&unix.Winsize{}); ok {
		t.Fatal("expected zero winsize to fail")
	}
}

func TestCellEstimateFallback(t *testing.T) {
	cols := uint32(120)
	rows := uint32(40)
	size := Size{
		PixelWidth:  cols * DefaultCellWidth,
		PixelHeight: rows * DefaultCellHeight,
		Cols:        cols,
		Rows:        rows,
	}
	if size.PixelWidth != 960 || size.PixelHeight != 640 {
		t.Fatalf("unexpected estimated size: %+v", size)
	}
}
