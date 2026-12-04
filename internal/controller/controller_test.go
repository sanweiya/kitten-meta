package controller

import (
	"strings"
	"testing"

	"github.com/cx/kitten-meta/internal/mihomo"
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
