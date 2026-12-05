package tui

import (
	"context"
	"image/color"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/controller"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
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
	for _, size := range []struct{ w, h int }{{120, 36}, {100, 30}, {80, 24}, {70, 24}, {56, 16}} {
		for page := PageOverview; page < pageCount; page++ {
			m := testModel()
			m.width, m.height = size.w, size.h
			m.compact = m.settings.Compact || m.width < 78
			m.page = page
			m.settingsIdx = 1
			v := m.View()
			if !v.AltScreen || v.MouseMode != tea.MouseModeCellMotion || v.WindowTitle != "Kitten Meta" {
				t.Fatalf("%dx%d page %v view attrs unexpected: AltScreen=%v MouseMode=%v Title=%q", size.w, size.h, page, v.AltScreen, v.MouseMode, v.WindowTitle)
			}
			out := v.Content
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
	out := m.View().Content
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
	out := m.View().Content
	if !strings.Contains(out, "DIRECT") {
		t.Fatal("search value not rendered")
	}
	m.searchMode = false
	m.cmdMode = true
	m.cmdInput.SetValue("mode global")
	m.cmdInput.Focus()
	out = m.View().Content
	if !strings.Contains(out, "mode global") {
		t.Fatal("command value not rendered")
	}
}

func TestMouseSidebarAndSettings(t *testing.T) {
	m := testModel()
	m.View()
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: 3, Y: 8})
	if m.page != PageProxies {
		t.Fatalf("sidebar click page = %v", m.page)
	}

	m.page = PageSettings
	m.settingsIdx = 2
	m.View()
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: 25, Y: 4})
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
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: z.x + z.w/2, Y: 1})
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
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: z.x + 2, Y: z.y})
	if !yes || m.modal != nil {
		t.Fatalf("modal click yes=%v modal=%v", yes, m.modal)
	}
}

func TestFooterShowsFullError(t *testing.T) {
	m := testModel()
	m.snap.State = controller.StateError
	m.snap.Error = "未找到 mihomo 内核，请在设置页按 i 下载"
	out := m.View().Content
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
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: z.x + 2, Y: z.y})
	if m.modal != nil || called != "" {
		t.Fatalf("prompt confirm modal=%v called=%q", m.modal, called)
	}
}

func TestLogsDigitsFilterInsteadOfNavigating(t *testing.T) {
	m := testModel()
	m.page = PageLogs
	_, _ = m.handleKey(tea.KeyPressMsg{Code: '2', Text: "2"})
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
	_, _ = m.handleKey(tea.KeyPressMsg{Code: 'R', Text: "R"})
	if m.modal == nil || m.modal.title != "重命名配置" {
		t.Fatalf("R did not open rename: %+v", m.modal)
	}
}

func TestProxiesSortAndGroupDelay(t *testing.T) {
	m := testModel()
	m.page = PageProxies
	m.proxies = controller.ProxiesView{
		Groups: []string{"节点选择"},
		Nodes: map[string]mihomo.Proxy{
			"节点选择":    {Name: "节点选择", Type: "Selector", Now: "自动选择", All: []string{"slow", "fast", "自动选择", "timeout"}},
			"自动选择":    {Name: "自动选择", Type: "URLTest", Now: "fast", All: []string{"fast", "slow"}},
			"slow":    {Name: "slow", Type: "Shadowsocks", History: []mihomo.HistoryPoint{{Delay: 320}}},
			"fast":    {Name: "fast", Type: "Shadowsocks", History: []mihomo.HistoryPoint{{Delay: 45}}},
			"timeout": {Name: "timeout", Type: "Shadowsocks", History: []mihomo.HistoryPoint{{Delay: 100}, {Delay: 0}}},
		},
		Order: map[string][]string{
			"节点选择": {"slow", "fast", "自动选择", "timeout"},
		},
	}
	// Press 'o' to switch to delay-ascending sort.
	_, _ = m.handleKey(tea.KeyPressMsg{Code: 'o', Text: "o"})
	nodes := m.visibleNodes()
	if len(nodes) != 4 || nodes[0].Name != "fast" && nodes[0].Name != "自动选择" {
		t.Fatalf("delay sort failed: %+v", nodes)
	}
	if nodes[len(nodes)-1].Name != "timeout" {
		t.Fatalf("timed-out node should sort last, got %+v", nodes)
	}
	out := m.View().Content
	if !strings.Contains(out, "超时") {
		t.Fatal("timed out node should render 超时")
	}
}

func TestOverviewSubscriptionHero(t *testing.T) {
	m := testModel()
	m.snap.Subscription = config.Subscription{
		Upload:   1 << 30,
		Download: 2 << 30,
		Total:    10 << 30,
	}
	out := m.View().Content
	if !strings.Contains(out, "订阅流量") {
		t.Fatal("overview hero should show subscription quota when present")
	}
	lines := strings.Split(out, "\n")
	if len(lines) != m.height {
		t.Fatalf("overview lines = %d want %d", len(lines), m.height)
	}
}

func TestMouseClickInfoSettingsDoesNotPanic(t *testing.T) {
	m := testModel()
	m.page = PageSettings
	items := m.settingsItems()
	aboutIdx := -1
	for i, it := range items {
		if it.label == "关于" {
			aboutIdx = i
			break
		}
	}
	if aboutIdx < 0 {
		t.Fatal("about item not found")
	}
	m.settingsIdx = aboutIdx
	m.View()
	z := m.mouseZones[len(m.mouseZones)-1]
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: z.x + 2, Y: z.y})
}

func TestMouseClickProxyGroupKeepsSelectionOnRefresh(t *testing.T) {
	m := testModel()
	m.page = PageProxies
	m.proxies = controller.ProxiesView{
		Groups: []string{"节点选择", "OpenAI", "GLOBAL"},
		Nodes: map[string]mihomo.Proxy{
			"节点选择":   {Name: "节点选择", Type: "Selector", Now: "a", All: []string{"a"}},
			"OpenAI": {Name: "OpenAI", Type: "Selector", Now: "b", All: []string{"b"}},
			"GLOBAL": {Name: "GLOBAL", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT"}},
			"a":      {Name: "a", Type: "Shadowsocks"},
			"b":      {Name: "b", Type: "Shadowsocks"},
		},
		Order: map[string][]string{
			"节点选择":   {"a"},
			"OpenAI": {"b"},
			"GLOBAL": {"DIRECT"},
		},
	}
	m.moveProxyGroup(0) // initializes proxyGroupName to "节点选择"
	m.View()
	// Click the second group ("OpenAI") in the left pane (X inside group box, Y one row below first group).
	var target *mouseZone
	for i := range m.mouseZones {
		z := &m.mouseZones[i]
		if z.x == m.zoneBaseX && z.y > m.zoneBaseY {
			if target != nil {
				target = z
				break
			}
			target = z
		}
	}
	if target == nil {
		t.Fatal("proxy group zone not found")
	}
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: target.x + 2, Y: target.y})
	if m.proxyGroupName != "OpenAI" || m.proxyGroupIdx != 1 {
		t.Fatalf("clicked group = (%d, %q), want (1, OpenAI)", m.proxyGroupIdx, m.proxyGroupName)
	}
	m.syncProxySelection()
	if m.proxyGroupName != "OpenAI" || m.proxyGroupIdx != 1 {
		t.Fatalf("after sync group = (%d, %q), want (1, OpenAI)", m.proxyGroupIdx, m.proxyGroupName)
	}
}

func TestEmojiBorderAlignment(t *testing.T) {
	if got := sanitize("🌩️Cloudflare"); got != "Cloudflare" {
		t.Fatalf("sanitize emoji = %q, want %q", got, "Cloudflare")
	}
	if got := sanitize("🔰 选择节点"); got != "选择节点" {
		t.Fatalf("sanitize emoji+space = %q, want %q", got, "选择节点")
	}
	if got := sanitize("  选择节点"); got != "  选择节点" {
		t.Fatalf("sanitize leading marker space = %q, want %q", got, "  选择节点")
	}
	if got := sanitize("🚀"); got != "—" {
		t.Fatalf("sanitize emoji-only = %q, want %q", got, "—")
	}
	if got := sanitize("⚙ 设置"); got != "⚙ 设置" {
		t.Fatalf("sanitize UI icon = %q, should not alter gear icon", got)
	}
	m := testModel()
	m.page = PageProxies
	m.proxies = controller.ProxiesView{
		Groups: []string{"🔰 选择节点", "🌩️Cloudflare", "☁️OneDrive", "🇨🇳国内网站", "🛡安全"},
		Nodes: map[string]mihomo.Proxy{
			"🔰 选择节点":       {Name: "🔰 选择节点", Type: "Selector", Now: "🌩️Node1", All: []string{"🌩️Node1", "🇨🇳Node2"}},
			"🌩️Cloudflare": {Name: "🌩️Cloudflare", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT", "🌩️Node1"}},
			"☁️OneDrive":   {Name: "☁️OneDrive", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT"}},
			"🇨🇳国内网站":       {Name: "🇨🇳国内网站", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT"}},
			"🛡安全":          {Name: "🛡安全", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT"}},
			"🌩️Node1":      {Name: "🌩️Node1", Type: "Shadowsocks"},
			"🇨🇳Node2":      {Name: "🇨🇳Node2", Type: "Shadowsocks"},
		},
		Order: map[string][]string{
			"🔰 选择节点":       {"🌩️Node1", "🇨🇳Node2"},
			"🌩️Cloudflare": {"DIRECT", "🌩️Node1"},
			"☁️OneDrive":   {"DIRECT"},
			"🇨🇳国内网站":       {"DIRECT"},
			"🛡安全":          {"DIRECT"},
		},
	}
	m.selectProxyGroup(1) // select "🌩️Cloudflare" so it renders in both selected row and right box title
	out := m.View().Content
	if strings.Contains(out, "🌩") || strings.Contains(out, "🔰") || strings.Contains(out, "🇨🇳") {
		t.Fatalf("rendered proxies view still contains emoji: %s", out)
	}
	if !strings.Contains(out, "Cloudflare") || !strings.Contains(out, "选择节点") || !strings.Contains(out, "国内网站") {
		t.Fatalf("rendered proxies view missing expected plain labels: %s", out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != m.height {
		t.Fatalf("lines = %d want %d", len(lines), m.height)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != m.width {
			t.Fatalf("line %d width = %d, want %d: %q", i, w, m.width, line)
		}
	}
	if got := truncateMiddle("https://example.com/🌩️Cloudflare/🇨🇳测试路径/sub", 24); lipgloss.Width(got) > 24 {
		t.Fatalf("truncateMiddle width = %d > 24: %q", lipgloss.Width(got), got)
	}
}

func TestProxiesLeftRightSwitchesFocus(t *testing.T) {
	m := testModel()
	m.page = PageProxies
	m.proxyFocus = 0
	_, _ = m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight})
	if m.proxyFocus != 1 {
		t.Fatalf("right arrow should focus node column, got %d", m.proxyFocus)
	}
	_, _ = m.handleKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.proxyFocus != 0 {
		t.Fatalf("left arrow should focus group column, got %d", m.proxyFocus)
	}
	m.compact = false
	if !strings.Contains(ansiStripTest(m.View().Content), "←→ 切列") {
		t.Fatal("proxies footer should show ←→ 切列")
	}
	m.compact = true
	if !strings.Contains(ansiStripTest(m.View().Content), "←→ 切列") {
		t.Fatal("compact proxies footer should show ←→ 切列")
	}
}

func TestProfilesActionsAndAddButton(t *testing.T) {
	m := testModel()
	m.page = PageProfiles
	out := ansiStripTest(m.View().Content)
	if strings.Contains(out, "配置预览") {
		t.Fatal("profiles page should no longer render 配置预览")
	}
	for _, want := range []string{"+ 新增配置", "更新", "编辑配置", "重命名", "上移", "下移", "删除"} {
		if !strings.Contains(out, want) {
			t.Fatalf("profiles page missing %q", want)
		}
	}
	// Footer hints should include R 重命名 in both normal and compact modes.
	if !strings.Contains(m.footerHints(), "重命名") {
		t.Fatal("normal profiles footer should include 重命名")
	}
	m.compact = true
	if !strings.Contains(m.footerHints(), "重命名") {
		t.Fatal("compact profiles footer should include 重命名")
	}
	m.compact = false
	out = m.View().Content
	_ = out

	// Click "+ 新增配置" row at the bottom of the left list (zone x == m.zoneBaseX, second row inside list box).
	var plusZone *mouseZone
	for i := range m.mouseZones {
		z := &m.mouseZones[i]
		if z.x == m.zoneBaseX && z.y == m.zoneBaseY+3 {
			plusZone = z
			break
		}
	}
	if plusZone == nil {
		t.Fatal("+ add button zone not found")
	}
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: plusZone.x + 2, Y: plusZone.y})
	if m.modal == nil || m.modal.title != "新增配置" {
		t.Fatalf("clicking + did not open add modal: %+v", m.modal)
	}
	m.modal = nil

	// Click "删除" button (last registered detail button zone).
	delZone := m.mouseZones[len(m.mouseZones)-1]
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: delZone.x + 1, Y: delZone.y})
	if m.modal == nil || m.modal.title != "删除配置" {
		t.Fatalf("clicking 删除 did not open delete modal: %+v", m.modal)
	}
}

func TestProxiesDefaultSelectsActiveNode(t *testing.T) {
	m := testModel()
	m.page = PageProxies
	m.proxies = controller.ProxiesView{
		Groups: []string{"节点选择", "自动选择"},
		Nodes: map[string]mihomo.Proxy{
			"节点选择":   {Name: "节点选择", Type: "Selector", Now: "node-b", All: []string{"node-a", "node-b", "node-c"}},
			"自动选择":   {Name: "自动选择", Type: "URLTest", Now: "node-c", All: []string{"node-a", "node-b", "node-c"}},
			"node-a": {Name: "node-a", Type: "Shadowsocks"},
			"node-b": {Name: "node-b", Type: "Shadowsocks"},
			"node-c": {Name: "node-c", Type: "Shadowsocks"},
		},
		Order: map[string][]string{
			"节点选择": {"node-a", "node-b", "node-c"},
			"自动选择": {"node-a", "node-b", "node-c"},
		},
	}
	m.proxyGroupIdx = 0
	m.proxyGroupName = ""
	m.proxyNodeIdx = 0
	m.proxyNodeName = ""
	m.syncProxySelection()
	if m.proxyNodeIdx != 1 || m.proxyNodeName != "node-b" {
		t.Fatalf("initial active node = (%d, %q), want (1, node-b)", m.proxyNodeIdx, m.proxyNodeName)
	}
	m.selectProxyGroup(1)
	if m.proxyNodeIdx != 2 || m.proxyNodeName != "node-c" {
		t.Fatalf("switched group active node = (%d, %q), want (2, node-c)", m.proxyNodeIdx, m.proxyNodeName)
	}
}

func TestSidebarCatAlignmentAndWidth(t *testing.T) {
	for _, state := range []string{"running", "starting", "error", "stopped"} {
		for _, w := range []int{18, 20} {
			lines := renderSidebarCat(w, state)
			if len(lines) != 4 {
				t.Fatalf("state %s w=%d: len=%d, want 4", state, w, len(lines))
			}
			var leadCols []int
			for i, line := range lines {
				if gw := lipgloss.Width(line); gw != w {
					t.Fatalf("state %s w=%d line %d width=%d, want %d", state, w, i, gw, w)
				}
				plain := ansiStripTest(line)
				trimmed := strings.TrimLeft(plain, " ")
				leadCols = append(leadCols, len([]rune(plain))-len([]rune(trimmed)))
			}
			// Sprite columns align vertically across rows: rows 0, 2, 3 start 1 col inset from row 1.
			if leadCols[1]+1 != leadCols[0] || leadCols[0] != leadCols[2] || leadCols[2] != leadCols[3] {
				t.Fatalf("state %s w=%d cat sprite left alignment mismatch: %v", state, w, leadCols)
			}
		}
	}
}

func TestProfileButtonsVisibleBrackets(t *testing.T) {
	m := testModel()
	row := m.renderProfileButtonRow(0, 0, 0, 60, []profileButton{
		{label: "编辑配置", fg: cFg},
	})
	if !strings.Contains(row, "[ ") || !strings.Contains(row, " ]") {
		t.Fatalf("unexpected button row %q", row)
	}
	if strings.Contains(row, "38;2;43;52;68m[") {
		t.Fatalf("button brackets still use barely-visible cBorder color: %q", row)
	}
}

func TestRenderHeaderModesAndWidths(t *testing.T) {
	m := testModel()
	m.width = 120
	m.compact = false
	hdr := ansiStripTest(m.renderHeader())
	if lipgloss.Width(hdr) != 120 {
		t.Fatalf("normal header width = %d, want 120", lipgloss.Width(hdr))
	}
	if !strings.HasPrefix(hdr, "  KITTEN META") || strings.Contains(hdr, "已连接") {
		t.Fatalf("normal header unexpected left content: %q", hdr)
	}
	if !strings.HasSuffix(hdr, "  ") {
		t.Fatalf("normal header should have 2-space right margin: %q", hdr)
	}

	// Compact mode at minimum width 56 with a long profile name: keeps status, mode, clock, and 1-space margins.
	m.width = 56
	m.compact = true
	m.snap.ProfileName = "VeryLongSubscriptionNameThatMustShrink"
	hdr = ansiStripTest(m.renderHeader())
	if lipgloss.Width(hdr) != 56 {
		t.Fatalf("compact header width = %d, want 56", lipgloss.Width(hdr))
	}
	if !strings.HasPrefix(hdr, " KITTEN META  ● 已连接") {
		t.Fatalf("compact header unexpected left content: %q", hdr)
	}
	if !strings.Contains(hdr, "[规则模式]") || !strings.HasSuffix(hdr, " ") || strings.HasSuffix(hdr, "…") {
		t.Fatalf("compact narrow header truncated mode/clock: %q", hdr)
	}
}

func TestCompactTabsFitAtMinWidth(t *testing.T) {
	m := testModel()
	m.width = 56
	m.height = 16
	m.compact = true
	out := m.View().Content
	lines := strings.Split(out, "\n")
	tabRow := ansiStripTest(lines[1])
	if !strings.Contains(tabRow, "7 设") {
		t.Fatalf("last compact tab missing at width 56: %q", tabRow)
	}
	pageTitleRow := ansiStripTest(lines[2])
	if !strings.HasPrefix(pageTitleRow, " 概览  ") {
		t.Fatalf("compact page title missing 1-space left indent: %q", pageTitleRow)
	}
	var tabZones []mouseZone
	for _, z := range m.mouseZones {
		if z.y == 1 {
			tabZones = append(tabZones, z)
		}
	}
	if len(tabZones) != len(pages) {
		t.Fatalf("compact tab zones = %d, want %d", len(tabZones), len(pages))
	}
	lastZone := tabZones[len(tabZones)-1]
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: lastZone.x + 1, Y: 1})
	if m.page != PageSettings {
		t.Fatalf("clicking last compact tab selected %v, want PageSettings", m.page)
	}
}

type modeRecordBackend struct {
	quietBackend
	modes  []string
	toggle int
}

func (b *modeRecordBackend) SetMode(mode string) error {
	b.modes = append(b.modes, mode)
	return nil
}

func (b *modeRecordBackend) Toggle(context.Context) error {
	b.toggle++
	return nil
}

func TestSidebarNoProxyBadgeAndBottomSpacing(t *testing.T) {
	m := testModel()
	m.width = 120
	m.height = 36
	m.compact = false
	m.snap.SystemProxy = true
	m.settings.TUN = false
	m.snap.Error = ""

	side := ansiStripTest(m.renderSidebar(22, 34))
	lines := strings.Split(side, "\n")
	if len(lines) != 34 {
		t.Fatalf("sidebar lines = %d, want 34", len(lines))
	}
	if strings.Contains(lines[len(lines)-1], "代理") {
		t.Fatalf("sidebar bottom should not show 代理 badge: %q", side)
	}
	if !strings.Contains(lines[len(lines)-2], "↑ ") {
		t.Fatalf("upload speed should remain one row above sidebar bottom; last two lines: %q / %q", lines[len(lines)-2], lines[len(lines)-1])
	}
	if strings.TrimSpace(strings.TrimSuffix(lines[len(lines)-1], "│ ")) != "" {
		t.Fatalf("bottom spacer row should be blank when TUN and error are absent: %q", lines[len(lines)-1])
	}
}

func runTestCmd(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	switch v := msg.(type) {
	case tea.BatchMsg:
		for _, sub := range v {
			runTestCmd(m, sub)
		}
	case actionDoneMsg:
		m.Update(v)
	}
}

func TestMouseModeSwitchingHeaderOverviewProxiesAndSettings(t *testing.T) {
	rec := &modeRecordBackend{}
	m := testModel()
	m.ctrl = rec
	m.width = 100
	m.height = 30
	m.compact = false

	// 1. Click header [规则模式] chip -> opens modalMode, then click "全局模式" option.
	hdr := ansiStripTest(m.View().Content)
	hdrIdx := strings.Index(hdr, "[规则模式]")
	if hdrIdx < 0 {
		t.Fatalf("header missing mode chip: %q", hdr)
	}
	modeX := lipgloss.Width(hdr[:hdrIdx])
	_, _ = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: modeX + 1, Y: 0})
	if m.modal == nil || m.modal.kind != modalMode {
		t.Fatalf("clicking header mode chip did not open modalMode: %+v", m.modal)
	}
	m.View()
	// Option 1 (index 1) is "全局模式".
	var globalOptZone *mouseZone
	for i := range m.mouseZones {
		z := &m.mouseZones[i]
		if i == 1 {
			globalOptZone = z
			break
		}
	}
	if globalOptZone == nil {
		t.Fatal("modalMode option zone missing")
	}
	_, cmd := m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: globalOptZone.x + 2, Y: globalOptZone.y})
	if m.modal != nil {
		t.Fatalf("modalMode did not close after option click")
	}
	if cmd == nil {
		t.Fatal("expected setModeCmd after clicking modalMode option")
	}
	runTestCmd(m, cmd)
	if len(rec.modes) != 1 || rec.modes[0] != "global" {
		t.Fatalf("SetMode calls after modal click = %v, want [global]", rec.modes)
	}

	// 2. Click [直连] pill directly on Overview hero row, and verify status click still toggles core.
	m.page = PageOverview
	out := ansiStripTest(m.View().Content)
	lines := strings.Split(out, "\n")
	heroRowY := m.zoneBaseY + 1
	rowRunes := lines[heroRowY]
	directByte := strings.Index(rowRunes, "[直连]")
	if directByte < 0 {
		t.Fatalf("overview hero missing [直连] pill: %q", rowRunes)
	}
	directX := lipgloss.Width(rowRunes[:directByte])
	_, cmd = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: directX + 1, Y: heroRowY})
	if cmd == nil {
		t.Fatal("expected setModeCmd when clicking [直连] on Overview")
	}
	runTestCmd(m, cmd)
	if len(rec.modes) != 2 || rec.modes[1] != "direct" {
		t.Fatalf("SetMode calls after Overview click = %v, want [global direct]", rec.modes)
	}

	statusByte := strings.Index(rowRunes, "● 已连接")
	statusX := lipgloss.Width(rowRunes[:statusByte])
	_, cmd = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: statusX + 1, Y: heroRowY})
	if cmd == nil {
		t.Fatal("expected toggleCoreCmd when clicking status on Overview")
	}
	runTestCmd(m, cmd)
	if rec.toggle != 1 {
		t.Fatalf("Toggle calls = %d, want 1", rec.toggle)
	}

	// 3. Click [全局] pill directly on Proxies toolbar.
	m.page = PageProxies
	out = ansiStripTest(m.View().Content)
	lines = strings.Split(out, "\n")
	toolbarY := m.zoneBaseY
	toolbarRow := lines[toolbarY]
	globalByte := strings.Index(toolbarRow, "[全局]")
	if globalByte < 0 {
		t.Fatalf("proxies toolbar missing [全局] pill: %q", toolbarRow)
	}
	globalX := lipgloss.Width(toolbarRow[:globalByte])
	_, cmd = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: globalX + 1, Y: toolbarY})
	if cmd == nil {
		t.Fatal("expected setModeCmd when clicking [全局] on Proxies")
	}
	runTestCmd(m, cmd)
	if len(rec.modes) != 3 || rec.modes[2] != "global" {
		t.Fatalf("SetMode calls after Proxies click = %v, want [global direct global]", rec.modes)
	}

	// 4. Settings page contains 代理模式 item and activating it opens modalMode.
	var foundModeSetting *settingItem
	items := m.settingsItems()
	for i := range items {
		if items[i].label == "代理模式" {
			foundModeSetting = &items[i]
			break
		}
	}
	if foundModeSetting == nil {
		t.Fatal("settings missing 代理模式 item")
	}
	_ = foundModeSetting.activate()
	if m.modal == nil || m.modal.kind != modalMode {
		t.Fatalf("activating 代理模式 setting did not open modalMode: %+v", m.modal)
	}
	// Verify blank separator above [ 取消 ] and clicking [ 取消 ] dismisses modal without changing mode.
	modalOut := ansiStripTest(m.View().Content)
	if !strings.Contains(modalOut, "[ 取消 ]") {
		t.Fatalf("modalMode missing bracketed cancel button: %q", modalOut)
	}
	modalLines := strings.Split(modalOut, "\n")
	directRow, cancelRow := -1, -1
	for idx, l := range modalLines {
		if strings.Contains(l, "直连模式") {
			directRow = idx
		}
		if strings.Contains(l, "[ 取消 ]") {
			cancelRow = idx
		}
	}
	if directRow < 0 || cancelRow != directRow+2 {
		t.Fatalf("expected 1 blank row between 直连模式 (row %d) and [ 取消 ] (row %d)", directRow, cancelRow)
	}
	cancelByte := strings.Index(modalLines[cancelRow], "[ 取消 ]")
	cancelX := lipgloss.Width(modalLines[cancelRow][:cancelByte])
	_, cmd = m.handleMouse(tea.MouseClickMsg{Button: tea.MouseLeft, X: cancelX + 2, Y: cancelRow})
	if m.modal != nil || cmd != nil || len(rec.modes) != 3 {
		t.Fatalf("clicking [ 取消 ] failed: modal=%v cmd=%v modes=%v", m.modal, cmd, rec.modes)
	}
}

func TestOverviewQuickNoTruncationAt100(t *testing.T) {
	m := testModel()
	m.width = 100
	m.height = 30
	m.compact = false
	out := ansiStripTest(m.View().Content)
	if !strings.Contains(out, "[a] 开机启动") {
		t.Fatalf("overview at 100x30 truncated quick toggle: %s", out)
	}
}

func TestOverviewFooterOmitsSearchAndCommandHints(t *testing.T) {
	m := testModel()
	m.page = PageOverview
	for _, compact := range []bool{false, true} {
		m.compact = compact
		hints := ansiStripTest(m.footerHints())
		if strings.Contains(hints, "搜索") || strings.Contains(hints, "命令") {
			t.Fatalf("compact=%v overview footer should omit 搜索/命令, got: %q", compact, hints)
		}
		if !strings.Contains(hints, "帮助") {
			t.Fatalf("compact=%v overview footer should keep 帮助, got: %q", compact, hints)
		}
	}
	m.compact = false
	m.page = PageProxies
	if hints := ansiStripTest(m.footerHints()); !strings.Contains(hints, "搜索") || !strings.Contains(hints, "命令") {
		t.Fatalf("non-overview footer should retain 搜索/命令, got: %q", hints)
	}
}

func TestLightThemeRenderAllPagesAndModal(t *testing.T) {
	t.Cleanup(func() { applyTheme(true) })

	m := testModel()
	darkOut := m.View().Content
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}})

	for _, size := range []struct{ w, h int }{{100, 30}, {70, 24}} {
		for page := PageOverview; page < pageCount; page++ {
			m.width, m.height = size.w, size.h
			m.compact = m.settings.Compact || m.width < 78
			m.page = page
			m.modal = nil
			out := m.View().Content
			lines := strings.Split(out, "\n")
			if len(lines) != size.h {
				t.Fatalf("light %dx%d page %v: got %d lines", size.w, size.h, page, len(lines))
			}
			for i, line := range lines {
				if lipgloss.Width(line) != size.w {
					t.Fatalf("light %dx%d page %v line %d: width=%d", size.w, size.h, page, i, lipgloss.Width(line))
				}
			}
		}
	}

	m.width, m.height = 120, 36
	m.compact = false
	m.page = PageOverview
	lightOut := m.View().Content
	if lightOut == darkOut {
		t.Fatal("light theme View output identical to dark theme")
	}

	m.openHelp()
	modalOut := m.View().Content
	if strings.Contains(modalOut, "48;2;15;17;23m") {
		t.Fatalf("light modal still contains hardcoded dark background escape: %q", modalOut)
	}
}

func ansiStripTest(s string) string {
	var b strings.Builder
	inEsc := false
	for i := 0; i < len(s); i++ {
		if inEsc {
			if s[i] == 'm' {
				inEsc = false
			}
			continue
		}
		if s[i] == '\x1b' {
			inEsc = true
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
