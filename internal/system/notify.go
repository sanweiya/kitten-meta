package system

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Notify sends a desktop notification, silently ignoring environments without
// a notification daemon. Use it sparingly: only for failures or for results
// the user cannot see elsewhere. Routine toggles belong in the UI state, not
// in the notification tray.
func Notify(title, body string) {
	if _, err := exec.LookPath("notify-send"); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	args := []string{"-a", "Kitten Meta", "-i", "kitten-meta", title}
	if body != "" {
		args = append(args, body)
	}
	_ = exec.CommandContext(ctx, "notify-send", args...).Run()
}

// ActivateWindow tries to raise the terminal window running the TUI.
func ActivateWindow() bool {
	if _, err := exec.LookPath("wmctrl"); err == nil {
		for _, title := range []string{"Kitten Meta", "kitten-meta"} {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := exec.CommandContext(ctx, "wmctrl", "-a", title).Run()
			cancel()
			if err == nil {
				return true
			}
		}
	}
	if _, err := exec.LookPath("xdotool"); err == nil {
		for _, title := range []string{"Kitten Meta", "kitten-meta"} {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := exec.CommandContext(ctx, "xdotool", "search", "--name", title, "windowactivate").Run()
			cancel()
			if err == nil {
				return true
			}
		}
	}
	return false
}

// OpenURI opens a URL or path with the desktop's default handler.
func OpenURI(uri string) error {
	cmd := exec.Command("xdg-open", uri)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("打开 %s 失败：%w", uri, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// OpenPath opens a file or directory.
func OpenPath(path string) error { return OpenURI(path) }

// TerminalHint returns a command that can launch the TUI in a terminal.
func TerminalHint() string {
	if term := strings.TrimSpace(os.Getenv("TERMINAL")); term != "" {
		if p, err := exec.LookPath(term); err == nil {
			return p
		}
	}
	for _, term := range []string{
		"x-terminal-emulator", "gnome-terminal", "konsole", "xfce4-terminal",
		"mate-terminal", "tilix", "terminator", "kitty", "alacritty",
		"wezterm", "foot", "ghostty", "lxterminal", "xterm",
	} {
		if p, err := exec.LookPath(term); err == nil {
			return p
		}
	}
	return ""
}

// LaunchTerminal starts a terminal emulator running bin with the given
// arguments. It is used when a desktop shortcut wants the TUI but the .desktop
// entry itself has Terminal=false (so silent start can avoid a stray window).
func LaunchTerminal(bin string, args ...string) error {
	term := TerminalHint()
	if term == "" {
		return fmt.Errorf("没有找到可用的终端模拟器")
	}
	base := filepath.Base(term)
	if resolved, err := filepath.EvalSymlinks(term); err == nil {
		base = filepath.Base(resolved)
	}
	cmd := exec.Command(term, terminalArgs(base, bin, args...)...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动终端失败：%w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// terminalArgs returns the terminal-specific argument list. Keeping this
// pure makes the wrapper case testable: Debian's x-terminal-emulator is
// usually gnome-terminal.wrapper, which ignores GNOME-style --title/--
// arguments and would otherwise open an empty terminal.
func terminalArgs(base, bin string, args ...string) []string {
	var out []string
	switch {
	case strings.Contains(base, "wrapper"):
		out = append([]string{"-T", "Kitten Meta", "-e", bin}, args...)
	case strings.HasPrefix(base, "gnome-terminal"), strings.HasPrefix(base, "mate-terminal"):
		out = append([]string{"--title=Kitten Meta", "--", bin}, args...)
	case strings.HasPrefix(base, "xfce4-terminal"):
		out = append([]string{"--title=Kitten Meta", "-x", bin}, args...)
	case strings.HasPrefix(base, "konsole"):
		out = append([]string{"-p", "tabtitle=Kitten Meta", "-e", bin}, args...)
	case strings.HasPrefix(base, "wezterm"):
		out = append([]string{"start", "--", bin}, args...)
	case strings.HasPrefix(base, "kitty"):
		out = append([]string{"--title", "Kitten Meta", bin}, args...)
	case strings.HasPrefix(base, "alacritty"), strings.HasPrefix(base, "foot"):
		out = append([]string{"--title", "Kitten Meta", "-e", bin}, args...)
	default:
		out = append([]string{"-e", bin}, args...)
	}
	return out
}

// SessionType reports x11/wayland/tty.
func SessionType() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sh", "-c", `printf %s "${XDG_SESSION_TYPE:-unknown}"`).Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}
