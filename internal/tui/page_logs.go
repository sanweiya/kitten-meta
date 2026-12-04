package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

func (m *Model) renderLogs(w, h int) []string {
	logs := m.filteredLogs()
	level := "全部"
	if m.logLevel != "" {
		level = m.logLevel + "+"
	}
	status := "跟随中"
	if !m.logFollow {
		status = "浏览中"
	}
	if m.logPause {
		status = fmt.Sprintf("暂停 +%d", m.pendingLogs)
	}
	toolbar := alignRow(
		dimStyle.Render(fmt.Sprintf("%d 条 · 级别 %s", len(logs), level)),
		mutedStyle.Render(status), w)
	lines := []string{panelStyle.Render(padANSI(toolbar, w))}
	bodyH := h - 1
	if bodyH < 3 {
		return lines
	}
	visible := max(1, bodyH-2)
	if m.logFollow {
		m.logScroll = max(0, len(logs)-visible)
	}
	m.logScroll = clamp(m.logScroll, 0, max(0, len(logs)-1))
	body := []string{mutedStyle.Render(strings.Repeat("─", max(1, w-4)))}
	if len(logs) == 0 {
		body = append(body, mutedStyle.Render(" 暂无匹配日志。内核运行后日志会实时流入。"))
	} else {
		end := min(len(logs), m.logScroll+visible)
		for _, e := range logs[m.logScroll:end] {
			body = append(body, logLine(e.At.Format("15:04:05"), e.Level, e.Payload, w, m.search))
		}
	}
	for len(body) < bodyH-2 {
		body = append(body, "")
	}
	if len(body) > bodyH-2 {
		body = body[:bodyH-2]
	}
	lines = append(lines, strings.Split(box("内核日志", w, bodyH, body, cBorder, cPanel), "\n")...)
	return lines
}

func logLine(ts, level, payload string, w int, search string) string {
	payload = strings.ReplaceAll(payload, "\n", " ")
	prefix := mutedStyle.Render(ts) + " " + lipgloss.NewStyle().Foreground(levelColor(level)).Render(levelLabel(level)) + " "
	avail := max(4, w-14)
	if search != "" {
		lower := strings.ToLower(payload)
		idx := strings.Index(lower, strings.ToLower(search))
		if idx >= 0 {
			start := max(0, idx-avail/3)
			payload = payload[start:]
			if start > 0 {
				payload = "…" + payload
			}
		}
	}
	payload = fitPlain(payload, avail)
	return prefix + fgStyle.Render(payload)
}
