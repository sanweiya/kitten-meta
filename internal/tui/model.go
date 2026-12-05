package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/controller"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
	"github.com/sanweiya/kitten-meta/internal/paths"
	"github.com/sanweiya/kitten-meta/internal/system"
	"github.com/sanweiya/kitten-meta/internal/version"
)

// Page identifies a main view.
type Page int

const (
	PageOverview Page = iota
	PageProxies
	PageProfiles
	PageConnections
	PageRules
	PageLogs
	PageSettings
	pageCount
)

type pageInfo struct {
	page     Page
	id       string
	title    string
	short    string
	subtitle string
	icon     string
}

var pages = []pageInfo{
	{PageOverview, "overview", "概览", "概", "代理状态、实时流量与快捷控制", "◆"},
	{PageProxies, "proxies", "代理", "代", "按策略组查看节点、切换出口与测试延迟", "◇"},
	{PageProfiles, "profiles", "订阅", "订", "管理机场订阅、本地 YAML 与自动更新", "▤"},
	{PageConnections, "connections", "连接", "连", "查看活动连接、链路与实时流量", "⇄"},
	{PageRules, "rules", "规则", "规", "搜索当前生效的规则与策略", "≡"},
	{PageLogs, "logs", "日志", "志", "内核日志、级别过滤与暂停跟随", "⌁"},
	{PageSettings, "settings", "设置", "设", "端口、内核、系统集成与界面偏好", "⚙"},
}

// Options configures the Bubble Tea model.
type Options struct {
	Controller  Backend
	Paths       paths.Paths
	InitialPage string
	OnPage      func(string)
}

// Toast is a transient message.
type Toast struct {
	Level string
	Text  string
	Until time.Time
}

// Model is the root Bubble Tea model.
type Model struct {
	ctrl Backend
	opts Options

	width   int
	height  int
	ready   bool
	compact bool
	darkBg  bool

	page        Page
	snap        controller.Snapshot
	settings    config.Settings
	metrics     controller.Metrics
	history     []controller.Sample
	logs        []controller.LogEntry
	connections []mihomo.Connection
	rules       []mihomo.Rule
	proxies     controller.ProxiesView
	profiles    []controller.ProfileSummary

	// Proxies page state.
	proxyGroupIdx    int
	proxyNodeIdx     int
	proxyGroupScroll int
	proxyNodeScroll  int
	proxyGroupName   string
	proxyNodeName    string
	proxyFocus       int
	proxySort        int

	// Profiles.
	profileIdx        int
	profileScroll     int
	profileSelectedID string

	// Connections.
	connIdx    int
	connScroll int
	connSort   int

	// Rules.
	ruleIdx    int
	ruleScroll int

	// Logs.
	logScroll   int
	logFollow   bool
	logPause    bool
	logLevel    string
	pendingLogs int

	// Settings.
	settingsIdx    int
	settingsScroll int

	// Inputs.
	searchMode  bool
	searchInput textinput.Model
	search      string

	cmdMode  bool
	cmdInput textinput.Model

	modal *modal

	toast                 Toast
	toastSeq              uint64
	toastPending          bool
	busy                  string
	coreProgress          *controller.CoreProgress
	pendingRestart        bool
	pendingRestartPID     int
	pendingRestartStarted time.Time

	tick             int
	spinner          int
	spinnerActive    bool
	autostart        bool
	lastReconcile    time.Time
	lastRulesRefresh time.Time

	mouseZones []mouseZone
	zoneBaseX  int
	zoneBaseY  int

	lastPageReport string
	pageSaveSeq    uint64
}

// New constructs the TUI model.
func New(opts Options) *Model {
	m := &Model{
		ctrl:          opts.Controller,
		opts:          opts,
		darkBg:        true,
		page:          PageOverview,
		logFollow:     true,
		logLevel:      "",
		snap:          opts.Controller.Snapshot(),
		settings:      opts.Controller.Settings(),
		metrics:       opts.Controller.Metrics(),
		history:       opts.Controller.History(),
		logs:          opts.Controller.Logs(),
		connections:   opts.Controller.Connections(),
		rules:         opts.Controller.Rules(),
		proxies:       opts.Controller.Proxies(),
		proxyFocus:    1,
		profiles:      opts.Controller.Profiles(),
		autostart:     system.AutostartEnabled(),
		lastReconcile: time.Now(),
	}
	m.page = pageFromID(opts.InitialPage)
	if m.page == PageOverview && opts.InitialPage == "" {
		m.page = pageFromID(m.settings.LastPage)
	}
	si := textinput.New()
	si.Prompt = ""
	si.Placeholder = "输入关键词，回车确认"
	si.CharLimit = 128
	m.searchInput = si
	ci := textinput.New()
	ci.Prompt = ""
	ci.Placeholder = "输入命令，例如 mode global / start / page logs"
	ci.CharLimit = 160
	m.cmdInput = ci
	m.syncInputStyles()
	m.syncProxySelection()
	m.syncProfileSelection()
	return m
}

func (m *Model) applyTheme(isDark bool) {
	m.darkBg = isDark
	applyTheme(isDark)
	m.syncInputStyles()
}

func (m *Model) syncInputStyles() {
	styles := adaptiveTextInputStyles()
	m.searchInput.SetStyles(styles)
	m.cmdInput.SetStyles(styles)
	if m.modal != nil && m.modal.kind == modalPrompt {
		m.modal.input.SetStyles(styles)
	}
}

func pageFromID(id string) Page {
	for _, p := range pages {
		if p.id == id || p.title == id {
			return p.page
		}
	}
	switch id {
	case "1":
		return PageOverview
	case "2":
		return PageProxies
	case "3":
		return PageProfiles
	case "4":
		return PageConnections
	case "5":
		return PageRules
	case "6":
		return PageLogs
	case "7":
		return PageSettings
	}
	return PageOverview
}

func (p Page) info() pageInfo {
	if p >= 0 && int(p) < len(pages) {
		return pages[p]
	}
	return pages[0]
}

func (m *Model) currentPageID() string { return m.page.info().id }

func (m *Model) navigate(page Page, push bool) tea.Cmd {
	if page < 0 || page >= pageCount {
		return nil
	}
	m.page = page
	if page == PageProfiles {
		m.syncProfileSelection()
	}
	m.search = ""
	m.searchMode = false
	m.cmdMode = false
	m.cmdInput.Blur()
	m.modal = nil
	id := page.info().id
	if m.opts.OnPage != nil {
		m.opts.OnPage(id)
	}
	m.lastPageReport = id
	var cmds []tea.Cmd
	if cmd := m.enterPageCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.pageSaveSeq++
	if m.ctrl != nil && id != m.settings.LastPage {
		seq := m.pageSaveSeq
		cmds = append(cmds, tea.Tick(600*time.Millisecond, func(time.Time) tea.Msg {
			return saveLastPageMsg{seq: seq, page: id}
		}))
	}
	return tea.Batch(cmds...)
}

func (m *Model) enterPageCmd() tea.Cmd {
	ctrl := m.ctrl
	switch m.page {
	case PageProxies:
		return func() tea.Msg {
			ctrl.RefreshProxies()
			return nil
		}
	case PageConnections:
		return func() tea.Msg {
			ctrl.RefreshConnections()
			return nil
		}
	case PageRules:
		return func() tea.Msg {
			ctrl.RefreshRules()
			return nil
		}
	case PageProfiles:
		return func() tea.Msg { return profilesMsg(ctrl.Profiles()) }
	}
	return nil
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		tea.RequestBackgroundColor,
		m.nextTickCmd(),
		waitEvent(m.ctrl.Events()),
	)
}

func (m *Model) nextTickCmd() tea.Cmd {
	interval := 15 * time.Second
	activePage := m.page == PageOverview || m.page == PageConnections
	if !m.toast.Until.IsZero() ||
		m.snap.State == controller.StateStarting ||
		m.snap.State == controller.StateStopping ||
		(m.snap.State == controller.StateRunning && activePage) {
		interval = time.Second
	}
	return tea.Tick(interval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func spinnerTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg { return spinnerTickMsg(t) })
}

func waitEvent(ch <-chan controller.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return eventMsg(ev)
	}
}

func (m *Model) setToast(level, text string) {
	m.toast = Toast{Level: level, Text: text, Until: time.Now().Add(4 * time.Second)}
	m.toastPending = true
}

func (m *Model) consumeToastCmd() tea.Cmd {
	if !m.toastPending || m.toast.Until.IsZero() {
		m.toastPending = false
		return nil
	}
	m.toastPending = false
	m.toastSeq++
	seq := m.toastSeq
	wait := time.Until(m.toast.Until) + 50*time.Millisecond
	if wait < 50*time.Millisecond {
		wait = 50 * time.Millisecond
	}
	return tea.Tick(wait, func(time.Time) tea.Msg { return toastExpireMsg(seq) })
}

func (m *Model) syncProxySelection() {
	groups := m.proxies.Groups
	if len(groups) == 0 {
		m.proxyGroupIdx, m.proxyNodeIdx = 0, 0
		return
	}
	if m.proxyGroupName != "" {
		for i, name := range groups {
			if name == m.proxyGroupName {
				m.proxyGroupIdx = i
				break
			}
		}
	}
	m.proxyGroupIdx = clamp(m.proxyGroupIdx, 0, len(groups)-1)
	m.proxyGroupName = groups[m.proxyGroupIdx]
	nodes := m.visibleNodes()
	if len(nodes) == 0 {
		m.proxyNodeIdx = 0
		m.proxyNodeName = ""
		return
	}
	if m.proxyNodeName == "" {
		m.selectActiveNodeInGroup()
		return
	}
	matched := false
	for i, n := range nodes {
		if n.Name == m.proxyNodeName {
			m.proxyNodeIdx = i
			matched = true
			break
		}
	}
	if !matched {
		m.selectActiveNodeInGroup()
		return
	}
	m.proxyNodeIdx = clamp(m.proxyNodeIdx, 0, len(nodes)-1)
	m.proxyNodeName = nodes[m.proxyNodeIdx].Name
}

func (m *Model) selectActiveNodeInGroup() {
	nodes := m.visibleNodes()
	if len(nodes) == 0 {
		m.proxyNodeIdx = 0
		m.proxyNodeName = ""
		return
	}
	if p, ok := m.proxies.Nodes[m.currentGroupName()]; ok && p.Now != "" {
		for i, n := range nodes {
			if n.Name == p.Now {
				m.proxyNodeIdx = i
				m.proxyNodeName = n.Name
				return
			}
		}
	}
	m.proxyNodeIdx = 0
	m.proxyNodeName = nodes[0].Name
}

func (m *Model) currentGroupName() string {
	if len(m.proxies.Groups) == 0 {
		return ""
	}
	m.proxyGroupIdx = clamp(m.proxyGroupIdx, 0, len(m.proxies.Groups)-1)
	return m.proxies.Groups[m.proxyGroupIdx]
}

// currentGroupAuto reports whether the selected group is managed by the core
// (URLTest / Fallback / LoadBalance / Relay) and therefore read-only.
func (m *Model) currentGroupAuto() bool {
	p, ok := m.proxies.Nodes[m.currentGroupName()]
	return ok && p.IsGroup() && p.Type != "Selector"
}

func (m *Model) visibleNodes() []mihomo.Proxy {
	group := m.currentGroupName()
	if group == "" {
		return nil
	}
	order := m.proxies.Order[group]
	out := make([]mihomo.Proxy, 0, len(order))
	search := strings.ToLower(strings.TrimSpace(m.search))
	for _, name := range order {
		if search != "" && !strings.Contains(strings.ToLower(name), search) {
			continue
		}
		p, ok := m.proxies.Nodes[name]
		if !ok {
			p = mihomo.Proxy{Name: name, Type: "Proxy"}
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		// Fallback for providers whose order is absent.
		for _, p := range m.proxies.Nodes {
			if p.IsGroup() || p.Name == "DIRECT" || p.Name == "REJECT" {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(p.Name), search) {
				continue
			}
			out = append(out, p)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	}
	switch m.proxySort {
	case 1:
		sort.SliceStable(out, func(i, j int) bool {
			di, dj := m.effectiveDelay(out[i]), m.effectiveDelay(out[j])
			if di > 0 && dj > 0 {
				return di < dj
			}
			if di > 0 {
				return true
			}
			if dj > 0 {
				return false
			}
			return out[i].Name < out[j].Name
		})
	case 2:
		sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	}
	return out
}

func (m *Model) effectiveDelay(p mihomo.Proxy) int {
	if p.IsGroup() && p.Now != "" {
		if target, ok := m.proxies.Nodes[p.Now]; ok {
			return target.Delay()
		}
	}
	return p.Delay()
}

func (m *Model) selectedNode() (mihomo.Proxy, bool) {
	nodes := m.visibleNodes()
	if len(nodes) == 0 {
		return mihomo.Proxy{}, false
	}
	m.proxyNodeIdx = clamp(m.proxyNodeIdx, 0, len(nodes)-1)
	return nodes[m.proxyNodeIdx], true
}

func (m *Model) syncProfileSelection() {
	list := m.filteredProfiles()
	if len(list) == 0 {
		m.profileIdx = 0
		m.profileSelectedID = ""
		return
	}
	if m.profileSelectedID != "" {
		for i, p := range list {
			if p.ID == m.profileSelectedID {
				m.profileIdx = i
				return
			}
		}
	}
	for i, p := range list {
		if p.Current {
			m.profileIdx = i
			m.profileSelectedID = p.ID
			return
		}
	}
	m.profileIdx = clamp(m.profileIdx, 0, len(list)-1)
	m.profileSelectedID = list[m.profileIdx].ID
}

func (m *Model) filteredProfiles() []controller.ProfileSummary {
	search := strings.ToLower(strings.TrimSpace(m.search))
	if search == "" {
		return m.profiles
	}
	out := make([]controller.ProfileSummary, 0, len(m.profiles))
	for _, p := range m.profiles {
		if strings.Contains(strings.ToLower(p.Name+" "+p.KindLabel()), search) {
			out = append(out, p)
		}
	}
	return out
}

func (m *Model) currentProfile() (controller.ProfileSummary, bool) {
	list := m.filteredProfiles()
	if len(list) == 0 {
		return controller.ProfileSummary{}, false
	}
	m.profileIdx = clamp(m.profileIdx, 0, len(list)-1)
	return list[m.profileIdx], true
}

func (m *Model) filteredLogs() []controller.LogEntry {
	search := strings.ToLower(strings.TrimSpace(m.search))
	var out []controller.LogEntry
	for _, e := range m.logs {
		if m.logLevel != "" && !logAtLeast(e.Level, m.logLevel) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(e.Payload), search) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func logAtLeast(level, min string) bool {
	rank := map[string]int{"debug": 0, "info": 1, "warning": 2, "error": 3, "fatal": 3}
	return rank[strings.ToLower(level)] >= rank[min]
}

func (m *Model) filteredConnections() []mihomo.Connection {
	search := strings.ToLower(strings.TrimSpace(m.search))
	out := make([]mihomo.Connection, 0, len(m.connections))
	for _, c := range m.connections {
		if search == "" {
			out = append(out, c)
			continue
		}
		hay := strings.ToLower(c.HostLabel() + " " + c.ChainLabel() + " " + c.Rule + " " + c.Metadata.ProcessPath)
		if strings.Contains(hay, search) {
			out = append(out, c)
		}
	}
	switch m.connSort {
	case 1:
		sort.SliceStable(out, func(i, j int) bool { return out[i].Download+out[i].Upload > out[j].Download+out[j].Upload })
	case 2:
		sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt().After(out[j].StartedAt()) })
	default:
		sort.SliceStable(out, func(i, j int) bool { return out[i].HostLabel() < out[j].HostLabel() })
	}
	return out
}

func (m *Model) filteredRules() []mihomo.Rule {
	search := strings.ToLower(strings.TrimSpace(m.search))
	if search == "" {
		return m.rules
	}
	out := make([]mihomo.Rule, 0, len(m.rules))
	for _, r := range m.rules {
		if strings.Contains(strings.ToLower(r.Type+" "+r.Payload+" "+r.Proxy), search) {
			out = append(out, r)
		}
	}
	return out
}

func (m *Model) currentConnection() (mihomo.Connection, bool) {
	list := m.filteredConnections()
	if len(list) == 0 {
		return mihomo.Connection{}, false
	}
	m.connIdx = clamp(m.connIdx, 0, len(list)-1)
	return list[m.connIdx], true
}

func (m *Model) currentRule() (mihomo.Rule, bool) {
	list := m.filteredRules()
	if len(list) == 0 {
		return mihomo.Rule{}, false
	}
	m.ruleIdx = clamp(m.ruleIdx, 0, len(list)-1)
	return list[m.ruleIdx], true
}

func (m *Model) pageSubtitle() string {
	return m.page.info().subtitle
}

func (m *Model) helpLines() []string {
	return []string{
		"全局",
		"  1–7          切换页面（日志页 1–4 为级别）  Tab / Shift+Tab  循环页面",
		"  /            搜索当前页      :                命令栏",
		"  ?            快捷键帮助      q                关闭 TUI（后台继续）",
		"  Q            停止内核/托盘/后台服务（需确认）",
		"  m            循环代理模式    S                启动 / 停止内核",
		"  r            刷新当前页      R                重启内核",
		"",
		"概览",
		"  s 系统代理    t TUN 模式      l 允许局域网     a 开机启动",
		"  c 复制环境变量  i 下载内核    g 授予 TUN 权限",
		"",
		"代理",
		"  ↑/↓ 选择组或节点  ←/→ 切换列    Enter 使用节点",
		"  t 测节点延迟      T 测整个组    o 切换排序     r 刷新",
		"",
		"订阅",
		"  n 新增  Enter 使用  u 更新  U 全部更新  e 编辑  d 删除",
		"  R 重命名  [/] 上移/下移  a 自动更新开关  x 导出",
		"",
		"连接 / 规则",
		"  ↑/↓ 选择  x 关闭连接  X 全部断开  o 切换排序  r 刷新",
		"",
		"日志",
		"  1 全部 2 info+ 3 warning+ 4 error  p 暂停  f 跟随",
		"  c 清空  s 导出  / 搜索",
		"",
		"设置",
		"  ↑/↓ 选择  Enter 切换 / 编辑  i 检查并安装内核",
		"  y 授权 TUN  o 打开数据目录  R 重启内核",
		"",
		"鼠标",
		"  点击侧栏/顶部标签切页；列表点击选中，订阅/节点/设置再次点击执行",
		"  点击顶部模式标签或 [规则]/[全局]/[直连] 切换模式；点击概览开关",
		"  滚轮滚动列表；点击弹窗选项",
		"",
		"提示：终端里按住 Shift 可选择文本；鼠标点击由终端鼠标上报支持。",
	}
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (m *Model) releaseInfo(rel core.Release) string {
	return fmt.Sprintf("%s → %s", emptyIf(rel.Current, "未安装"), rel.Tag)
}

func emptyIf(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

var _ = version.Version

// ToastMsg asks the running TUI to show a transient message.
type ToastMsg struct {
	Level string
	Text  string
}
