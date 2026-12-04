package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/cx/kitten-meta/internal/paths"
)

type trayManager struct {
	paths    paths.Paths
	mu       sync.Mutex
	cmd      *exec.Cmd
	done     chan struct{}
	logf     *os.File
	stopping bool
}

func (t *trayManager) Start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopping = false
	if t.cmd != nil && t.cmd.Process != nil && t.cmd.ProcessState == nil {
		return nil
	}
	bin := findTrayBinary(t.paths)
	if bin == "" {
		return fmt.Errorf("找不到 kitten-meta-tray，可运行 make build")
	}
	if t.logf == nil {
		f, err := os.OpenFile(t.paths.TrayLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			t.logf = f
		}
	}
	cmd := exec.Command(bin,
		"--socket", t.paths.Socket,
		"--parent-pid", strconv.Itoa(os.Getpid()),
		"--exit-on-disconnect=true",
	)
	if t.logf != nil {
		cmd.Stdout = t.logf
		cmd.Stderr = t.logf
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动托盘程序：%w", err)
	}
	t.cmd = cmd
	t.done = make(chan struct{})
	done := t.done
	go func() {
		_ = cmd.Wait()
		close(done)
		t.mu.Lock()
		if t.cmd != cmd {
			t.mu.Unlock()
			return
		}
		t.cmd = nil
		if t.done == done {
			t.done = nil
		}
		stopping := t.stopping
		t.mu.Unlock()
		if stopping {
			return
		}
		// The tray can start before Cinnamon's StatusNotifierWatcher at
		// login, or crash later. Keep a companion process alive while the
		// daemon is running instead of silently losing the icon.
		time.Sleep(5 * time.Second)
		t.mu.Lock()
		retry := !t.stopping
		t.mu.Unlock()
		if retry {
			if err := t.Start(); err != nil {
				// Write to the tray log rather than the daemon log; the
				// manager itself has no logger.
				if t.logf != nil {
					fmt.Fprintf(t.logf, "重启托盘失败：%v\n", err)
				}
			}
		}
	}()
	return nil
}

func (t *trayManager) Stop() {
	t.mu.Lock()
	t.stopping = true
	cmd := t.cmd
	done := t.done
	t.cmd = nil
	t.done = nil
	t.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			select {
			case <-done:
			case <-time.After(time.Second):
			}
		}
	}
}

func (t *trayManager) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cmd != nil && t.cmd.Process != nil && t.cmd.ProcessState == nil
}

func findTrayBinary(p paths.Paths) string {
	for _, candidate := range p.TrayCandidates() {
		if candidate == "" {
			continue
		}
		if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return candidate
		}
	}
	if p, err := exec.LookPath("kitten-meta-tray"); err == nil {
		return p
	}
	return ""
}

func findTUI() string {
	if v := os.Getenv("KITTEN_META_TUI"); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "kitten-meta")
		if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return candidate
		}
	}
	if p, err := exec.LookPath("kitten-meta"); err == nil {
		return p
	}
	return ""
}
