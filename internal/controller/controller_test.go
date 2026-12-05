package controller

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
	"github.com/sanweiya/kitten-meta/internal/paths"
	"github.com/sanweiya/kitten-meta/internal/system"
)

func TestPickCurrentProxy(t *testing.T) {
	proxies := map[string]mihomo.Proxy{
		"GLOBAL": {Name: "GLOBAL", Type: "Selector", Now: "DIRECT"},
		"自动选择":   {Name: "自动选择", Type: "URLTest", Now: "日本"},
		"节点选择":   {Name: "节点选择", Type: "Selector", Now: "香港"},
	}
	group, node := pickCurrentProxy(proxies)
	if group != "节点选择" || node != "香港" {
		t.Fatalf("picked %q %q", group, node)
	}
	group, node = pickCurrentProxy(map[string]mihomo.Proxy{
		"GLOBAL": {Name: "GLOBAL", Type: "Selector", Now: "DIRECT"},
	})
	if group != "GLOBAL" || node != "DIRECT" {
		t.Fatalf("global fallback = %q %q", group, node)
	}
	if g, n := pickCurrentProxy(map[string]mihomo.Proxy{}); g != "" || n != "" {
		t.Fatalf("empty = %q %q", g, n)
	}
}

func TestSelectProxyRejectsAutoGroup(t *testing.T) {
	c := &Controller{
		state: StateRunning,
		proxies: map[string]mihomo.Proxy{
			"自动选择": {Name: "自动选择", Type: "URLTest", All: []string{"a", "b"}, Now: "a"},
		},
	}
	err := c.SelectProxy("自动选择", "b")
	if err == nil || !strings.Contains(err.Error(), "自动策略组") {
		t.Fatalf("expected readonly error, got %v", err)
	}
}

func TestAutoGroupDoesNotOutrankManualSelector(t *testing.T) {
	proxies := map[string]mihomo.Proxy{
		"节点选择": {Name: "节点选择", Type: "Selector", Now: "香港"},
		"自动选择": {Name: "自动选择", Type: "URLTest", Now: "日本"},
	}
	groups := sortedGroups(proxies)
	if groups[0] != "节点选择" {
		t.Fatalf("groups = %v", groups)
	}
	group, node := pickCurrentProxy(proxies)
	if group != "节点选择" || node != "香港" {
		t.Fatalf("picked %q %q", group, node)
	}
}

func TestPrimarySelectorAndTUIConnected(t *testing.T) {
	st, err := config.LoadSettings(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := &Controller{
		settings: st,
		state:    StateRunning,
		proxies: map[string]mihomo.Proxy{
			"节点选择":   {Name: "节点选择", Type: "Selector", Now: "香港", All: []string{"香港", "日本"}},
			"GLOBAL": {Name: "GLOBAL", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT", "节点选择"}},
		},
		proxyOrder: map[string][]string{
			"节点选择":   {"香港", "日本"},
			"GLOBAL": {"DIRECT", "节点选择"},
		},
	}
	g, cur, nodes := c.PrimarySelector()
	if g != "节点选择" || cur != "香港" || len(nodes) != 2 {
		t.Fatalf("rule mode primary = %q %q %v", g, cur, nodes)
	}
	_ = st.Set(func(s *config.Settings) { s.Mode = "global" })
	g, cur, _ = c.PrimarySelector()
	if g != "GLOBAL" || cur != "DIRECT" {
		t.Fatalf("global mode primary = %q %q", g, cur)
	}
	c.SetTUIConnected(true)
	if !c.tuiConnected.Load() {
		t.Fatal("tuiConnected should be true")
	}
	c.SetTUIConnected(false)
	if c.tuiConnected.Load() {
		t.Fatal("tuiConnected should be false")
	}
}

func TestSortedGroupsDeterministicAndPreservesProfileOrder(t *testing.T) {
	proxies := map[string]mihomo.Proxy{
		"GLOBAL":  {Name: "GLOBAL", Type: "Selector", All: []string{"DIRECT", "节点选择", "自动选择", "YouTube", "OpenAI"}},
		"节点选择":    {Name: "节点选择", Type: "Selector"},
		"自动选择":    {Name: "自动选择", Type: "URLTest"},
		"OpenAI":  {Name: "OpenAI", Type: "Selector"},
		"YouTube": {Name: "YouTube", Type: "Selector"},
		"Netflix": {Name: "Netflix", Type: "Selector"},
	}
	first := sortedGroups(proxies)
	for i := 0; i < 40; i++ {
		if got := sortedGroups(proxies); !reflect.DeepEqual(got, first) {
			t.Fatalf("sortedGroups changed across calls: got %v, want %v", got, first)
		}
	}
	order := extractGroupOrder(map[string]any{
		"proxy-groups": []any{
			map[string]any{"name": "节点选择"},
			map[string]any{"name": "自动选择"},
			map[string]any{"name": "Netflix"},
			map[string]any{"name": "OpenAI"},
			map[string]any{"name": "YouTube"},
		},
	})
	want := []string{"节点选择", "自动选择", "Netflix", "OpenAI", "YouTube", "GLOBAL"}
	for i := 0; i < 40; i++ {
		if got := sortedGroupsWithOrder(proxies, order); !reflect.DeepEqual(got, want) {
			t.Fatalf("sortedGroupsWithOrder = %v, want %v", got, want)
		}
	}
}

func TestSetTUIConnectedReleasesIdleCachesAndBoundsRing(t *testing.T) {
	c := &Controller{
		connections: []mihomo.Connection{{ID: "c1"}},
		rules:       []mihomo.Rule{{Type: "MATCH", Proxy: "DIRECT"}},
	}
	for i := 0; i < activeLogCap+50; i++ {
		c.logs = appendBounded(c.logs, LogEntry{Payload: "line"}, activeLogCap)
	}
	if len(c.logs) != activeLogCap {
		t.Fatalf("len(logs) = %d, want %d", len(c.logs), activeLogCap)
	}
	if cap(c.logs) > activeLogCap*2 {
		t.Fatalf("logs cap grew unexpectedly: %d", cap(c.logs))
	}

	c.SetTUIConnected(true)
	c.SetTUIConnected(false)
	if c.connections != nil || c.rules != nil {
		t.Fatalf("idle caches not released: connections=%v rules=%v", c.connections, c.rules)
	}
	if len(c.logs) != idleLogCap {
		t.Fatalf("idle len(logs) = %d, want %d", len(c.logs), idleLogCap)
	}
}

func TestOnCoreExitIgnoresStoppedState(t *testing.T) {
	dir := t.TempDir()
	st, err := config.LoadSettings(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := paths.Paths{Data: dir, State: filepath.Join(dir, "state")}
	c := &Controller{
		paths:       p,
		settings:    st,
		core:        core.New(p, st),
		systemProxy: system.NewEnvSystemProxy(p),
		state:       StateStopped,
		events:      make(chan Event, 16),
	}
	c.onCoreExit(1, errors.New("exit 1"))
	if c.state != StateStopped || c.lastErr != "" {
		t.Fatalf("stale onCoreExit mutated stopped controller: state=%v err=%q", c.state, c.lastErr)
	}
}

func TestSyncInitialSystemProxyDoesNotOverwriteConcurrentDisable(t *testing.T) {
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Fake gsettings reports manual proxy on port 7890 on the first probe,
	// stalling long enough for SetSystemProxy(false) to race if unguarded.
	gsettings := filepath.Join(fakeBin, "gsettings")
	script := `#!/bin/sh
case "$1 $2 $3" in
  "list-schemas  ") echo "org.gnome.system.proxy" ;;
  "get org.gnome.system.proxy mode") echo "'manual'" ;;
  "get org.gnome.system.proxy.http host") sleep 0.08; echo "'127.0.0.1'" ;;
  "get org.gnome.system.proxy.http port") echo "7900" ;;
  *) exit 0 ;;
esac
`
	if err := os.WriteFile(gsettings, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+":/usr/bin:/bin")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")

	p := paths.Paths{
		Data:       dir,
		Profiles:   filepath.Join(dir, "profiles"),
		Settings:   filepath.Join(dir, "settings.json"),
		ProfileIdx: filepath.Join(dir, "profiles.json"),
		State:      filepath.Join(dir, "state"),
	}
	if err := os.MkdirAll(p.State, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadSettings(p.Settings)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := config.LoadProfiles(p.ProfileIdx, p.Profiles)
	if err != nil {
		t.Fatal(err)
	}
	c := &Controller{
		paths:       p,
		settings:    st,
		profiles:    profiles,
		core:        core.New(p, st),
		systemProxy: system.NewSystemProxy(p),
		state:       StateStopped,
		events:      make(chan Event, 32),
	}

	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		c.syncInitialSystemProxy()
	}()
	time.Sleep(15 * time.Millisecond)
	if err := c.SetSystemProxy(false); err != nil {
		t.Fatalf("SetSystemProxy(false): %v", err)
	}
	<-syncDone

	if c.Snapshot().SystemProxy {
		t.Fatal("syncInitialSystemProxy restored proxyActive=true after SetSystemProxy(false)")
	}
	if c.Settings().SystemProxyPreference {
		t.Fatal("syncInitialSystemProxy restored SystemProxyPreference=true after SetSystemProxy(false)")
	}
}

func TestSetSystemProxyDisableFailurePreservesActiveState(t *testing.T) {
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	gsettings := filepath.Join(fakeBin, "gsettings")
	script := `#!/bin/sh
case "$1 $2 $3" in
  "list-schemas  ") echo "org.gnome.system.proxy" ;;
  "get org.gnome.system.proxy mode") echo "'manual'" ;;
  "get org.gnome.system.proxy.http host") echo "'127.0.0.1'" ;;
  "get org.gnome.system.proxy.http port") echo "7900" ;;
  "set org.gnome.system.proxy mode") exit 1 ;;
  *) exit 0 ;;
esac
`
	if err := os.WriteFile(gsettings, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+":/usr/bin:/bin")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")

	p := paths.Paths{
		Data:       dir,
		Profiles:   filepath.Join(dir, "profiles"),
		Settings:   filepath.Join(dir, "settings.json"),
		ProfileIdx: filepath.Join(dir, "profiles.json"),
		State:      filepath.Join(dir, "state"),
	}
	if err := os.MkdirAll(p.State, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadSettings(p.Settings)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := config.LoadProfiles(p.ProfileIdx, p.Profiles)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Set(func(s *config.Settings) { s.SystemProxyPreference = true })
	c := &Controller{
		paths:       p,
		settings:    st,
		profiles:    profiles,
		core:        core.New(p, st),
		systemProxy: system.NewSystemProxy(p),
		state:       StateStopped,
		proxyActive: true,
		events:      make(chan Event, 32),
	}

	if err := c.SetSystemProxy(false); err == nil {
		t.Fatal("expected SetSystemProxy(false) error when gsettings fails")
	}
	if !c.Snapshot().SystemProxy {
		t.Fatal("proxyActive became false despite Disable failure while proxy remained enabled")
	}
	if !c.Settings().SystemProxyPreference {
		t.Fatal("SystemProxyPreference was cleared despite proxy remaining active")
	}
}

func TestSetSystemProxySurfacesSettingsSaveFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only test skipped as root")
	}
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "cfg")
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-cfg"))

	p := paths.Paths{
		Data:       dir,
		Config:     cfgDir,
		Profiles:   filepath.Join(dir, "profiles"),
		Settings:   filepath.Join(cfgDir, "settings.json"),
		ProfileIdx: filepath.Join(cfgDir, "profiles.json"),
		State:      stateDir,
	}
	st, err := config.LoadSettings(p.Settings)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := config.LoadProfiles(p.ProfileIdx, p.Profiles)
	if err != nil {
		t.Fatal(err)
	}
	c := &Controller{
		paths:       p,
		settings:    st,
		profiles:    profiles,
		core:        core.New(p, st),
		systemProxy: system.NewEnvSystemProxy(p),
		state:       StateRunning,
		events:      make(chan Event, 32),
	}

	if err := os.Chmod(cfgDir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(cfgDir, 0o755) }()

	err = c.SetSystemProxy(true)
	if err == nil || !strings.Contains(err.Error(), "保存设置失败") {
		t.Fatalf("expected settings save failure error, got %v", err)
	}
	if !c.Snapshot().SystemProxy {
		t.Fatal("proxyActive should reflect applied system proxy even when settings write fails")
	}
	if c.Settings().SystemProxyPreference {
		t.Fatal("SystemProxyPreference should stay rolled back in memory when write fails")
	}
}

func TestSetSystemProxySurfacesSkippedSessionSync(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-cfg"))
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")

	p := paths.Paths{
		Data:       dir,
		Config:     filepath.Join(dir, "cfg"),
		Profiles:   filepath.Join(dir, "profiles"),
		Settings:   filepath.Join(dir, "cfg", "settings.json"),
		ProfileIdx: filepath.Join(dir, "cfg", "profiles.json"),
		State:      filepath.Join(dir, "state"),
	}
	if err := os.MkdirAll(p.Config, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.State, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadSettings(p.Settings)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := config.LoadProfiles(p.ProfileIdx, p.Profiles)
	if err != nil {
		t.Fatal(err)
	}
	c := &Controller{
		paths:       p,
		settings:    st,
		profiles:    profiles,
		core:        core.New(p, st),
		systemProxy: system.NewEnvSystemProxy(p),
		state:       StateRunning,
		events:      make(chan Event, 32),
	}

	if err := c.SetSystemProxy(true); err != nil {
		t.Fatal(err)
	}
	warned := false
	for len(c.events) > 0 {
		ev := <-c.events
		if ev.Type != EventToast {
			continue
		}
		if toast, ok := ev.Data.(Toast); ok && toast.Level == "warn" && strings.Contains(toast.Text, "无可用会话同步工具") {
			warned = true
		}
	}
	if !warned {
		t.Fatal("expected a warn toast for skipped session sync")
	}
}
