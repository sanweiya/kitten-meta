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

	"github.com/sanweiya/kitten-meta/internal/paths"
)

const (
	defaultTrayMinUptime   = 15 * time.Second
	defaultTrayBaseBackoff = 2 * time.Second
	defaultTrayMaxFailures = 5
)

type trayManager struct {
	paths       paths.Paths
	onGiveUp    func(error)
	minUptime   time.Duration
	baseBackoff time.Duration
	maxFailures int

	mu       sync.Mutex
	cmd      *exec.Cmd
	done     chan struct{}
	logw     *paths.RotatingWriter
	stopping bool
	failures int
}

func (t *trayManager) Start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failures = 0
	return t.startLocked()
}

func (t *trayManager) startLocked() error {
	t.stopping = false
	if t.cmd != nil && t.cmd.Process != nil && t.done != nil {
		return nil
	}
	bin := findTrayBinary(t.paths)
	if bin == "" {
		return fmt.Errorf("找不到 kitten-meta-tray，可运行 make build")
	}
	if t.logw == nil {
		if rw, err := paths.OpenRotatingWriter(t.paths.TrayLog, 2<<20); err == nil {
			t.logw = rw
		}
	}
	cmd := exec.Command(bin,
		"--socket", t.paths.Socket,
		"--parent-pid", strconv.Itoa(os.Getpid()),
		"--exit-on-disconnect=true",
	)
	if t.logw != nil {
		cmd.Stdout = t.logw
		cmd.Stderr = t.logw
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动托盘程序：%w", err)
	}
	startedAt := time.Now()
	t.cmd = cmd
	t.done = make(chan struct{})
	done := t.done
	go t.watch(cmd, done, startedAt)
	return nil
}

func (t *trayManager) watch(cmd *exec.Cmd, done chan struct{}, startedAt time.Time) {
	waitErr := cmd.Wait()
	close(done)

	minUptime := t.minUptime
	if minUptime <= 0 {
		minUptime = defaultTrayMinUptime
	}
	baseBackoff := t.baseBackoff
	if baseBackoff <= 0 {
		baseBackoff = defaultTrayBaseBackoff
	}
	maxFailures := t.maxFailures
	if maxFailures <= 0 {
		maxFailures = defaultTrayMaxFailures
	}

	t.mu.Lock()
	if t.cmd != cmd {
		t.mu.Unlock()
		return
	}
	t.cmd = nil
	if t.done == done {
		t.done = nil
	}
	if t.stopping {
		t.mu.Unlock()
		return
	}
	if time.Since(startedAt) >= minUptime {
		t.failures = 0
	} else {
		t.failures++
	}
	failures := t.failures
	logw := t.logw
	onGiveUp := t.onGiveUp
	t.mu.Unlock()

	if failures >= maxFailures {
		err := fmt.Errorf("托盘连续 %d 次快速退出（%v）", failures, waitErr)
		if logw != nil {
			fmt.Fprintf(logw, "%v，停止自动重试\n", err)
		}
		if onGiveUp != nil {
			onGiveUp(err)
		}
		return
	}

	for {
		shift := max(0, failures-1)
		if shift > 3 {
			shift = 3
		}
		delay := baseBackoff << shift
		// Wait with backoff before respawning so a slow SNI watcher at login has
		// time to initialize without looping infinitely when SNI is unavailable.
		time.Sleep(delay)

		t.mu.Lock()
		if t.stopping {
			t.mu.Unlock()
			return
		}
		err := t.startLocked()
		if err == nil {
			t.mu.Unlock()
			return
		}
		t.failures++
		failures = t.failures
		logw = t.logw
		onGiveUp = t.onGiveUp
		t.mu.Unlock()

		if logw != nil {
			fmt.Fprintf(logw, "重启托盘失败：%v\n", err)
		}
		if failures >= maxFailures {
			giveUpErr := fmt.Errorf("托盘连续 %d 次重启失败（%v）", failures, err)
			if logw != nil {
				fmt.Fprintf(logw, "%v，停止自动重试\n", giveUpErr)
			}
			if onGiveUp != nil {
				onGiveUp(giveUpErr)
			}
			return
		}
	}
}

func (t *trayManager) Stop() {
	t.mu.Lock()
	t.stopping = true
	cmd := t.cmd
	done := t.done
	t.cmd = nil
	t.done = nil
	t.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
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
	t.mu.Lock()
	if t.logw != nil && t.cmd == nil {
		_ = t.logw.Close()
		t.logw = nil
	}
	t.mu.Unlock()
}

func (t *trayManager) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cmd != nil && t.cmd.Process != nil && t.done != nil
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
