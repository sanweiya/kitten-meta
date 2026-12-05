// Package app is the terminal front-end. It starts/attaches to the long-lived
// kitten-meta-daemon; closing the terminal only closes this UI.
package app

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/controller"
	"github.com/cx/kitten-meta/internal/ipc"
	"github.com/cx/kitten-meta/internal/paths"
	"github.com/cx/kitten-meta/internal/system"
	"github.com/cx/kitten-meta/internal/tui"
	"github.com/cx/kitten-meta/internal/version"
)

// Options are command-line options.
type Options struct {
	Page    string
	Desktop bool
	NoTray  bool
	Show    bool
	Socket  string
	Debug   bool
	Version bool
	NoColor bool
}

// Run starts the TUI and blocks until the terminal UI exits. The daemon, core
// and tray keep running afterwards.
func Run(opts Options) error {
	p := paths.Resolve()
	if opts.Socket != "" {
		p = p.WithSocket(opts.Socket)
		_ = os.Setenv("KITTEN_META_SOCKET", opts.Socket)
	}
	if err := p.Ensure(); err != nil {
		return err
	}
	if opts.Desktop {
		return runDesktop(p, opts)
	}
	ignoredNoColor := false
	if opts.NoColor {
		_ = os.Setenv("NO_COLOR", "1")
	} else {
		if os.Getenv("NO_COLOR") != "" {
			_ = os.Unsetenv("NO_COLOR")
			ignoredNoColor = true
		}
		if os.Getenv("CLICOLOR") == "0" {
			_ = os.Unsetenv("CLICOLOR")
		}
	}

	lock, err := acquireTUILock(p)
	if err != nil {
		if !paths.IsLockContention(err) {
			return fmt.Errorf("获取 TUI 文件锁失败：%w", err)
		}
		// Another TUI owns the terminal UI. Wake it and optionally switch page.
		if opts.Page != "" && ipc.WaitForServer(p.Socket) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = ipc.SendCommand(ctx, p.Socket, ipc.CmdPage, map[string]any{"page": opts.Page})
			cancel()
		}
		system.ActivateWindow()
		fmt.Println("Kitten Meta TUI 已在运行；后台内核与托盘不受影响。")
		return nil
	}
	defer func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
	}()
	logWriter := setupLogging(p, opts.Debug)
	if logWriter != nil {
		defer func() {
			log.SetOutput(os.Stderr)
			_ = logWriter.Close()
		}()
	}
	if ignoredNoColor {
		log.Printf("已忽略环境中的 NO_COLOR（使用 --no-color 可关闭颜色）")
	}

	if err := ensureDaemon(p, opts); err != nil {
		return err
	}
	remote, err := controller.NewRemote(p.Socket)
	if err != nil {
		return err
	}
	defer remote.Close()

	model := tui.New(tui.Options{
		Controller:  remote,
		Paths:       p,
		InitialPage: opts.Page,
		OnPage: func(id string) {
			go func() { _ = remote.SetPage(id) }()
		},
	})
	program := tea.NewProgram(model,
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)
	log.Printf("%s %s TUI 启动（后台服务已连接）", version.AppName, version.Version)
	_, runErr := program.Run()
	log.Printf("TUI 已退出：%v", runErr)
	return nil
}

// runDesktop implements the .desktop entry. The entry itself is Terminal=false
// so that "silent start" can avoid opening any window; when silent start is
// off, this process opens a terminal running the real TUI.
func runDesktop(p paths.Paths, opts Options) error {
	if err := ensureDaemon(p, opts); err != nil {
		system.Notify("Kitten Meta 启动失败", err.Error())
		return err
	}
	silent, err := desktopSilentStart(p)
	if err != nil {
		system.Notify("Kitten Meta 启动失败", "读取设置失败："+err.Error())
		return err
	}
	if !desktopShouldOpenTUI(opts.Page, opts.Show, silent) {
		// Silent start never creates a TUI, but if one is already open it is
		// still useful to raise that window instead of doing nothing.
		focusExistingTUI(p, "")
		return nil
	}
	if focusExistingTUI(p, opts.Page) {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		system.Notify("Kitten Meta 启动失败", "无法定位主程序："+err.Error())
		return err
	}
	var args []string
	if opts.Socket != "" {
		args = append(args, "--socket="+opts.Socket)
	}
	if opts.Page != "" {
		args = append(args, "--page="+opts.Page)
	}
	if err := system.LaunchTerminal(exe, args...); err != nil {
		system.Notify("Kitten Meta 启动失败", err.Error())
		return err
	}
	return nil
}

func desktopSilentStart(p paths.Paths) (bool, error) {
	if p.Socket != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var remote config.Settings
		err := ipc.CallCommand(ctx, p.Socket, "settings", nil, &remote)
		cancel()
		if err == nil {
			return remote.SilentStart, nil
		}
	}
	st, err := config.LoadSettings(p.Settings)
	if err != nil {
		return false, err
	}
	return st.Snapshot().SilentStart, nil
}

func desktopShouldOpenTUI(page string, show, silent bool) bool {
	return show || page != "" || !silent
}

// focusExistingTUI returns true when another TUI already holds the UI lock.
// It then raises that window and optionally switches its page.
func focusExistingTUI(p paths.Paths, page string) bool {
	f, err := os.OpenFile(p.TUILock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if page != "" && ipc.WaitForServer(p.Socket) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = ipc.SendCommand(ctx, p.Socket, ipc.CmdPage, map[string]any{"page": page})
			cancel()
		}
		system.ActivateWindow()
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func acquireTUILock(p paths.Paths) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(p.TUILock), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p.TUILock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	_ = f.Sync()
	return f, nil
}

func ensureDaemon(p paths.Paths, opts Options) error {
	if ipc.WaitForServer(p.Socket) {
		return nil
	}
	bin := findDaemonBinary()
	if bin == "" {
		return fmt.Errorf("找不到 kitten-meta-daemon，请先运行 make build")
	}
	bootLog, err := os.CreateTemp(p.Runtime, "daemon-boot-*.log")
	if err != nil {
		return fmt.Errorf("创建后台启动日志失败：%w", err)
	}
	bootPath := bootLog.Name()
	defer func() {
		_ = bootLog.Close()
		_ = os.Remove(bootPath)
	}()
	args := []string{"--socket", p.Socket}
	if opts.NoTray {
		args = append(args, "--no-tray")
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdout = bootLog
	cmd.Stderr = bootLog
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动后台服务失败：%w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if ipc.WaitForServer(p.Socket) {
			log.Printf("后台服务已启动（pid=%d）", cmd.Process.Pid)
			return nil
		}
		select {
		case err := <-done:
			if err == nil {
				// Lost the startup race cleanly to another daemon still
				// initializing its socket; keep waiting until deadline.
				done = nil
				continue
			}
			if ipc.WaitForServer(p.Socket) {
				return nil
			}
			detail := tailFile(bootPath, 8)
			if detail == "" {
				detail = tailFile(p.DaemonLog, 8)
			}
			return fmt.Errorf("后台服务启动失败：%v\n%s", err, detail)
		case <-time.After(80 * time.Millisecond):
		}
	}
	if ipc.WaitForServer(p.Socket) {
		return nil
	}
	detail := tailFile(bootPath, 8)
	if detail == "" {
		detail = tailFile(p.DaemonLog, 8)
	}
	return fmt.Errorf("后台服务在 8 秒内未就绪\n%s", detail)
}

func findDaemonBinary() string {
	if v := os.Getenv("KITTEN_META_DAEMON"); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, candidate := range []string{
			filepath.Join(dir, "kitten-meta-daemon"),
			filepath.Join(dir, "..", "bin", "kitten-meta-daemon"),
		} {
			if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
				return candidate
			}
		}
	}
	if p, err := exec.LookPath("kitten-meta-daemon"); err == nil {
		return p
	}
	return ""
}

func setupLogging(p paths.Paths, debug bool) *paths.RotatingWriter {
	rw, err := paths.OpenRotatingWriter(p.TUILog, 2<<20)
	if err != nil {
		fmt.Fprintf(os.Stderr, "kitten-meta: 初始化 TUI 日志失败：%v\n", err)
		return nil
	}
	if debug {
		log.SetOutput(io.MultiWriter(os.Stderr, rw))
	} else {
		log.SetOutput(rw)
	}
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	return rw
}

func tailFile(path string, n int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
