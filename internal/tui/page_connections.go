package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cx/kitten-meta/internal/mihomo"
)

func (m *Model) renderConnections(w, h int) []string {
	list := m.filteredConnections()
	toolbar := alignRow(
		dimStyle.Render(fmt.Sprintf("%d 条活动连接", len(list)))+mutedStyle.Render("  ·  "+[]string{"按主机", "按流量", "最新连接"}[m.connSort]),
		mutedStyle.Render(fmt.Sprintf("↓ %s  ↑ %s", humanBytes(m.metrics.DownTotal), humanBytes(m.metrics.UpTotal))), w)
	lines := []string{panelStyle.Render(padANSI(toolbar, w))}
	bodyH := h - 1
	detailH := 0
	if bodyH >= 13 {
		detailH = 5
	}
	tableH := bodyH - detailH
	if tableH < 3 {
		tableH = bodyH
		detailH = 0
	}
	table := m.renderConnTable(w, tableH, list, 1)
	lines = append(lines, strings.Split(table, "\n")...)
	if detailH > 0 {
		lines = append(lines, strings.Split(m.renderConnDetail(w, detailH, list), "\n")...)
	}
	return lines
}

func (m *Model) renderConnTable(w, h int, list []mihomo.Connection, baseY int) string {
	bodyH := max(1, h-2)
	visible := max(1, bodyH-2)
	m.connIdx = clamp(m.connIdx, 0, max(0, len(list)-1))
	m.connScroll = adjustScroll(m.connScroll, m.connIdx, visible)
	body := []string{connHeader(w), mutedStyle.Render(strings.Repeat("─", max(1, w-4)))}
	if len(list) == 0 {
		body = append(body, mutedStyle.Render(" 没有活动连接"))
	} else {
		end := min(len(list), m.connScroll+visible)
		for i := m.connScroll; i < end; i++ {
			idx := i
			m.addPageZone(0, baseY+3+(i-m.connScroll), w, 1, func() tea.Cmd {
				m.connIdx = idx
				return nil
			})
			body = append(body, m.connLine(list[i], w, i == m.connIdx))
		}
	}
	for len(body) < h-2 {
		body = append(body, "")
	}
	if len(body) > h-2 {
		body = body[:h-2]
	}
	return box("活动连接", w, h, body, cBorder, cPanel)
}

type connCols struct {
	host, network, rule, chain, down, up, age int
}

func connColumns(w int) connCols {
	inner := w - 4
	if inner < 70 {
		age := 7
		down := 8
		up := 8
		host := max(10, (inner-age-down-up-3)/2)
		chain := inner - host - age - down - up - 6
		return connCols{host: host, chain: chain, down: down, up: up, age: age}
	}
	age := 7
	down := 8
	up := 8
	network := 5
	rule := 12
	host := max(10, inner/3)
	chain := inner - host - network - rule - down - up - age - 8
	return connCols{host: host, network: network, rule: rule, chain: chain, down: down, up: up, age: age}
}

func connHeader(w int) string {
	c := connColumns(w)
	line := "  " + padANSI("主机", c.host)
	if c.network > 0 {
		line += " " + padANSI("网络", c.network)
	}
	if c.rule > 0 {
		line += " " + padANSI("规则", c.rule)
	}
	line += " " + padANSI("链路", c.chain) + " " + padANSI("下行", c.down) + " " + padANSI("上行", c.up) + " " + padANSI("时长", c.age)
	return dimStyle.Render(fitANSI(line, w-4))
}

func (m *Model) connLine(c mihomo.Connection, w int, selected bool) string {
	cols := connColumns(w)
	marker := "  "
	if selected {
		marker = "▸ "
	}
	host := fitPlain(c.HostLabel(), cols.host)
	prefix := marker + padANSI(host, cols.host)
	if cols.network > 0 {
		prefix += " " + padANSI(fitPlain(c.Metadata.Network, cols.network), cols.network)
	}
	if cols.rule > 0 {
		prefix += " " + padANSI(fitPlain(c.Rule, cols.rule), cols.rule)
	}
	prefix += " " + padANSI(fitPlain(c.ChainLabel(), cols.chain), cols.chain)
	age := "—"
	if t := c.StartedAt(); !t.IsZero() {
		age = humanDuration(time.Since(t))
	}
	fg := cFg
	if selected {
		fg = cMint
	}
	line := rowStyle(fg, selected, selected).Render(prefix) +
		rowStyle(cMint, selected, false).Render(" "+padANSI(humanBytes(c.Download), cols.down)) +
		rowStyle(cBlue, selected, false).Render(" "+padANSI(humanBytes(c.Upload), cols.up)) +
		rowStyle(cDim, selected, false).Render(" "+padANSI(age, cols.age))
	if selected {
		return renderSelectedLine(line, w-4)
	}
	return fitANSI(line, w-4)
}

func (m *Model) renderConnDetail(w, h int, list []mihomo.Connection) string {
	if len(list) == 0 {
		return box("连接详情", w, h, []string{"—"}, cBorder, cPanel)
	}
	c := list[clamp(m.connIdx, 0, len(list)-1)]
	src := c.Metadata.SourceIP
	if c.Metadata.SourcePort != "" {
		src += ":" + c.Metadata.SourcePort
	}
	dst := c.HostLabel()
	if c.Metadata.DestinationPort != "" {
		dst += ":" + c.Metadata.DestinationPort
	}
	line1 := dimStyle.Render("流向  ") + fgStyle.Render(fitPlain(src+"  →  "+dst, w-10))
	line2 := dimStyle.Render("链路  ") + fgStyle.Render(fitPlain(c.ChainLabel(), max(8, w/2))) +
		mutedStyle.Render("   规则  ") + fgStyle.Render(fitPlain(c.Rule+" "+c.RulePay, max(8, w/3)))
	line3 := dimStyle.Render("进程  ") + mutedStyle.Render(fitPlain(emptyIf(c.Metadata.ProcessPath, "—"), w-10))
	return box("连接详情", w, h, []string{line1, line2, line3}, cBorder, cPanel)
}
