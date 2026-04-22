package term

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	xterm "golang.org/x/term"
)

var tmuxExecCommand = exec.CommandContext

const tmuxCommandTimeout = 2 * time.Second

const (
	DefaultCellWidth  uint32 = 8
	DefaultCellHeight uint32 = 16
)

type Size struct {
	PixelWidth  uint32
	PixelHeight uint32
	Cols        uint32
	Rows        uint32
}

func getWinsize(fd int) (*unix.Winsize, bool) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil {
		return nil, false
	}
	return ws, true
}

func sizeFromFullWinsize(ws *unix.Winsize) (Size, bool) {
	if ws == nil || ws.Xpixel == 0 || ws.Ypixel == 0 || ws.Col == 0 || ws.Row == 0 {
		return Size{}, false
	}

	return Size{
		PixelWidth:  uint32(ws.Xpixel),
		PixelHeight: uint32(ws.Ypixel),
		Cols:        uint32(ws.Col),
		Rows:        uint32(ws.Row),
	}, true
}

func GetSize() Size {
	var bestCols uint32
	var bestRows uint32

	probeFDs := []int{int(os.Stderr.Fd()), int(os.Stdout.Fd())}
	for _, fd := range probeFDs {
		ws, ok := getWinsize(fd)
		if !ok {
			continue
		}
		if size, ok := sizeFromFullWinsize(ws); ok {
			return size
		}
		if ws.Col > 0 && ws.Row > 0 && bestCols == 0 {
			bestCols = uint32(ws.Col)
			bestRows = uint32(ws.Row)
		}
	}

	tty, err := os.Open("/dev/tty")
	if err == nil {
		defer tty.Close()
		if ws, ok := getWinsize(int(tty.Fd())); ok {
			if size, ok := sizeFromFullWinsize(ws); ok {
				return size
			}
			if ws.Col > 0 && ws.Row > 0 && bestCols == 0 {
				bestCols = uint32(ws.Col)
				bestRows = uint32(ws.Row)
			}
		}
	}

	if bestCols > 0 && bestRows > 0 {
		return Size{
			PixelWidth:  bestCols * DefaultCellWidth,
			PixelHeight: bestRows * DefaultCellHeight,
			Cols:        bestCols,
			Rows:        bestRows,
		}
	}

	return Size{
		PixelWidth:  640,
		PixelHeight: 384,
		Cols:        80,
		Rows:        24,
	}
}

func InTmux() bool {
	socket, pid, ok := tmuxSocketAndPID(os.Getenv("TMUX"))
	if !ok {
		return false
	}
	if unix.Access(socket, unix.R_OK|unix.W_OK) != nil {
		return false
	}
	err := unix.Kill(pid, 0)
	return err == nil || err == unix.EPERM
}

func EnableTmuxPassthrough() error {
	ctx, cancel := context.WithTimeout(context.Background(), tmuxCommandTimeout)
	defer cancel()
	cmd := tmuxExecCommand(ctx, "tmux", "set", "-p", "allow-passthrough", "on")
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("failed to enable tmux passthrough: tmux command timed out")
	}
	if err != nil {
		msg := strings.TrimSpace(string(output))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("failed to enable tmux passthrough: %s", msg)
	}
	return nil
}

func tmuxSocketAndPID(value string) (string, int, bool) {
	socket, rest, ok := strings.Cut(value, ",")
	if !ok || socket == "" {
		return "", 0, false
	}
	pidText, _, _ := strings.Cut(rest, ",")
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid <= 0 {
		return "", 0, false
	}
	return socket, pid, true
}

func IsTerminal(fd uintptr) bool {
	return xterm.IsTerminal(int(fd))
}

func ReadInteractiveLine(prompt string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer tty.Close()
	if prompt != "" {
		if _, err := tty.WriteString(prompt); err != nil {
			return "", err
		}
	}
	reader := bufio.NewReader(tty)
	line, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return line, nil
}
