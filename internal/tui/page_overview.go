package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/controller"
)

func (m *Model) renderOverview(w, h int) []string {
	lines := make([]string, 0, h)
	heroH := 5
	hasSub := m.snap.State == controller.StateRunning && m.snap.Subscription.Total > 0 && h >= 22
	if m.snap.State == controller.StateStopped || m.snap.State == controller.StateError || m.snap.State == controller.StateStarting || hasSub {
		heroH = 6
	}
	if h < 16 {
		heroH = min(heroH, 5)
	}
	hero := m.overviewHero(w, heroH)
	lines = appendBlock(lines, hero)
	if len(lines) >= h {
		return lines[:h]
	}

	statH := 4
	if w < 58 {
		statH = 8
	}
	stats := m.overviewStats(w, statH)
	lines = appendBlock(lines, stats)
	if len(lines) >= h {
		return lines[:h]
	}

	quickH := 3
	if w < quickSingleRowMinW {
		quickH = 4
	}
	quickY := len(lines)
	quick := m.overviewQuick(w, quickH, quickY)
	lines = appendBlock(lines, quick)
	if len(lines) >= h {
		return lines[:h]
	}

	remaining := h - len(lines)
	if remaining >= 5 && w >= 44 {
		chartH := min(5, remaining)
		chart := box("实时流量", w, chartH, renderTrafficChart(m.history, w-4, chartH-2), cBorder, cPanel)
		lines = appendBlock(lines, chart)
		remaining = h - len(lines)
	}
	if remaining >= 5 && w >= 44 {
		logH := remaining
		logs := m.overviewLogs(w, logH)
		lines = appendBlock(lines, logs)
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	return lines
}

func (m *Model) overviewHero(w, h int) string {
	border := stateColor(string(m.snap.State))
	uptime := ""
	if m.snap.State == controller.StateRunning {
		uptime = " · 已运行 " + humanDuration(m.snap.Uptime)
	}
	statusLeft := dot(string(m.snap.State)) + " " +
		lipgloss.NewStyle().Foreground(border).Bold(true).Render(stateLabel(string(m.snap.State))) +
		dimStyle.Render(uptime)
	innerW := w - 4
	modeText, pills := renderModePills(m.snap.Mode, innerW >= 62)
	line1 := statusLeft
	if lipgloss.Width(statusLeft)+2+lipgloss.Width(modeText) <= innerW && lipgloss.Width(modeText) <= innerW/2 {
		line1 = alignRow(statusLeft, modeText, innerW)
		statusW := min(max(10, lipgloss.Width(statusLeft)), max(1, innerW-lipgloss.Width(modeText)-2))
		m.addPageZone(2, 1, statusW, 1, func() tea.Cmd { return m.toggleCoreCmd() })
		m.addModePillZones(2+innerW-lipgloss.Width(modeText), 1, pills)
	} else {
		m.addPageZone(2, 1, max(10, innerW), 1, func() tea.Cmd { return m.toggleCoreCmd() })
	}
	node := emptyIf(m.snap.CurrentNode, "—")
	group := emptyIf(m.snap.CurrentGroup, "未选择策略组")
	line2 := dimStyle.Render("当前节点  ") + fgStyle.Render(fitPlain(node, max(12, w/3))) +
		mutedStyle.Render("  ·  "+fitPlain(group, max(8, w/4)))
	line3 := dimStyle.Render("端口      ") + fgStyle.Render(fmt.Sprintf("混合 %d  ·  控制 %d", m.snap.MixedPort, m.snap.APIPort))
	if w >= 80 {
		line3 += mutedStyle.Render(fmt.Sprintf("   ·   本次流量  ↓ %s  ↑ %s", humanBytes(m.metrics.DownTotal), humanBytes(m.metrics.UpTotal)))
	}
	line4 := ""
	if m.snap.State == controller.StateError && m.snap.Error != "" {
		line4 = coralStyle.Render("! " + fitPlain(firstLine(m.snap.Error), w-6))
	} else if m.snap.State == controller.StateStopped {
		line4 = dimStyle.Render("按 Enter 启动内核，或到「订阅」页导入机场订阅。")
	} else if m.snap.State == controller.StateStarting {
		line4 = amberStyle.Render("正在校验配置并等待控制器就绪…")
	} else if sub := m.snap.Subscription; sub.Total > 0 {
		used := sub.Upload + sub.Download
		line4 = dimStyle.Render("订阅流量  ") + fgStyle.Render(fmt.Sprintf("%s / %s · %s", humanBytes(used), humanBytes(sub.Total), expiryText(sub.Expire)))
	}
	body := []string{line1, line2, line3}
	if h > 5 {
		body = append(body, line4)
	}
	return box("运行状态", w, h, body, border, cPanel)
}

func (m *Model) overviewStats(w, h int) string {
	items := []struct {
		label string
		value string
		color lipgloss.Color
	}{
		{"下载速度", humanSpeed(m.metrics.Down), cMint},
		{"上传速度", humanSpeed(m.metrics.Up), cBlue},
		{"活动连接", fmt.Sprintf("%d", m.metrics.Connections), cAmber},
		{"内存占用", humanBytes(m.metrics.Memory), cFg},
	}
	if w < 58 {
		// 2x2 grid
		gap := 1
		cw := (w - gap) / 2
		row1 := lipgloss.JoinHorizontal(lipgloss.Top,
			statCard(items[0], cw, 4),
			strings.Repeat(" ", gap),
			statCard(items[1], cw, 4),
		)
		row2 := lipgloss.JoinHorizontal(lipgloss.Top,
			statCard(items[2], cw, 4),
			strings.Repeat(" ", gap),
			statCard(items[3], cw, 4),
		)
		return row1 + "\n" + row2
	}
	gap := 1
	cw := (w - gap*3) / 4
	last := w - cw*3 - gap*3
	if last < 8 {
		last = cw
	}
	cards := []string{
		statCard(items[0], cw, h),
		statCard(items[1], cw, h),
		statCard(items[2], cw, h),
		statCard(items[3], last, h),
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cards[0], strings.Repeat(" ", gap), cards[1], strings.Repeat(" ", gap), cards[2], strings.Repeat(" ", gap), cards[3])
}

func statCard(item struct {
	label string
	value string
	color lipgloss.Color
}, w, h int) string {
	body := []string{
		dimStyle.Render(item.label),
		lipgloss.NewStyle().Foreground(item.color).Bold(true).Render(fitPlain(item.value, max(4, w-4))),
	}
	return box("", w, h, body, cBorder, cPanel)
}

const quickSingleRowMinW = 82

func (m *Model) overviewQuick(w, h, baseY int) string {
	s := m.settings
	toggle := func(key, label string, on bool, color lipgloss.Color) string {
		state := mutedStyle.Render("○ 关")
		if on {
			state = lipgloss.NewStyle().Foreground(color).Bold(true).Render("● 开")
		}
		return keyCapStyle.Render("["+key+"]") + " " + fgStyle.Render(label) + " " + state
	}
	items := []string{
		toggle("s", "系统代理", m.snap.SystemProxy, cMint),
		toggle("t", "TUN", s.TUN, cAmber),
		toggle("l", "局域网", s.AllowLAN, cBlue),
		toggle("a", "开机启动", m.autostart, cPurple),
	}
	actions := []func() tea.Cmd{
		func() tea.Cmd { return m.setSystemProxyCmd(!m.snap.SystemProxy) },
		func() tea.Cmd { return m.setTUNCmd(!s.TUN) },
		func() tea.Cmd { return m.setLANCmd(!s.AllowLAN) },
		func() tea.Cmd { return m.setAutostartCmd(!m.autostart) },
	}
	twoRows := w < quickSingleRowMinW
	var body []string
	if twoRows {
		body = []string{items[0] + "    " + items[1], items[2] + "    " + items[3]}
	} else {
		body = []string{strings.Join(items, "     ")}
	}
	// Register click zones for the four switches, accounting for the "│ " border.
	if twoRows {
		m.addPageZone(2, baseY+1, lipgloss.Width(items[0]), 1, actions[0])
		m.addPageZone(2+lipgloss.Width(items[0])+4, baseY+1, lipgloss.Width(items[1]), 1, actions[1])
		m.addPageZone(2, baseY+2, lipgloss.Width(items[2]), 1, actions[2])
		m.addPageZone(2+lipgloss.Width(items[2])+4, baseY+2, lipgloss.Width(items[3]), 1, actions[3])
	} else {
		x := 2
		for i, item := range items {
			m.addPageZone(x, baseY+1, lipgloss.Width(item), 1, actions[i])
			x += lipgloss.Width(item) + 5
		}
	}
	return box("快捷开关", w, h, body, cBorder, cPanel)
}

func (m *Model) overviewLogs(w, h int) string {
	bodyH := max(1, h-2)
	logs := m.filteredLogs()
	var body []string
	if len(logs) == 0 {
		body = append(body, mutedStyle.Render("暂无日志。内核运行后这里会显示最近事件。"))
	} else {
		start := max(0, len(logs)-bodyH)
		for _, e := range logs[start:] {
			line := mutedStyle.Render(e.At.Format("15:04:05")) + " " +
				lipgloss.NewStyle().Foreground(levelColor(e.Level)).Render(levelLabel(e.Level)) + " " +
				fgStyle.Render(fitPlain(e.Payload, max(8, w-14)))
			body = append(body, line)
		}
	}
	return box("最近日志", w, h, body, cBorder, cPanel)
}

func appendBlock(dst []string, block string) []string {
	if block == "" {
		return dst
	}
	return append(dst, strings.Split(block, "\n")...)
}
