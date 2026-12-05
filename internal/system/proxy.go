// Package system contains Linux desktop integration: proxy settings,
// autostart, notifications and window activation.
package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sanweiya/kitten-meta/internal/atomicfile"
	"github.com/sanweiya/kitten-meta/internal/paths"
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
	Values          map[string]string `json:"values"`
	Present         map[string]bool   `json:"present"`
	Written         map[string]string `json:"written,omitempty"`
	PrevWritten     map[string]string `json:"prev_written,omitempty"`
	Channels        map[string]bool   `json:"channels,omitempty"`
	PendingChannels map[string]bool   `json:"pending_channels,omitempty"`
	SavedAt         int64             `json:"saved_at"`
}

const (
	envChannelDBus    = "dbus"
	envChannelSystemd = "systemd"
)

var proxyEnvKeys = []string{"http_proxy", "https_proxy", "all_proxy", "no_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}

// SessionSyncWarningPrefix marks messages that report an incomplete live
// session environment update. Front-ends should surface these as warnings.
const SessionSyncWarningPrefix = "警告："

// SystemProxy toggles the desktop HTTP/SOCKS proxy.
type SystemProxy struct {
	paths          paths.Paths
	detectOnce     sync.Once
	backendMu      sync.RWMutex
	backend        ProxyBackend
	disableEnvSync bool
	runCmd         func(ctx context.Context, name string, args ...string) ([]byte, error)
	lookPath       func(file string) (string, error)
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
		paths:          p,
		backend:        BackendEnv,
		disableEnvSync: true,
		lookPath:       func(string) (string, error) { return "", os.ErrNotExist },
		runCmd:         func(context.Context, string, ...string) ([]byte, error) { return nil, os.ErrNotExist },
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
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

// NeedsCleanup reports whether a previous proxy operation left a backup that
// still needs to be restored, even if the active proxy file is already gone.
func (s *SystemProxy) NeedsCleanup() bool {
	if s.ensureBackend() == BackendEnv {
		_, err := os.Stat(s.envBackupPath())
		return err == nil
	}
	_, err := os.Stat(s.backupPath())
	return err == nil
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
	failApply := func(err error) (string, error) {
		if _, rerr := s.restoreBackup(); rerr != nil {
			return "", fmt.Errorf("%w；回滚原系统代理失败：%v", err, rerr)
		}
		return "", err
	}
	for _, kind := range []string{"http", "https", "socks"} {
		if _, err := s.gsettings("set", "org.gnome.system.proxy."+kind, "host", "127.0.0.1"); err != nil {
			return failApply(fmt.Errorf("写入 %s 代理主机失败：%w", kind, err))
		}
		if _, err := s.gsettings("set", "org.gnome.system.proxy."+kind, "port", strconv.Itoa(port)); err != nil {
			return failApply(fmt.Errorf("写入 %s 代理端口失败：%w", kind, err))
		}
	}
	if _, err := s.gsettings("set", "org.gnome.system.proxy", "mode", "manual"); err != nil {
		return failApply(fmt.Errorf("切换系统代理模式失败：%w", err))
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

// envFileSnapshot captures a file's bytes so a failed apply can restore it.
type envFileSnapshot struct {
	data    []byte
	existed bool
}

func readFileSnapshot(path string) (envFileSnapshot, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		return envFileSnapshot{data: data, existed: true}, nil
	}
	if os.IsNotExist(err) {
		return envFileSnapshot{}, nil
	}
	return envFileSnapshot{}, err
}

func restoreFileSnapshot(path string, snap envFileSnapshot) error {
	if !snap.existed {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return atomicfile.WriteFile(path, snap.data, 0o600)
}

func envValuesFromData(data []byte) map[string]string {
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

func parseEnvBackup(data []byte) (envBackup, bool) {
	var b envBackup
	if err := json.Unmarshal(data, &b); err != nil || b.Present == nil {
		return envBackup{}, false
	}
	return b, true
}

func envRestoreActions(b envBackup) (map[string]string, []string) {
	restore := map[string]string{}
	var unset []string
	for _, k := range proxyEnvKeys {
		if b.Present[k] {
			restore[k] = b.Values[k]
		} else {
			unset = append(unset, k)
		}
	}
	return restore, unset
}

func envUndoActions(previousEnv envFileSnapshot, previousBackup envBackup, previousBackupOK bool, prepared envBackup) (map[string]string, []string) {
	oldValues := map[string]string{}
	if previousEnv.existed {
		oldValues = envValuesFromData(previousEnv.data)
	}
	restore := map[string]string{}
	var unset []string
	baseRestore, baseUnset := envRestoreActions(prepared)
	if previousBackupOK {
		baseRestore, baseUnset = envRestoreActions(previousBackup)
	}
	unsetSet := map[string]bool{}
	for _, k := range baseUnset {
		unsetSet[k] = true
	}
	for _, k := range proxyEnvKeys {
		if v, ok := oldValues[k]; ok {
			restore[k] = v
			continue
		}
		if unsetSet[k] {
			unset = append(unset, k)
			continue
		}
		if v, ok := baseRestore[k]; ok {
			restore[k] = v
		}
	}
	return restore, unset
}

func restoreEnvApplyFiles(envPath, backupPath string, prevEnv, prevBackup envFileSnapshot) error {
	if err := restoreFileSnapshot(backupPath, prevBackup); err != nil {
		return err
	}
	return restoreFileSnapshot(envPath, prevEnv)
}

func (s *SystemProxy) readEnvFileValues() map[string]string {
	data, err := os.ReadFile(s.envFile())
	if err != nil {
		return nil
	}
	return envValuesFromData(data)
}

func writeEnvBackup(path string, b envBackup) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, append(data, '\n'), 0o600)
}

func mergeChannelMaps(a, b map[string]bool) map[string]bool {
	out := make(map[string]bool, len(a)+len(b))
	for k, v := range a {
		if v {
			out[k] = true
		}
	}
	for k, v := range b {
		if v {
			out[k] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func remainingChannels(expected, cleaned map[string]bool) map[string]bool {
	if len(expected) == 0 {
		return nil
	}
	var rem map[string]bool
	for ch, active := range expected {
		if !active || cleaned[ch] {
			continue
		}
		if rem == nil {
			rem = make(map[string]bool)
		}
		rem[ch] = true
	}
	return rem
}

func matchesKittenWritten(cur string, b envBackup, key string) bool {
	if expected, wrote := b.Written[key]; wrote && cur == expected {
		return true
	}
	if prev, wrote := b.PrevWritten[key]; wrote && cur == prev {
		return true
	}
	return false
}

func hasTrackedWrittenKey(b envBackup, key string) bool {
	if _, ok := b.Written[key]; ok {
		return true
	}
	if _, ok := b.PrevWritten[key]; ok {
		return true
	}
	return false
}

func (s *SystemProxy) backupEnv(written map[string]string) error {
	path := s.envBackupPath()
	var b envBackup
	if data, err := os.ReadFile(path); err == nil {
		if parsed, ok := parseEnvBackup(data); ok {
			b = parsed
			if len(parsed.Written) > 0 {
				b.PrevWritten = parsed.Written
			}
			b.Written = written
			return writeEnvBackup(path, b)
		}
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
	return writeEnvBackup(path, b)
}

func (s *SystemProxy) applyEnv(port int) (string, error) {
	values := envProxyValues(port)
	envPath := s.envFile()
	backupPath := s.envBackupPath()

	prevEnv, err := readFileSnapshot(envPath)
	if err != nil {
		return "", fmt.Errorf("读取代理环境文件失败：%w", err)
	}
	prevBackupSnap, err := readFileSnapshot(backupPath)
	if err != nil {
		return "", fmt.Errorf("读取代理备份失败：%w", err)
	}
	prevBackup, prevBackupOK := parseEnvBackup(prevBackupSnap.data)

	if err := s.backupEnv(values); err != nil {
		return "", fmt.Errorf("备份代理环境变量失败：%w", err)
	}
	preparedData, err := os.ReadFile(backupPath)
	if err != nil {
		_ = restoreEnvApplyFiles(envPath, backupPath, prevEnv, prevBackupSnap)
		return "", fmt.Errorf("读取代理备份失败：%w", err)
	}
	prepared, ok := parseEnvBackup(preparedData)
	if !ok {
		_ = restoreEnvApplyFiles(envPath, backupPath, prevEnv, prevBackupSnap)
		return "", errors.New("代理备份格式无效")
	}

	var b strings.Builder
	b.WriteString("# 由 Kitten Meta 写入；关闭系统代理时会删除此文件。\n")
	for _, key := range proxyEnvKeys {
		fmt.Fprintf(&b, "%s=%s\n", key, values[key])
	}
	if err := atomicfile.WriteFile(envPath, []byte(b.String()), 0o600); err != nil {
		if rerr := restoreEnvApplyFiles(envPath, backupPath, prevEnv, prevBackupSnap); rerr != nil {
			return "", fmt.Errorf("写入代理环境变量失败：%w（恢复原文件失败：%v）", err, rerr)
		}
		return "", fmt.Errorf("写入代理环境变量失败：%w", err)
	}

	ranChannels, pubErr := s.publishEnvChanges(values, nil, nil)
	synced := len(ranChannels) > 0
	if pubErr == nil {
		prepared.Channels = mergeChannelMaps(prevBackup.Channels, ranChannels)
		prepared.PendingChannels = nil
		prepared.PrevWritten = nil
		if werr := writeEnvBackup(backupPath, prepared); werr != nil {
			// Best effort: env file and session are already updated.
		}
		if !synced {
			return SessionSyncWarningPrefix + "系统代理已写入 environment.d 配置（当前无可用会话同步工具，新会话生效）", nil
		}
		return "系统代理已写入会话环境，新启动的应用生效", nil
	}

	// The publish step may have partially updated the live session before
	// failing. Undo it before restoring the previous local files.
	var cleanupErr error
	var undoRan map[string]bool
	if synced {
		restoreValues, unsetKeys := envUndoActions(prevEnv, prevBackup, prevBackupOK, prepared)
		undoRan, cleanupErr = s.publishEnvChanges(restoreValues, unsetKeys, nil)
		if cleanupErr == nil && len(undoRan) == 0 {
			cleanupErr = errors.New("无可用会话同步工具，无法回滚会话环境")
		}
	}
	if cleanupErr != nil {
		// Keep the new backup: record all channels that might still hold Kitten
		// Meta state and retain PrevWritten so a subsequent Disable cleans up.
		prepared.Channels = mergeChannelMaps(prevBackup.Channels, ranChannels)
		if prevBackupOK {
			// Undo only restored the previous proxy values (e.g. old port), so every
			// active channel still needs full cleanup back to the original baseline.
			prepared.PendingChannels = nil
		} else {
			prepared.PendingChannels = remainingChannels(prepared.Channels, undoRan)
		}
		_ = writeEnvBackup(backupPath, prepared)
		_ = os.Remove(envPath)
		return "", fmt.Errorf("%w；会话环境可能未完全回滚：%v", pubErr, cleanupErr)
	}
	if rerr := restoreEnvApplyFiles(envPath, backupPath, prevEnv, prevBackupSnap); rerr != nil {
		_ = os.Remove(envPath)
		return "", fmt.Errorf("%w；恢复原代理文件失败：%v", pubErr, rerr)
	}
	return "", pubErr
}

func (s *SystemProxy) disableEnv() (string, error) {
	fileWritten := s.readEnvFileValues()
	sysEnv, hasSys := s.readSystemdEnv()
	if data, err := os.ReadFile(s.envBackupPath()); err == nil {
		if b, ok := parseEnvBackup(data); ok {
			checkSystemdEdits := hasSys && (len(b.PendingChannels) == 0 || b.PendingChannels[envChannelSystemd])
			restore := map[string]string{}
			var unset []string
			for _, k := range proxyEnvKeys {
				if checkSystemdEdits && hasTrackedWrittenKey(b, k) {
					// Do not overwrite or unset variables manually modified by the user
					// while Kitten Meta proxy was active.
					if cur, exists := sysEnv[k]; exists && !matchesKittenWritten(cur, b, k) {
						continue
					}
				}
				if b.Present[k] {
					restore[k] = b.Values[k]
				} else {
					unset = append(unset, k)
				}
			}
			actions := len(restore) > 0 || len(unset) > 0
			targetChannels := b.PendingChannels
			ranChannels, err := s.publishEnvChanges(restore, unset, targetChannels)
			if err != nil {
				return "", err
			}
			if err := os.Remove(s.envFile()); err != nil && !os.IsNotExist(err) {
				return "", fmt.Errorf("移除代理环境变量失败：%w", err)
			}
			synced := len(ranChannels) > 0
			if !synced && actions {
				// Keep the backup so a later disable with working session tools
				// can still clean up variables that may have been written.
				return SessionSyncWarningPrefix + "系统代理已关闭（已移除环境配置文件；当前无可用会话同步工具，未确认会话环境已清理；可稍后再次关闭以重试）", nil
			}
			expectedChannels := targetChannels
			if len(expectedChannels) == 0 {
				expectedChannels = b.Channels
			}
			if rem := remainingChannels(expectedChannels, ranChannels); len(rem) > 0 && actions {
				b.PendingChannels = rem
				_ = writeEnvBackup(s.envBackupPath(), b)
				return SessionSyncWarningPrefix + "系统代理已关闭（已移除环境配置文件；部分会话环境未确认清理，可稍后再次关闭以重试）", nil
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
	synced := false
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
		ranChannels, err := s.publishEnvChanges(nil, unset, nil)
		if err != nil {
			return "", err
		}
		synced = len(ranChannels) > 0
	}
	if err := os.Remove(s.envFile()); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("移除代理环境变量失败：%w", err)
	}
	if len(fileWritten) > 0 && !synced {
		return SessionSyncWarningPrefix + "系统代理已关闭（已移除环境配置文件；当前无可用会话同步工具）", nil
	}
	return "系统代理已关闭", nil
}

func (s *SystemProxy) publishEnvChanges(setValues map[string]string, unsetKeys []string, channels map[string]bool) (map[string]bool, error) {
	var firstErr error
	ranChannels := map[string]bool{}
	wantChannel := func(ch string) bool {
		return len(channels) == 0 || channels[ch]
	}
	record := func(ch string, ran bool, err error) {
		if ran {
			ranChannels[ch] = true
		}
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
		if wantChannel(envChannelDBus) {
			ran, err := s.runEnvTool("dbus-update-activation-environment", pairs...)
			record(envChannelDBus, ran, err)
		}
		if wantChannel(envChannelSystemd) {
			ran, err := s.runEnvTool("systemctl", append([]string{"--user", "set-environment"}, pairs...)...)
			record(envChannelSystemd, ran, err)
		}
	}
	if len(unsetKeys) > 0 {
		keys := append([]string(nil), unsetKeys...)
		sort.Strings(keys)
		// systemd expects names only; D-Bus activation has no unset operation, so clear values there.
		if wantChannel(envChannelSystemd) {
			ran, err := s.runEnvTool("systemctl", append([]string{"--user", "unset-environment"}, keys...)...)
			record(envChannelSystemd, ran, err)
		}
		if wantChannel(envChannelDBus) {
			empty := make([]string, 0, len(keys))
			for _, k := range keys {
				empty = append(empty, k+"=")
			}
			ran, err := s.runEnvTool("dbus-update-activation-environment", empty...)
			record(envChannelDBus, ran, err)
		}
	}
	return ranChannels, firstErr
}

func (s *SystemProxy) runEnvTool(name string, args ...string) (bool, error) {
	if s.disableEnvSync {
		return false, nil
	}
	if s.runCmd == nil {
		if _, err := s.lookup(name); err != nil {
			return false, nil
		}
		if name == "dbus-update-activation-environment" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			return false, nil
		}
		if name == "systemctl" {
			if _, ok := s.readSystemdEnv(); !ok {
				return false, nil
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := s.execOutput(ctx, name, args...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return false, fmt.Errorf("更新会话代理环境变量失败（%s）：%v: %s", name, err, msg)
		}
		return false, fmt.Errorf("更新会话代理环境变量失败（%s）：%w", name, err)
	}
	return true, nil
}
