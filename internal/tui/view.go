package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/controller"
)

// View implements tea.Model.
func (m *Model) View() string {
	if !m.ready || m.width <= 0 {
		return "Kitten Meta\n\n正在启动…"
	}
	m.mouseZones = m.mouseZones[:0]
	if m.width < 56 || m.height < 16 {
		msg := fmt.Sprintf("终端太小（%d×%d）\n请调整到至少 56×16，推荐 100×30", m.width, m.height)
		return lipglossPlaceStyle(m.width, m.height, lipgloss.NewStyle().Foreground(cAmber).Render(msg))
	}
	if m.modal != nil {
		return m.viewModal()
	}
	header := m.renderHeader()
	footer := m.renderFooter()
	bodyH := m.height - 2
	if bodyH < 4 {
		bodyH = 4
	}
	if m.compact {
		tabs := m.renderTabs(m.width)
		m.addTabZones()
		m.zoneBaseX = 0
		m.zoneBaseY = 4
		content := strings.Join(m.renderContent(m.width, bodyH-1), "\n")
		body := lipgloss.JoinVertical(lipgloss.Left, tabs, content)
		return lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
	}
	sideW := 22
	if m.width < 90 {
		sideW = 20
	}
	contentW := m.width - sideW
	side := m.renderSidebar(sideW, bodyH)
	m.addSidebarZones(sideW, bodyH)
	m.zoneBaseX = sideW
	m.zoneBaseY = 3
	content := strings.Join(m.renderContent(contentW, bodyH), "\n")
	body := lipgloss.JoinHorizontal(lipgloss.Top, side, content)
	return lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
}

func (m *Model) renderHeader() string {
	now := time.Now().Format("15:04")
	brand := lipgloss.NewStyle().Foreground(cMint).Bold(true).Render("KITTEN META")
	if m.compact {
		brand += "  " + dot(string(m.snap.State)) + " " + lipgloss.NewStyle().Foreground(stateColor(string(m.snap.State))).Render(stateLabel(string(m.snap.State)))
	}
	profile := dimStyle.Render(fitPlain(emptyIf(m.snap.ProfileName, "未选择配置"), max(8, m.width/4)))
	mode := chip(modeLabel(m.snap.Mode)+"模式", cBlue)
	right := profile + mutedStyle.Render("  ·  ") + mode + mutedStyle.Render("  ·  ") + mutedStyle.Render(now)
	return padANSI(alignRow(brand, right, m.width), m.width)
}

func (m *Model) addTabZones() {
	x := 0
	for _, p := range pages {
		label := fmt.Sprintf("%d %s", int(p.page)+1, p.title)
		w := lipgloss.Width(label) + 2
		page := p.page
		m.addZone(x, 1, w, 1, func() tea.Cmd { return m.navigate(page, true) })
		x += w + 1
	}
}

func (m *Model) addSidebarZones(sideW, bodyH int) {
	navY := 1
	if bodyH >= 26 {
		navY = 5
	}
	for i, p := range pages {
		page := p.page
		m.addZone(0, navY+i, sideW, 1, func() tea.Cmd { return m.navigate(page, true) })
	}
}

func (m *Model) renderTabs(w int) string {
	var parts []string
	for _, p := range pages {
		label := fmt.Sprintf("%d %s", int(p.page)+1, p.title)
		if p.page == m.page {
			parts = append(parts, lipgloss.NewStyle().Reverse(true).Foreground(cMint).Bold(true).Padding(0, 1).Render(label))
		} else {
			parts = append(parts, lipgloss.NewStyle().Foreground(cDim).Padding(0, 1).Render(label))
		}
	}
	line := strings.Join(parts, " ")
	return flatBox(w, 1, []string{line}, cPanel)
}

func (m *Model) renderSidebar(w, h int) string {
	top := make([]string, 0, h)
	if h >= 26 {
		top = append(top,
			sidebarArt(w, "/\\_/\\", cFg),
			sidebarArt(w, "( o.o )", cFg),
			sidebarArt(w, " > ^ <", cFg),
			"",
		)
	}
	for _, p := range pages {
		active := p.page == m.page
		gutter := "  "
		if active {
			gutter = "▌ "
		}
		label := fmt.Sprintf("%s%d  %s %s", gutter, int(p.page)+1, p.icon, p.title)
		if active {
			top = append(top, activeNavStyle.Render(padANSI(fitPlain(label, w), w)))
		} else {
			top = append(top, dimStyle.Render(padANSI(fitPlain(label, w), w)))
		}
	}
	var footer []string
	if h >= 20 {
		footer = append(footer, "")
		footer = append(footer, sidebarLine(" "+strings.Repeat("─", max(4, w-2)), cBorder))
		footer = append(footer, sidebarLine(" "+dot(string(m.snap.State))+" "+stateLabel(string(m.snap.State)), cFg))
		footer = append(footer, sidebarLine(" ↓ "+humanSpeed(m.metrics.Down), cMint))
		footer = append(footer, sidebarLine(" ↑ "+humanSpeed(m.metrics.Up), cBlue))
		if m.snap.State == controller.StateError && m.snap.Error != "" {
			footer = append(footer, sidebarLine(" ! "+fitPlain(firstLine(m.snap.Error), w-3), cCoral))
		}
	}
	lines := top
	if len(lines)+len(footer) <= h {
		for len(lines) < h-len(footer) {
			lines = append(lines, "")
		}
		lines = append(lines, footer...)
	} else {
		lines = append(lines, footer...)
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	for i := range lines {
		lines[i] = padANSI(lines[i], w)
	}
	return strings.Join(lines, "\n")
}

func sidebarArt(w int, text string, color lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(color).Render(center(text, w))
}

func sidebarLine(text string, color lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(color).Render(text)
}

func (m *Model) renderContent(w, h int) []string {
	if w < 10 || h < 4 {
		return nil
	}
	info := m.page.info()
	title := lipgloss.NewStyle().Foreground(cFg).Background(cBg).Bold(true).Render(info.title)
	subtitle := dimStyle.Render(info.subtitle)
	left := title + "  " + subtitle
	if m.width < 100 {
		left = title + "  " + dimStyle.Render(fitPlain(info.subtitle, max(10, w-10)))
	}
	right := ""
	if m.search != "" {
		right = chip("/ "+fitPlain(m.search, 18), cAmber)
	}
	header := padANSI(alignRow(left, right, w), w)
	rule := mutedStyle.Render(strings.Repeat("─", w))
	bodyH := h - 2
	var body []string
	switch m.page {
	case PageOverview:
		body = m.renderOverview(w, bodyH)
	case PageProxies:
		body = m.renderProxies(w, bodyH)
	case PageProfiles:
		body = m.renderProfiles(w, bodyH)
	case PageConnections:
		body = m.renderConnections(w, bodyH)
	case PageRules:
		body = m.renderRules(w, bodyH)
	case PageLogs:
		body = m.renderLogs(w, bodyH)
	case PageSettings:
		body = m.renderSettings(w, bodyH)
	}
	for len(body) < bodyH {
		body = append(body, strings.Repeat(" ", w))
	}
	if len(body) > bodyH {
		body = body[:bodyH]
	}
	lines := []string{header, rule}
	lines = append(lines, body...)
	return lines
}

func (m *Model) renderFooter() string {
	var left, right string
	switch {
	case m.cmdMode:
		left = ":" + m.cmdInput.View()
		right = "Enter 执行 · Esc 取消"
	case m.searchMode:
		left = "/" + m.searchInput.View()
		right = "Enter 确认 · Esc 清除"
	default:
		left = m.footerHints()
		right = m.footerStatus()
		if right != "" && lipgloss.Width(left)+lipgloss.Width(right) > m.width {
			left = right
			right = "? 帮助"
		}
	}
	if m.cmdMode || m.searchMode {
		line := alignRow(left, right, m.width)
		return padANSI(line, m.width)
	}
	rw := lipgloss.Width(right)
	if rw > m.width {
		right = fitANSI(right, m.width)
		rw = m.width
	}
	leftW := max(0, m.width-rw)
	return padANSI(fitANSI(left, leftW), leftW) + right
}

func (m *Model) footerHints() string {
	if m.compact {
		switch m.page {
		case PageOverview:
			return " s 代理  t TUN  l LAN  S 开关  ? 帮助  : 命令"
		case PageProxies:
			return " ↑↓ 选择  Tab 列  Enter 使用  t 测速  / 搜索"
		case PageProfiles:
			return " n 新增  Enter 使用  u 更新  e 编辑  d 删除"
		case PageConnections:
			return " ↑↓ 选择  x 关闭  X 全断  o 排序  / 搜索"
		case PageRules:
			return " ↑↓ 选择  PgUp/PgDn  / 搜索  r 刷新"
		case PageLogs:
			return " 1–4 级别  p 暂停  f 跟随  c 清空  / 搜索"
		case PageSettings:
			return " ↑↓ 选择  Enter 编辑  i 内核  y 授权  R 重启"
		}
	}
	base := " ? 帮助   / 搜索   : 命令   q 关闭界面"
	switch m.page {
	case PageOverview:
		return " s 系统代理  t TUN  l 局域网  a 开机启动  S 启动/停止  i 更新内核" + base
	case PageProxies:
		return " ↑↓ 选择  Tab 切换组/节点  Enter 使用  t 测速  T 测组  r 刷新" + base
	case PageProfiles:
		return " n 新增  Enter 使用  u 更新  e 编辑  d 删除  R 重命名  a 自动更新" + base
	case PageConnections:
		return " ↑↓ 选择  x 关闭  X 全部断开  o 排序  r 刷新" + base
	case PageRules:
		return " ↑↓ 选择  PgUp/PgDn 翻页  r 刷新" + base
	case PageLogs:
		return " 1–4 级别  p 暂停  f 跟随  c 清空  s 导出" + base
	case PageSettings:
		return " ↑↓ 选择  Enter 切换/编辑  i 更新内核  y 授权 TUN  R 重启" + base
	}
	return base
}

func (m *Model) footerStatus() string {
	if m.busy != "" {
		spinner := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		return amberStyle.Render(spinner[m.spinner%len(spinner)] + " " + m.busy + "…")
	}
	if !m.toast.Until.IsZero() {
		color := cBlue
		if m.toast.Level == "error" {
			color = cCoral
		} else if m.toast.Level == "success" {
			color = cMint
		}
		return lipgloss.NewStyle().Foreground(color).Render("● " + firstLine(m.toast.Text))
	}
	if m.pendingRestart {
		return amberStyle.Render("● 设置待重启生效（R）")
	}
	if m.snap.State == controller.StateError && m.snap.Error != "" {
		return coralStyle.Render("● " + firstLine(m.snap.Error))
	}
	return ""
}

func emptyState(w, h int, title, hint string) []string {
	if h < 3 {
		h = 3
	}
	lines := make([]string, 0, h)
	pad := max(0, (h-3)/2)
	for i := 0; i < pad; i++ {
		lines = append(lines, strings.Repeat(" ", w))
	}
	lines = append(lines,
		center(mintStyle.Render("◇ "+title), w),
		center(dimStyle.Render(hint), w),
	)
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return lines[:h]
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
