package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/controller"
	"github.com/cx/kitten-meta/internal/mihomo"
)

func testModel() *Model {
	settings := config.Defaults()
	settings.Compact = false
	m := &Model{
		width:    120,
		height:   36,
		ready:    true,
		page:     PageOverview,
		settings: settings,
		snap: controller.Snapshot{
			State:         controller.StateRunning,
			ProfileName:   "本地直连",
			Mode:          "rule",
			MixedPort:     7900,
			APIPort:       19098,
			CoreVersion:   "v1.19.34",
			CoreInstalled: true,
			CurrentGroup:  "节点选择",
			CurrentNode:   "DIRECT",
		},
		metrics: controller.Metrics{Down: 1200, Up: 300, Connections: 2, Memory: 48 << 20},
		history: []controller.Sample{
			{At: time.Now().Add(-2 * time.Second), Down: 1000, Up: 200},
			{At: time.Now(), Down: 1200, Up: 300},
		},
		logs: []controller.LogEntry{
			{At: time.Now(), Level: "info", Payload: "RESTful API listening at 127.0.0.1:19098"},
			{At: time.Now(), Level: "warning", Payload: "test warning"},
		},
		proxies: controller.ProxiesView{
			Groups: []string{"节点选择", "GLOBAL"},
			Nodes: map[string]mihomo.Proxy{
				"节点选择":   {Name: "节点选择", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT", "node-a"}},
				"GLOBAL": {Name: "GLOBAL", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT"}},
				"DIRECT": {Name: "DIRECT", Type: "Direct"},
				"node-a": {Name: "node-a", Type: "Shadowsocks", History: []mihomo.HistoryPoint{{Delay: 88}}},
			},
			Order: map[string][]string{
				"节点选择":   {"DIRECT", "node-a"},
				"GLOBAL": {"DIRECT"},
			},
		},
		profiles: []controller.ProfileSummary{
			{Profile: config.Profile{ID: "p1", Name: "本地直连", Kind: config.KindManual, UpdatedAt: time.Now().Unix()}, Current: true, Stats: config.Stats{Proxies: 1, Groups: 1, Rules: 8}},
		},
		connections: []mihomo.Connection{
			{ID: "c1", Metadata: mihomo.ConnectionMetadata{Host: "example.com", Network: "tcp", DestinationPort: "443"}, Download: 1024, Upload: 100, Chains: []string{"DIRECT"}, Rule: "Match"},
		},
		rules: []mihomo.Rule{
			{Type: "DomainSuffix", Payload: "cn", Proxy: "DIRECT"},
			{Type: "Match", Payload: "", Proxy: "节点选择"},
		},
		logFollow: true,
	}
	return m
}

func TestViewAllPages(t *testing.T) {
	for _, size := range []struct{ w, h int }{{120, 36}, {80, 24}, {70, 24}} {
		for page := PageOverview; page < pageCount; page++ {
			m := testModel()
			m.width, m.height = size.w, size.h
			m.compact = m.settings.Compact || m.width < 78
			m.page = page
			m.settingsIdx = 1
			out := m.View()
			lines := strings.Split(out, "\n")
			if len(lines) != size.h {
				t.Fatalf("%dx%d page %v: got %d lines", size.w, size.h, page, len(lines))
			}
			for i, line := range lines {
				if lipgloss.Width(line) != size.w {
					t.Fatalf("%dx%d page %v line %d: width=%d %q", size.w, size.h, page, i, lipgloss.Width(line), line)
				}
			}
		}
	}
}

func TestViewHelpModal(t *testing.T) {
	m := testModel()
	m.openHelp()
	out := m.View()
	lines := strings.Split(out, "\n")
	if len(lines) != m.height {
		t.Fatalf("modal lines = %d", len(lines))
	}
	for i, line := range lines {
		if lipgloss.Width(line) != m.width {
			t.Fatalf("modal line %d width=%d", i, lipgloss.Width(line))
		}
	}
}

func TestSearchAndCommandInputs(t *testing.T) {
	m := testModel()
	m.searchInput = textinput.New()
	m.cmdInput = textinput.New()
	m.searchMode = true
	m.search = "DIRECT"
	m.searchInput.SetValue("DIRECT")
	m.searchInput.Focus()
	out := m.View()
	if !strings.Contains(out, "DIRECT") {
		t.Fatal("search value not rendered")
	}
	m.searchMode = false
	m.cmdMode = true
	m.cmdInput.SetValue("mode global")
	m.cmdInput.Focus()
	out = m.View()
	if !strings.Contains(out, "mode global") {
		t.Fatal("command value not rendered")
	}
}

func TestMouseSidebarAndSettings(t *testing.T) {
	m := testModel()
	m.View()
	_, _ = m.handleMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 3, Y: 6})
	if m.page != PageProxies {
		t.Fatalf("sidebar click page = %v", m.page)
	}

	m.page = PageSettings
	m.settingsIdx = 2
	m.View()
	_, _ = m.handleMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 25, Y: 4})
	if m.settingsIdx != 1 {
		t.Fatalf("settings click index = %d", m.settingsIdx)
	}
}

func TestMouseCompactTabs(t *testing.T) {
	m := testModel()
	m.width, m.height = 70, 24
	m.compact = true
	m.View()
	var tabs []mouseZone
	for _, z := range m.mouseZones {
		if z.y == 1 {
			tabs = append(tabs, z)
		}
	}
	if len(tabs) != len(pages) {
		t.Fatalf("tab zones = %d", len(tabs))
	}
	z := tabs[1]
	_, _ = m.handleMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: z.x + z.w/2, Y: 1})
	if m.page != PageProxies {
		t.Fatalf("tab click page = %v", m.page)
	}
}

func TestMouseConfirmModal(t *testing.T) {
	m := testModel()
	yes := false
	m.modal = newConfirm("确认", "测试", func() tea.Cmd { yes = true; return nil })
	m.resizeModal()
	m.View()
	if len(m.mouseZones) < 2 {
		t.Fatalf("modal zones = %d", len(m.mouseZones))
	}
	z := m.mouseZones[len(m.mouseZones)-1]
	_, _ = m.handleMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: z.x + 2, Y: z.y})
	if !yes || m.modal != nil {
		t.Fatalf("modal click yes=%v modal=%v", yes, m.modal)
	}
}

func TestFooterShowsFullError(t *testing.T) {
	m := testModel()
	m.snap.State = controller.StateError
	m.snap.Error = "未找到 mihomo 内核，请在设置页按 i 下载"
	out := m.View()
	lines := strings.Split(out, "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(last, m.snap.Error) {
		t.Fatalf("footer truncated: %q", last)
	}
}

func TestCompactSettingsEvent(t *testing.T) {
	m := testModel()
	m.width = 120
	m.settings.Compact = false
	m.compact = false
	m.handleEvent(controller.Event{Type: controller.EventSettings, Data: config.Settings{Compact: true}})
	if !m.settings.Compact || !m.compact {
		t.Fatalf("compact not applied: settings=%v compact=%v", m.settings.Compact, m.compact)
	}
}

func TestMousePromptButtons(t *testing.T) {
	m := testModel()
	called := ""
	m.modal = newPrompt("测试", "输入", "", func(value string) tea.Cmd {
		called = value
		return nil
	})
	m.resizeModal()
	m.View()
	if len(m.mouseZones) < 2 {
		t.Fatalf("prompt zones = %d", len(m.mouseZones))
	}
	z := m.mouseZones[len(m.mouseZones)-1]
	_, _ = m.handleMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: z.x + 2, Y: z.y})
	if m.modal != nil || called != "" {
		t.Fatalf("prompt confirm modal=%v called=%q", m.modal, called)
	}
}

func TestLogsDigitsFilterInsteadOfNavigating(t *testing.T) {
	m := testModel()
	m.page = PageLogs
	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	if m.page != PageLogs {
		t.Fatalf("digit navigated away: page=%v", m.page)
	}
	if m.logLevel != "info" {
		t.Fatalf("log level = %q", m.logLevel)
	}
}

func TestProfilesRUsesRename(t *testing.T) {
	m := testModel()
	m.page = PageProfiles
	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	if m.modal == nil || m.modal.title != "重命名配置" {
		t.Fatalf("R did not open rename: %+v", m.modal)
	}
}
