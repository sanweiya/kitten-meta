// Package system contains Linux desktop integration: proxy settings,
// autostart, notifications and window activation.
package system

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cx/kitten-meta/internal/atomicfile"
	"github.com/cx/kitten-meta/internal/paths"
)

// ProxyBackend is the desktop mechanism used for the system proxy.
type ProxyBackend string

const (
	BackendGSettings ProxyBackend = "gsettings"
	BackendEnv       ProxyBackend = "env"
)

type proxyBackup struct {
	Mode        string        `json:"mode"`
	Autoconfig  string        `json:"autoconfig_url"`
	IgnoreHosts string        `json:"ignore_hosts"`
	HTTP        proxyEndpoint `json:"http"`
	HTTPS       proxyEndpoint `json:"https"`
	Socks       proxyEndpoint `json:"socks"`
	SavedAt     int64         `json:"saved_at"`
}

type proxyEndpoint struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type envBackup struct {
	Values  map[string]string `json:"values"`
	Present map[string]bool   `json:"present"`
	Written map[string]string `json:"written,omitempty"`
	SavedAt int64             `json:"saved_at"`
}

var proxyEnvKeys = []string{"http_proxy", "https_proxy", "all_proxy", "no_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}

// SystemProxy toggles the desktop HTTP/SOCKS proxy.
type SystemProxy struct {
	paths      paths.Paths
	detectOnce sync.Once
	backendMu  sync.RWMutex
	backend    ProxyBackend
	runCmd     func(ctx context.Context, name string, args ...string) ([]byte, error)
	lookPath   func(file string) (string, error)
}

// NewSystemProxy creates a desktop proxy controller and probes the backend
// asynchronously so daemon startup can open its IPC socket without waiting on
// D-Bus/gsettings.
func NewSystemProxy(p paths.Paths) *SystemProxy {
	sp := &SystemProxy{paths: p, backend: BackendEnv}
	go sp.ensureBackend()
	return sp
}

// NewEnvSystemProxy creates a SystemProxy pinned to BackendEnv with external
// command probing disabled, suitable for isolated unit tests.
func NewEnvSystemProxy(p paths.Paths) *SystemProxy {
	sp := &SystemProxy{
		paths:    p,
		backend:  BackendEnv,
		lookPath: func(string) (string, error) { return "", os.ErrNotExist },
		runCmd:   func(context.Context, string, ...string) ([]byte, error) { return nil, os.ErrNotExist },
	}
	sp.detectOnce.Do(func() {})
	return sp
}

func (s *SystemProxy) currentBackend() ProxyBackend {
	s.backendMu.RLock()
	defer s.backendMu.RUnlock()
	return s.backend
}

func (s *SystemProxy) ensureBackend() ProxyBackend {
	s.detectOnce.Do(func() {
		b := BackendEnv
		if s.hasGSettings() {
			b = BackendGSettings
		}
		s.backendMu.Lock()
		s.backend = b
		s.backendMu.Unlock()
	})
	return s.currentBackend()
}

// Backend returns the currently known backend without blocking on initial probing.
func (s *SystemProxy) Backend() ProxyBackend { return s.currentBackend() }

// BackendLabel is a short Chinese description.
func (s *SystemProxy) BackendLabel() string {
	if s.currentBackend() == BackendGSettings {
		return "桌面 GSettings"
	}
	return "会话环境变量"
}

// Available is true because the env fallback always works on Linux.
func (s *SystemProxy) Available() bool { return true }

func (s *SystemProxy) execOutput(ctx context.Context, name string, args ...string) ([]byte, error) {
	if s.runCmd != nil {
		return s.runCmd(ctx, name, args...)
	}
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func (s *SystemProxy) lookup(file string) (string, error) {
	if s.lookPath != nil {
		return s.lookPath(file)
	}
	return exec.LookPath(file)
}

func (s *SystemProxy) hasGSettings() bool {
	if _, err := s.lookup("gsettings"); err != nil {
		return false
	}
	desktop := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP"))
	if desktop != "" && !containsAny(desktop, "gnome", "cinnamon", "mate", "unity", "pantheon", "budgie") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := s.execOutput(ctx, "gsettings", "list-schemas")
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "org.gnome.system.proxy")
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func (s *SystemProxy) gsettings(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := s.execOutput(ctx, "gsettings", args...)
	if err != nil {
		return "", fmt.Errorf("%s: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func gvariantString(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return v[1 : len(v)-1]
	}
	return v
}

// IsEnabled reports whether the proxy currently points at 127.0.0.1:port.
func (s *SystemProxy) IsEnabled(port int) bool {
	if s.ensureBackend() == BackendEnv {
		data, err := os.ReadFile(s.envFile())
		return err == nil && strings.Contains(string(data), fmt.Sprintf("127.0.0.1:%d", port))
	}
	mode, err := s.gsettings("get", "org.gnome.system.proxy", "mode")
	if err != nil || gvariantString(mode) != "manual" {
		return false
	}
	host, err := s.gsettings("get", "org.gnome.system.proxy.http", "host")
	if err != nil {
		return false
	}
	rawPort, err := s.gsettings("get", "org.gnome.system.proxy.http", "port")
	if err != nil {
		return false
	}
	p, _ := strconv.Atoi(strings.TrimSpace(rawPort))
	return (gvariantString(host) == "127.0.0.1" || gvariantString(host) == "localhost") && p == port
}

// Apply points the desktop proxy at 127.0.0.1:port.
func (s *SystemProxy) Apply(port int) (string, error) {
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("无效的代理端口 %d", port)
	}
	if s.ensureBackend() == BackendEnv {
		return s.applyEnv(port)
	}
	if err := s.backup(); err != nil {
		return "", err
	}
	for _, kind := range []string{"http", "https", "socks"} {
		if _, err := s.gsettings("set", "org.gnome.system.proxy."+kind, "host", "127.0.0.1"); err != nil {
			return "", fmt.Errorf("写入 %s 代理主机失败：%w", kind, err)
		}
		if _, err := s.gsettings("set", "org.gnome.system.proxy."+kind, "port", strconv.Itoa(port)); err != nil {
			return "", fmt.Errorf("写入 %s 代理端口失败：%w", kind, err)
		}
	}
	if _, err := s.gsettings("set", "org.gnome.system.proxy", "mode", "manual"); err != nil {
		return "", fmt.Errorf("切换系统代理模式失败：%w", err)
	}
	return fmt.Sprintf("系统代理已指向 127.0.0.1:%d", port), nil
}

// Disable turns the desktop proxy off. When Kitten Meta replaced an existing
// desktop proxy, that previous configuration is restored.
func (s *SystemProxy) Disable() (string, error) {
	if s.ensureBackend() == BackendEnv {
		return s.disableEnv()
	}
	if restored, err := s.restoreBackup(); err != nil {
		return "", err
	} else if restored {
		return "系统代理已关闭，已恢复原有代理设置", nil
	}
	if _, err := s.gsettings("set", "org.gnome.system.proxy", "mode", "none"); err != nil {
		return "", fmt.Errorf("关闭系统代理失败：%w", err)
	}
	_ = os.Remove(s.backupPath())
	return "系统代理已关闭", nil
}

func (s *SystemProxy) restoreBackup() (bool, error) {
	data, err := os.ReadFile(s.backupPath())
	if err != nil {
		return false, nil
	}
	var b proxyBackup
	if err := json.Unmarshal(data, &b); err != nil {
		_ = os.Remove(s.backupPath())
		return false, nil
	}
	set := func(schema, key, value string) error {
		_, err := s.gsettings("set", schema, key, value)
		return err
	}
	for kind, ep := range map[string]proxyEndpoint{"http": b.HTTP, "https": b.HTTPS, "socks": b.Socks} {
		if ep.Host != "" {
			if err := set("org.gnome.system.proxy."+kind, "host", "'"+ep.Host+"'"); err != nil {
				return false, fmt.Errorf("恢复 %s 代理主机失败：%w", kind, err)
			}
		}
		if ep.Port > 0 {
			if err := set("org.gnome.system.proxy."+kind, "port", strconv.Itoa(ep.Port)); err != nil {
				return false, fmt.Errorf("恢复 %s 代理端口失败：%w", kind, err)
			}
		}
	}
	if b.Autoconfig != "" {
		_ = set("org.gnome.system.proxy", "autoconfig-url", "'"+b.Autoconfig+"'")
	}
	if b.IgnoreHosts != "" {
		_ = set("org.gnome.system.proxy", "ignore-hosts", b.IgnoreHosts)
	}
	mode := b.Mode
	if mode == "" {
		mode = "none"
	}
	if err := set("org.gnome.system.proxy", "mode", "'"+mode+"'"); err != nil {
		return false, fmt.Errorf("恢复系统代理模式失败：%w", err)
	}
	_ = os.Remove(s.backupPath())
	return true, nil
}

func (s *SystemProxy) backup() error {
	path := s.backupPath()
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	read := func(schema, key string) string {
		v, _ := s.gsettings("get", schema, key)
		return v
	}
	parsePort := func(v string) int {
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	b := proxyBackup{
		Mode:        gvariantString(read("org.gnome.system.proxy", "mode")),
		Autoconfig:  gvariantString(read("org.gnome.system.proxy", "autoconfig-url")),
		IgnoreHosts: read("org.gnome.system.proxy", "ignore-hosts"),
		HTTP: proxyEndpoint{
			Host: gvariantString(read("org.gnome.system.proxy.http", "host")),
			Port: parsePort(read("org.gnome.system.proxy.http", "port")),
		},
		HTTPS: proxyEndpoint{
			Host: gvariantString(read("org.gnome.system.proxy.https", "host")),
			Port: parsePort(read("org.gnome.system.proxy.https", "port")),
		},
		Socks: proxyEndpoint{
			Host: gvariantString(read("org.gnome.system.proxy.socks", "host")),
			Port: parsePort(read("org.gnome.system.proxy.socks", "port")),
		},
		SavedAt: time.Now().Unix(),
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, append(data, '\n'), 0o600)
}

func (s *SystemProxy) backupPath() string { return filepath.Join(s.paths.State, "system-proxy.json") }
func (s *SystemProxy) envBackupPath() string {
	return filepath.Join(s.paths.State, "system-proxy-env.json")
}

func (s *SystemProxy) envFile() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "environment.d", "90-kitten-meta-proxy.conf")
}

func envProxyValues(port int) map[string]string {
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	values := map[string]string{
		"http_proxy":  url,
		"https_proxy": url,
		"all_proxy":   fmt.Sprintf("socks5://127.0.0.1:%d", port),
		"no_proxy":    "localhost,127.0.0.1,::1",
	}
	for k, v := range map[string]string{
		"HTTP_PROXY":  url,
		"HTTPS_PROXY": url,
		"ALL_PROXY":   fmt.Sprintf("socks5://127.0.0.1:%d", port),
		"NO_PROXY":    "localhost,127.0.0.1,::1",
	} {
		values[k] = v
	}
	return values
}

func (s *SystemProxy) readSystemdEnv() (map[string]string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := s.execOutput(ctx, "systemctl", "--user", "show-environment")
	if err != nil {
		return nil, false
	}
	res := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if k, v, ok := strings.Cut(line, "="); ok && k != "" {
			res[k] = v
		}
	}
	return res, true
}

func (s *SystemProxy) readEnvFileValues() map[string]string {
	data, err := os.ReadFile(s.envFile())
	if err != nil {
		return nil
	}
	res := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && k != "" {
			res[k] = v
		}
	}
	return res
}

func (s *SystemProxy) backupEnv(written map[string]string) error {
	path := s.envBackupPath()
	var b envBackup
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &b) == nil && b.Present != nil {
		b.Written = written
		data, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			return err
		}
		return atomicfile.WriteFile(path, append(data, '\n'), 0o600)
	}
	b = envBackup{
		Values:  map[string]string{},
		Present: map[string]bool{},
		Written: written,
		SavedAt: time.Now().Unix(),
	}
	sysEnv, hasSys := s.readSystemdEnv()
	for _, k := range proxyEnvKeys {
		if hasSys {
			if v, ok := sysEnv[k]; ok && v != "" {
				b.Present[k] = true
				b.Values[k] = v
				continue
			}
		}
		if !hasSys {
			if v, ok := os.LookupEnv(k); ok && v != "" {
				b.Present[k] = true
				b.Values[k] = v
				continue
			}
		}
		b.Present[k] = false
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, append(data, '\n'), 0o600)
}

func (s *SystemProxy) applyEnv(port int) (string, error) {
	values := envProxyValues(port)
	if err := s.backupEnv(values); err != nil {
		return "", fmt.Errorf("备份代理环境变量失败：%w", err)
	}
	var b strings.Builder
	b.WriteString("# 由 Kitten Meta 写入；关闭系统代理时会删除此文件。\n")
	for _, key := range proxyEnvKeys {
		fmt.Fprintf(&b, "%s=%s\n", key, values[key])
	}
	if err := atomicfile.WriteFile(s.envFile(), []byte(b.String()), 0o600); err != nil {
		return "", fmt.Errorf("写入代理环境变量失败：%w", err)
	}
	_ = s.publishEnvChanges(values, nil)
	return "系统代理已写入会话环境，新启动的应用生效", nil
}

func (s *SystemProxy) disableEnv() (string, error) {
	fileWritten := s.readEnvFileValues()
	sysEnv, hasSys := s.readSystemdEnv()
	if data, err := os.ReadFile(s.envBackupPath()); err == nil {
		var b envBackup
		if json.Unmarshal(data, &b) == nil && b.Present != nil {
			restore := map[string]string{}
			var unset []string
			for _, k := range proxyEnvKeys {
				if hasSys {
					if expected, wrote := b.Written[k]; wrote {
						// Do not overwrite or unset variables manually modified by the user
						// while Kitten Meta proxy was active.
						if cur, exists := sysEnv[k]; exists && cur != expected {
							continue
						}
					}
				}
				if b.Present[k] {
					restore[k] = b.Values[k]
				} else {
					unset = append(unset, k)
				}
			}
			if err := s.publishEnvChanges(restore, unset); err != nil {
				return "", err
			}
			if err := os.Remove(s.envFile()); err != nil && !os.IsNotExist(err) {
				return "", fmt.Errorf("移除代理环境变量失败：%w", err)
			}
			_ = os.Remove(s.envBackupPath())
			if len(restore) > 0 {
				return "系统代理已关闭，已恢复原有代理环境变量", nil
			}
			return "系统代理已关闭", nil
		}
		_ = os.Remove(s.envBackupPath())
	}
	// Fallback without backup: only unset variables still matching values written by Kitten Meta.
	if len(fileWritten) > 0 {
		var unset []string
		for _, k := range proxyEnvKeys {
			expected, ok := fileWritten[k]
			if !ok {
				continue
			}
			if hasSys {
				if cur, exists := sysEnv[k]; exists && cur == expected {
					unset = append(unset, k)
				}
			} else if cur, exists := os.LookupEnv(k); exists && cur == expected {
				unset = append(unset, k)
			}
		}
		if err := s.publishEnvChanges(nil, unset); err != nil {
			return "", err
		}
	}
	if err := os.Remove(s.envFile()); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("移除代理环境变量失败：%w", err)
	}
	return "系统代理已关闭", nil
}

func (s *SystemProxy) publishEnvChanges(setValues map[string]string, unsetKeys []string) error {
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if len(setValues) > 0 {
		keys := make([]string, 0, len(setValues))
		for k := range setValues {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairs := make([]string, 0, len(keys))
		for _, k := range keys {
			pairs = append(pairs, k+"="+setValues[k])
		}
		record(s.runEnvTool("dbus-update-activation-environment", pairs...))
		record(s.runEnvTool("systemctl", append([]string{"--user", "set-environment"}, pairs...)...))
	}
	if len(unsetKeys) > 0 {
		keys := append([]string(nil), unsetKeys...)
		sort.Strings(keys)
		// systemd expects names only; D-Bus activation has no unset operation, so clear values there.
		record(s.runEnvTool("systemctl", append([]string{"--user", "unset-environment"}, keys...)...))
		empty := make([]string, 0, len(keys))
		for _, k := range keys {
			empty = append(empty, k+"=")
		}
		record(s.runEnvTool("dbus-update-activation-environment", empty...))
	}
	return firstErr
}

func (s *SystemProxy) runEnvTool(name string, args ...string) error {
	if s.runCmd == nil {
		if _, err := s.lookup(name); err != nil {
			return nil
		}
		if name == "dbus-update-activation-environment" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			return nil
		}
		if name == "systemctl" {
			if _, ok := s.readSystemdEnv(); !ok {
				return nil
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := s.execOutput(ctx, name, args...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("更新会话代理环境变量失败（%s）：%v: %s", name, err, msg)
		}
		return fmt.Errorf("更新会话代理环境变量失败（%s）：%w", name, err)
	}
	return nil
}
