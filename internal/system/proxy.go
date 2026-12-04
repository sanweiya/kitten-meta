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

// SystemProxy toggles the desktop HTTP/SOCKS proxy.
type SystemProxy struct {
	paths   paths.Paths
	backend ProxyBackend
}

// NewSystemProxy detects the best available backend.
func NewSystemProxy(p paths.Paths) *SystemProxy {
	sp := &SystemProxy{paths: p, backend: BackendEnv}
	if hasGSettings() {
		sp.backend = BackendGSettings
	}
	return sp
}

// Backend returns the selected backend.
func (s *SystemProxy) Backend() ProxyBackend { return s.backend }

// BackendLabel is a short Chinese description.
func (s *SystemProxy) BackendLabel() string {
	if s.backend == BackendGSettings {
		return "桌面 GSettings"
	}
	return "会话环境变量"
}

// Available is true because the env fallback always works on Linux.
func (s *SystemProxy) Available() bool { return true }

func hasGSettings() bool {
	if _, err := exec.LookPath("gsettings"); err != nil {
		return false
	}
	desktop := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP"))
	if desktop != "" && !containsAny(desktop, "gnome", "cinnamon", "mate", "unity", "pantheon", "budgie") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gsettings", "list-schemas").Output()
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
	out, err := exec.CommandContext(ctx, "gsettings", args...).CombinedOutput()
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
	if s.backend == BackendEnv {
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
	if s.backend == BackendEnv {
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
	if s.backend == BackendEnv {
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

func (s *SystemProxy) applyEnv(port int) (string, error) {
	values := envProxyValues(port)
	var b strings.Builder
	b.WriteString("# 由 Kitten Meta 写入；关闭系统代理时会删除此文件。\n")
	for _, key := range []string{"http_proxy", "https_proxy", "all_proxy", "no_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		fmt.Fprintf(&b, "%s=%s\n", key, values[key])
	}
	if err := atomicfile.WriteFile(s.envFile(), []byte(b.String()), 0o600); err != nil {
		return "", fmt.Errorf("写入代理环境变量失败：%w", err)
	}
	publishEnv(values, false)
	return "系统代理已写入会话环境，新启动的应用生效", nil
}

func (s *SystemProxy) disableEnv() (string, error) {
	if err := os.Remove(s.envFile()); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("移除代理环境变量失败：%w", err)
	}
	publishEnv(envProxyValues(7900), true)
	return "系统代理已关闭", nil
}

func publishEnv(values map[string]string, unset bool) {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if unset {
		// systemd expects names only; the previous code passed "KEY=VAL"
		// and therefore never removed anything. D-Bus activation has no
		// unset operation, so clear the values there.
		runQuiet("systemctl", append([]string{"--user", "unset-environment"}, keys...)...)
		empty := make([]string, 0, len(keys))
		for _, k := range keys {
			empty = append(empty, k+"=")
		}
		runQuiet("dbus-update-activation-environment", empty...)
		return
	}
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+values[k])
	}
	runQuiet("dbus-update-activation-environment", pairs...)
	runQuiet("systemctl", append([]string{"--user", "set-environment"}, pairs...)...)
}

func runQuiet(name string, args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, name, args...).Run()
}
