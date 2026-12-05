// Package paths resolves the XDG locations used by Kitten Meta.
package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
)

// Paths is the complete set of runtime and configuration locations.
type Paths struct {
	Data       string
	Config     string
	Cache      string
	Runtime    string
	Profiles   string
	Logs       string
	Bin        string
	Geo        string
	State      string
	Settings   string
	ProfileIdx string
	RunConfig  string
	CoreLog    string
	AppLog     string
	CorePID    string
	Socket     string
	TrayLog    string
	DaemonLog  string
	TUILog     string
	TUILock    string
	DaemonPID  string
	DaemonLock string
}

// Resolve builds the paths, honouring the following test/debug overrides:
//
//	KITTEN_META_HOME     data root
//	KITTEN_META_CONFIG   config root
//	KITTEN_META_RUNTIME  runtime root (socket and pid)
//	KITTEN_META_SOCKET   explicit control socket path
func Resolve() Paths {
	home, _ := os.UserHomeDir()
	data := envOr("KITTEN_META_HOME", xdg("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))+"/kitten-meta")
	cfg := envOr("KITTEN_META_CONFIG", xdg("XDG_CONFIG_HOME", filepath.Join(home, ".config"))+"/kitten-meta")
	cache := xdg("XDG_CACHE_HOME", filepath.Join(home, ".cache")) + "/kitten-meta"
	runtime := envOr("KITTEN_META_RUNTIME", "")
	if runtime == "" {
		if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" {
			runtime = filepath.Join(x, "kitten-meta")
		} else {
			runtime = filepath.Join(os.TempDir(), fmt.Sprintf("kitten-meta-%d", uid()))
		}
	}
	socket := envOr("KITTEN_META_SOCKET", filepath.Join(runtime, "control.sock"))

	p := Paths{
		Data:       data,
		Config:     cfg,
		Cache:      cache,
		Runtime:    runtime,
		Profiles:   filepath.Join(data, "profiles"),
		Logs:       filepath.Join(data, "logs"),
		Bin:        filepath.Join(data, "bin"),
		Geo:        filepath.Join(data, "geo"),
		State:      filepath.Join(data, "state"),
		Settings:   filepath.Join(cfg, "settings.json"),
		ProfileIdx: filepath.Join(cfg, "profiles.json"),
		RunConfig:  filepath.Join(runtime, "config.yaml"),
		CoreLog:    filepath.Join(data, "logs", "core.log"),
		AppLog:     filepath.Join(data, "logs", "app.log"),
		CorePID:    filepath.Join(runtime, "core.pid"),
		Socket:     socket,
		TrayLog:    filepath.Join(data, "logs", "tray.log"),
		DaemonLog:  filepath.Join(data, "logs", "daemon.log"),
		TUILog:     tuiLogForSocket(filepath.Join(data, "logs"), runtime, socket),
		TUILock:    tuiLockForSocket(runtime, socket),
		DaemonPID:  filepath.Join(runtime, "daemon.pid"),
		DaemonLock: DaemonLockForRoot(runtime),
	}
	return p
}

// DaemonLockDir is the per-user directory that holds daemon instance locks.
// Locks live outside data/config/runtime so a read-only root remains usable and
// every shared root can be guarded independently.
func DaemonLockDir() string {
	dir := ""
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		dir = filepath.Join(runtimeDir, "kitten-meta-locks")
	} else {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("kitten-meta-locks-%d", uid()))
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// DaemonLockForRoot returns the instance lock guarding one shared root.
func DaemonLockForRoot(root string) string {
	root = filepath.Clean(root)
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(DaemonLockDir(), hex.EncodeToString(sum[:8])+".daemon.lock")
}

// WithSocket returns a copy of p bound to socket and its matching TUI lock/log.
// DaemonLock stays bound to the runtime root; daemon.Run additionally locks the
// data and config roots so instances cannot share any mutable directory.
func (p Paths) WithSocket(socket string) Paths {
	if socket == "" {
		return p
	}
	p.Socket = socket
	p.TUILock = tuiLockForSocket(p.Runtime, socket)
	p.TUILog = tuiLogForSocket(p.Logs, p.Runtime, socket)
	return p
}

func isDefaultSocket(runtime, socket string) bool {
	if socket == "" {
		return true
	}
	return filepath.Clean(socket) == filepath.Join(filepath.Clean(runtime), "control.sock")
}

func tuiLockForSocket(runtime, socket string) string {
	if isDefaultSocket(runtime, socket) {
		return filepath.Join(runtime, "tui.lock")
	}
	return socket + ".tui.lock"
}

func tuiLogForSocket(logs, runtime, socket string) string {
	if isDefaultSocket(runtime, socket) {
		return filepath.Join(logs, "tui.log")
	}
	sum := sha256.Sum256([]byte(filepath.Clean(socket)))
	return filepath.Join(logs, "tui-"+hex.EncodeToString(sum[:4])+".log")
}

// IsLockContention reports whether an flock error indicates the lock is
// currently held by another process rather than an I/O or filesystem failure.
func IsLockContention(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}

// Ensure creates every directory the application writes to.
func (p Paths) Ensure() error {
	dirs := []string{p.Data, p.Config, p.Cache, p.Profiles, p.Logs, p.Bin, p.Geo, p.State}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("创建 %s: %w", d, err)
		}
	}
	if err := ensurePrivateDir(p.Runtime); err != nil {
		return fmt.Errorf("创建 %s: %w", p.Runtime, err)
	}
	return nil
}

// EnsurePrivateDir creates dir with mode 0700 and verifies it is a real
// directory owned by the current user. It is used for runtime and lock roots.
func EnsurePrivateDir(dir string) error { return ensurePrivateDir(dir) }

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("运行时目录类型无效")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("运行时目录 %s 所有者（uid=%d）与当前用户（uid=%d）不匹配；如以 sudo 运行请指定独立 KITTEN_META_RUNTIME 或取消 XDG_RUNTIME_DIR", dir, st.Uid, os.Getuid())
	}
	return os.Chmod(dir, 0o700)
}

// RotateLog moves an oversized log file to a single .1 backup before opening it
// so long-lived background processes keep bounded disk usage.
func RotateLog(path string, maxBytes int64) {
	if maxBytes <= 0 {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() < maxBytes {
		return
	}
	_ = os.Rename(path, path+".1")
}

// RotatingWriter is a size-bounded log file writer that keeps at most one .1
// rotated backup across long-lived daemon, tray, and TUI sessions.
type RotatingWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	file     *os.File
	size     int64
	closed   bool
}

// OpenRotatingWriter rotates path if already oversized and opens it for append.
func OpenRotatingWriter(path string, maxBytes int64) (*RotatingWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	RotateLog(path, maxBytes)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	return &RotatingWriter{
		path:     path,
		maxBytes: maxBytes,
		file:     f,
		size:     size,
	}, nil
}

// Write implements io.Writer, rotating to path.1 once maxBytes is exceeded.
// If reopening after a rotation fails transiently, subsequent writes attempt to
// reopen path instead of leaving the logger permanently dead.
func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.file == nil {
		f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return 0, err
		}
		w.file = f
		w.size = 0
		if st, err := f.Stat(); err == nil {
			w.size = st.Size()
		}
	}
	if w.maxBytes > 0 && w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		_ = w.file.Close()
		w.file = nil
		_ = os.Rename(w.path, w.path+".1")
		f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return 0, err
		}
		w.file = f
		w.size = 0
		if st, err := f.Stat(); err == nil {
			w.size = st.Size()
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// Close closes the underlying file.
func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// CoreCandidates returns mihomo locations in preference order.
func (p Paths) CoreCandidates() []string {
	var out []string
	out = append(out, filepath.Join(p.Bin, "mihomo"))
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		out = append(out,
			filepath.Join(dir, "mihomo"),
			filepath.Join(dir, "..", "bin", "mihomo"),
		)
	}
	out = append(out, "/usr/local/bin/mihomo", "/usr/bin/mihomo")
	return out
}

// TrayCandidates returns the separate tray executable locations.
func (p Paths) TrayCandidates() []string {
	var out []string
	if v := os.Getenv("KITTEN_META_TRAY"); v != "" {
		out = append(out, v)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		out = append(out,
			filepath.Join(dir, "kitten-meta-tray"),
			filepath.Join(dir, "..", "bin", "kitten-meta-tray"),
		)
	}
	out = append(out, filepath.Join(p.Bin, "kitten-meta-tray"))
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func xdg(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func uid() int {
	if u, err := user.Current(); err == nil {
		if n, err := strconv.Atoi(u.Uid); err == nil {
			return n
		}
	}
	return os.Getuid()
}
