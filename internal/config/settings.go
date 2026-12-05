// Package config implements persistent settings and subscription profiles.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sanweiya/kitten-meta/internal/atomicfile"
)

const DefaultTestURL = "https://www.gstatic.com/generate_204"

// Settings is the on-disk application configuration.
type Settings struct {
	CorePath string `json:"core_path"`

	APIPort   int    `json:"api_port"`
	APISecret string `json:"api_secret"`
	MixedPort int    `json:"mixed_port"`
	Mode      string `json:"mode"`
	LogLevel  string `json:"log_level"`
	AllowLAN  bool   `json:"allow_lan"`
	IPv6      bool   `json:"ipv6"`
	TUN       bool   `json:"tun"`
	TUNStack  string `json:"tun_stack"`
	TestURL   string `json:"test_url"`

	AutoStart      bool `json:"auto_start"`
	AutoStartCore  bool `json:"auto_start_core"`
	ShowTray       bool `json:"show_tray"`
	SilentStart    bool `json:"silent_start"`
	StopCoreOnQuit bool `json:"stop_core_on_quit"`

	AutoUpdateProfiles    bool  `json:"auto_update_profiles"`
	UpdateIntervalHours   int   `json:"update_interval_hours"`
	LastProfileUpdateAt   int64 `json:"last_profile_update_check"`
	SystemProxyPreference bool  `json:"system_proxy"`
	Onboarded             bool  `json:"onboarded"`

	// UI preferences are persisted but never trigger a core restart.
	LastPage string `json:"last_page"`
	Compact  bool   `json:"compact"`
}

// Defaults returns a fully populated settings value.
func Defaults() Settings {
	return Settings{
		APIPort:               19098,
		APISecret:             newSecret(),
		MixedPort:             7900,
		Mode:                  "rule",
		LogLevel:              "info",
		TUNStack:              "mixed",
		TestURL:               DefaultTestURL,
		ShowTray:              true,
		StopCoreOnQuit:        true,
		AutoUpdateProfiles:    true,
		UpdateIntervalHours:   24,
		SystemProxyPreference: false,
		LastPage:              "overview",
	}
}

func newSecret() string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "kitten-meta-local"
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// Store is a concurrency-safe settings holder.
type SettingsStore struct {
	mu             sync.RWMutex
	path           string
	s              Settings
	recoveryNotice string
}

// Load reads settings from path, creating defaults on first run.
// If the file contains corrupt JSON, it is moved aside and defaults are restored.
func LoadSettings(path string) (*SettingsStore, error) {
	st := &SettingsStore{path: path, s: Defaults()}
	needSave := false
	existed := false
	if data, err := os.ReadFile(path); err == nil {
		existed = true
		// Start from defaults so newly added fields keep sensible values when
		// an older settings file does not contain them.
		if err := json.Unmarshal(data, &st.s); err != nil {
			backup := backupCorruptSettings(path, "设置文件损坏", err)
			st.recoveryNotice = formatRecoveryNotice("设置文件损坏并已恢复默认设置", backup)
			st.s = Defaults()
			needSave = true
			existed = false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取设置 %s: %w", path, err)
	} else {
		needSave = true
	}
	if st.s.APISecret == "" {
		st.s.APISecret = newSecret()
		needSave = true
	}
	if err := st.s.Validate(); err != nil {
		if !existed {
			return nil, err
		}
		backup := backupCorruptSettings(path, "设置内容无效", err)
		st.recoveryNotice = formatRecoveryNotice("设置包含无效参数并已恢复默认设置", backup)
		st.s = Defaults()
		st.s.APISecret = newSecret()
		needSave = true
	}
	if needSave {
		if err := st.Save(); err != nil {
			return nil, err
		}
	}
	return st, nil
}

func uniqueCorruptPath(base string) string {
	if _, err := os.Lstat(base); os.IsNotExist(err) {
		return base
	}
	for i := 1; i < 1000; i++ {
		candidate := fmt.Sprintf("%s.%d", base, i)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return fmt.Sprintf("%s.%d", base, time.Now().UnixNano())
}

func formatRecoveryNotice(prefix, backup string) string {
	if backup != "" {
		return fmt.Sprintf("%s（已备份至 %s）", prefix, backup)
	}
	return prefix
}

func backupCorruptSettings(path, reason string, cause error) string {
	backup := uniqueCorruptPath(path + ".corrupt-" + time.Now().Format("20060102-150405"))
	if rerr := os.Rename(path, backup); rerr == nil {
		log.Printf("%s，已备份至 %s 并恢复默认设置：%v", reason, backup, cause)
		return backup
	} else {
		log.Printf("%s（备份失败：%v），已恢复默认设置：%v", reason, rerr, cause)
		return ""
	}
}

// TakeRecoveryNotice returns and clears any startup settings recovery warning.
func (st *SettingsStore) TakeRecoveryNotice() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	msg := st.recoveryNotice
	st.recoveryNotice = ""
	return msg
}

// Validate checks ranges and enumerations.
func (s Settings) Validate() error {
	if s.MixedPort < 1024 || s.MixedPort > 65535 {
		return fmt.Errorf("混合代理端口需在 1024–65535 之间")
	}
	if s.APIPort < 1024 || s.APIPort > 65535 {
		return fmt.Errorf("控制器端口需在 1024–65535 之间")
	}
	if s.MixedPort == s.APIPort {
		return fmt.Errorf("混合代理端口与控制器端口不能相同")
	}
	switch s.Mode {
	case "rule", "global", "direct":
	default:
		return fmt.Errorf("未知代理模式 %q", s.Mode)
	}
	switch s.LogLevel {
	case "silent", "error", "warning", "info", "debug":
	default:
		return fmt.Errorf("未知日志级别 %q", s.LogLevel)
	}
	switch s.TUNStack {
	case "mixed", "gvisor", "system":
	default:
		return fmt.Errorf("未知 TUN 栈 %q", s.TUNStack)
	}
	u, err := url.Parse(s.TestURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("延迟测试地址必须是 http/https URL")
	}
	if s.UpdateIntervalHours < 1 || s.UpdateIntervalHours > 720 {
		return fmt.Errorf("订阅更新间隔需在 1–720 小时之间")
	}
	return nil
}

// Snapshot returns a copy.
func (st *SettingsStore) Snapshot() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.s
}

// Path returns the settings file path.
func (st *SettingsStore) Path() string { return st.path }

// Save persists the current settings atomically.
func (st *SettingsStore) Save() error {
	st.mu.RLock()
	data, err := json.MarshalIndent(st.s, "", "  ")
	path := st.path
	st.mu.RUnlock()
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, append(data, '\n'), 0o600)
}

// Update mutates settings, validates, and saves. The mutation is rolled back
// when validation or writing fails.
func (st *SettingsStore) Update(fn func(*Settings)) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	next := st.s
	fn(&next)
	if err := next.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(st.path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	st.s = next
	return nil
}

// Set is a typed convenience for a single field update.
func (st *SettingsStore) Set(fn func(*Settings)) error { return st.Update(fn) }

// RestartRequired reports whether a core restart is needed to apply changes.
func RestartRequired(old, next Settings) bool {
	return old.MixedPort != next.MixedPort ||
		old.APIPort != next.APIPort ||
		old.APISecret != next.APISecret ||
		old.Mode != next.Mode ||
		old.LogLevel != next.LogLevel ||
		old.AllowLAN != next.AllowLAN ||
		old.IPv6 != next.IPv6 ||
		old.TUN != next.TUN ||
		old.TUNStack != next.TUNStack ||
		old.CorePath != next.CorePath
}

// ExpandPath expands ~ and environment variables in a user-supplied path.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = os.ExpandEnv(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~/"))
		}
	}
	return filepath.Clean(p)
}
