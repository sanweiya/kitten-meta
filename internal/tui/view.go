package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/sanweiya/kitten-meta/internal/controller"
)

// View implements tea.Model.
func (m *Model) View() tea.View {
	v := tea.NewView(m.renderView())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "Kitten Meta"
	return v
}

func (m *Model) renderView() string {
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
	margin := "  "
	if m.compact {
		margin = " "
	}
	brand := margin + lipgloss.NewStyle().Foreground(cMint).Bold(true).Render("KITTEN META")
	if m.compact {
		brand += "  " + dot(string(m.snap.State)) + " " +
			lipgloss.NewStyle().Foreground(stateColor(string(m.snap.State))).Render(stateLabel(string(m.snap.State)))
	}
	mode := chip(modeLabel(m.snap.Mode)+"模式", cBlue)
	rightTail := mutedStyle.Render(" · ") + mutedStyle.Render(now) + margin
	rightFixed := mutedStyle.Render(" · ") + mode + rightTail
	availRight := max(0, m.width-lipgloss.Width(brand)-2)
	right := ""
	if profileMax := availRight - lipgloss.Width(rightFixed); profileMax >= 4 {
		limit := min(max(8, m.width/4), profileMax)
		profile := dimStyle.Render(fitPlain(emptyIf(m.snap.ProfileName, "未选择配置"), limit))
		right = profile + rightFixed
	} else {
		right = fitANSI(mode+rightTail, availRight)
	}
	leftW := max(0, m.width-lipgloss.Width(right))
	modeW := lipgloss.Width(mode)
	modeX := m.width - lipgloss.Width(rightTail) - modeW
	if modeW > 0 && modeX >= leftW && lipgloss.Width(right) >= lipgloss.Width(rightTail)+modeW {
		m.addZone(modeX, 0, modeW, 1, func() tea.Cmd {
			m.modal = newModeModal(m.snap.Mode)
			m.resizeModal()
			return nil
		})
	}
	return padANSI(fitANSI(brand, leftW), leftW) + right
}

func tabLabel(p pageInfo, w int) string {
	title := p.title
	if w < 64 {
		title = p.short
	}
	return fmt.Sprintf("%d %s", int(p.page)+1, title)
}

func (m *Model) addTabZones() {
	x := 0
	for _, p := range pages {
		label := tabLabel(p, m.width)
		w := lipgloss.Width(label) + 2
		page := p.page
		m.addZone(x, 1, w, 1, func() tea.Cmd { return m.navigate(page, true) })
		x += w + 1
	}
}

func (m *Model) addSidebarZones(sideW, bodyH int) {
	navY := 1
	if bodyH >= 26 {
		navY = 7
	}
	for i, p := range pages {
		page := p.page
		m.addZone(0, navY+i, sideW, 1, func() tea.Cmd { return m.navigate(page, true) })
	}
}

func (m *Model) renderTabs(w int) string {
	var parts []string
	for _, p := range pages {
		label := tabLabel(p, w)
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
	innerW := max(8, w-2)
	sep := lipgloss.NewStyle().Foreground(cBorder).Render("│") + " "
	top := make([]string, 0, h)
	if h >= 26 {
		top = append(top, "")
		top = append(top, renderSidebarCat(innerW, string(m.snap.State))...)
		top = append(top, "")
	}
	for _, p := range pages {
		active := p.page == m.page
		gutter := "  "
		if active {
			gutter = "▌ "
		}
		label := fmt.Sprintf("%s%d %s %s", gutter, int(p.page)+1, p.icon, p.title)
		if active {
			top = append(top, activeNavStyle.Render(padANSI(fitPlain(label, innerW), innerW)))
		} else {
			top = append(top, dimStyle.Render(padANSI(fitPlain(label, innerW), innerW)))
		}
	}
	var footer []string
	if h >= 20 {
		footer = append(footer, "")
		footer = append(footer, sidebarLine(" "+strings.Repeat("─", max(4, innerW-2)), cBorder))
		footer = append(footer, sidebarLine(" "+dot(string(m.snap.State))+" "+stateLabel(string(m.snap.State)), cFg))
		footer = append(footer, sidebarLine(" ↓ "+humanSpeed(m.metrics.Down), cMint))
		footer = append(footer, sidebarLine(" ↑ "+humanSpeed(m.metrics.Up), cBlue))
		var extras []string
		if m.settings.TUN {
			extras = append(extras, " "+amberStyle.Render("TUN"))
		}
		if m.snap.State == controller.StateError && m.snap.Error != "" {
			extras = append(extras, sidebarLine(" ! "+fitPlain(firstLine(m.snap.Error), innerW-3), cCoral))
		}
		if len(extras) == 0 {
			// Keep one blank row below speed lines so connection info does not sit flush against the bottom.
			extras = append(extras, "")
		}
		footer = append(footer, extras...)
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
		lines[i] = padANSI(lines[i], innerW) + sep
	}
	return strings.Join(lines, "\n")
}

func renderSidebarCat(w int, state string) []string {
	fg := cBlue
	switch state {
	case "starting", "stopping":
		fg = cAmber
	case "error":
		fg = cCoral
	case "running":
		fg = cBlue
	default:
		fg = cMuted
	}
	st := lipgloss.NewStyle().Foreground(fg)
	// Fixed 12-column sprite preserves relative alignment across all four rows when centered.
	art := []string{
		" █▄▄█       ",
		"█▀██▀█     ▄",
		" ████▄▄▄  █ ",
		" ██▀▀▀███▄▀ ",
	}
	lines := make([]string, len(art))
	for i, row := range art {
		lines[i] = center(st.Render(row), w)
	}
	return lines
}

func sidebarLine(text string, c color.Color) string {
	return lipgloss.NewStyle().Foreground(c).Render(text)
}

func (m *Model) renderContent(w, h int) []string {
	if w < 10 || h < 4 {
		return nil
	}
	info := m.page.info()
	margin := ""
	if m.compact {
		margin = " "
	}
	title := lipgloss.NewStyle().Foreground(cFg).Bold(true).Render(info.title)
	subtitleText := info.subtitle
	if m.width < 100 {
		subtitleText = fitPlain(info.subtitle, max(10, w-lipgloss.Width(title)-len(margin)*2-4))
	}
	left := margin + title + "  " + mutedStyle.Render(subtitleText)
	right := ""
	if m.search != "" {
		right = chip("/ "+fitPlain(m.search, 18), cAmber) + margin
	}
	header := padANSI(alignRow(left, right, w), w)
	rule := lipgloss.NewStyle().Foreground(cBorder).Render(strings.Repeat("─", w))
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
		left = " " + keyCapStyle.Render(":") + m.cmdInput.View()
		right = mutedStyle.Render("Enter 执行 · Esc 取消 ")
	case m.searchMode:
		left = " " + keyCapStyle.Render("/") + m.searchInput.View()
		right = mutedStyle.Render("Enter 确认 · Esc 清除 ")
	default:
		left = m.footerHints()
		right = m.footerStatus()
		if right != "" {
			right = right + " "
		}
		if right != "" && lipgloss.Width(left)+lipgloss.Width(right) > m.width {
			left = " " + strings.TrimLeft(right, " ")
			right = hintPair("?", "帮助") + " "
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
	join := func(pairs ...string) string {
		return " " + strings.Join(pairs, "  ")
	}
	if m.compact {
		switch m.page {
		case PageOverview:
			return join(hintPair("s", "代理"), hintPair("t", "TUN"), hintPair("l", "LAN"), hintPair("S", "启停"), hintPair("?", "帮助"))
		case PageProxies:
			return join(hintPair("↑↓", "选择"), hintPair("←→", "切列"), hintPair("Enter", "使用"), hintPair("t", "测速"), hintPair("o", "排序"))
		case PageProfiles:
			return join(hintPair("n", "新增"), hintPair("Enter", "使用"), hintPair("u", "更新"), hintPair("e", "编辑"), hintPair("R", "重命名"), hintPair("d", "删除"))
		case PageConnections:
			return join(hintPair("↑↓", "选择"), hintPair("x", "关闭"), hintPair("X", "全断"), hintPair("o", "排序"), hintPair("/", "搜索"))
		case PageRules:
			return join(hintPair("↑↓", "选择"), hintPair("PgUp/Dn", "翻页"), hintPair("/", "搜索"), hintPair("r", "刷新"))
		case PageLogs:
			return join(hintPair("1–4", "级别"), hintPair("p", "暂停"), hintPair("f", "跟随"), hintPair("c", "清空"), hintPair("/", "搜索"))
		case PageSettings:
			return join(hintPair("↑↓", "选择"), hintPair("Enter", "编辑"), hintPair("i", "内核"), hintPair("y", "授权"), hintPair("R", "重启"))
		}
	}
	base := []string{hintPair("?", "帮助"), hintPair("/", "搜索"), hintPair(":", "命令"), hintPair("q", "退出")}
	switch m.page {
	case PageOverview:
		return join(hintPair("s", "代理"), hintPair("t", "TUN"), hintPair("l", "局域网"), hintPair("c", "复制变量"), hintPair("S", "启停"), hintPair("?", "帮助"), hintPair("q", "退出"))
	case PageProxies:
		return join(append([]string{hintPair("↑↓", "选择"), hintPair("←→", "切列"), hintPair("Enter", "使用"), hintPair("t", "测速"), hintPair("T", "测组"), hintPair("o", "排序")}, base...)...)
	case PageProfiles:
		return join(append([]string{hintPair("n", "新增"), hintPair("Enter", "使用"), hintPair("u", "更新"), hintPair("e", "编辑"), hintPair("R", "重命名"), hintPair("d", "删除")}, base...)...)
	case PageConnections:
		return join(append([]string{hintPair("↑↓", "选择"), hintPair("x", "关闭"), hintPair("X", "全断"), hintPair("o", "排序"), hintPair("r", "刷新")}, base...)...)
	case PageRules:
		return join(append([]string{hintPair("↑↓", "选择"), hintPair("PgUp/Dn", "翻页"), hintPair("r", "刷新")}, base...)...)
	case PageLogs:
		return join(append([]string{hintPair("1–4", "级别"), hintPair("p", "暂停"), hintPair("f", "跟随"), hintPair("c", "清空"), hintPair("s", "导出")}, base...)...)
	case PageSettings:
		return join(append([]string{hintPair("↑↓", "选择"), hintPair("Enter", "切换/编辑"), hintPair("i", "内核"), hintPair("y", "授权"), hintPair("R", "重启")}, base...)...)
	}
	return join(base...)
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
		return lipgloss.NewStyle().Foreground(color).Render("● " + sanitize(firstLine(m.toast.Text)))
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
