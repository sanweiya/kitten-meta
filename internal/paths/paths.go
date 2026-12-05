// Package paths resolves the XDG locations used by Kitten Meta.
package paths

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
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
		TUILog:     filepath.Join(data, "logs", "tui.log"),
		TUILock:    filepath.Join(runtime, "tui.lock"),
		DaemonPID:  filepath.Join(runtime, "daemon.pid"),
		DaemonLock: filepath.Join(runtime, "daemon.lock"),
	}
	return p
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
		return fmt.Errorf("运行时目录所有者与当前用户不匹配")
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
