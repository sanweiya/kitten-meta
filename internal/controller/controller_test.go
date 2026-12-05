package controller

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/core"
	"github.com/cx/kitten-meta/internal/mihomo"
	"github.com/cx/kitten-meta/internal/paths"
	"github.com/cx/kitten-meta/internal/system"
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
		systemProxy: system.NewSystemProxy(p),
		state:       StateStopped,
		events:      make(chan Event, 16),
	}
	c.onCoreExit(1, errors.New("exit 1"))
	if c.state != StateStopped || c.lastErr != "" {
		t.Fatalf("stale onCoreExit mutated stopped controller: state=%v err=%q", c.state, c.lastErr)
	}
}
