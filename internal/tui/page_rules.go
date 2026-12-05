package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cx/kitten-meta/internal/mihomo"
)

func (m *Model) renderRules(w, h int) []string {
	list := m.filteredRules()
	toolbar := alignRow(
		dimStyle.Render(fmt.Sprintf("%d 条规则", len(list))),
		mutedStyle.Render("运行时规则"), w)
	lines := []string{panelStyle.Render(padANSI(toolbar, w))}
	bodyH := h - 1
	detailH := 0
	if bodyH >= 11 {
		detailH = 5
	}
	tableH := bodyH - detailH
	if tableH < 3 {
		tableH = bodyH
		detailH = 0
	}
	lines = append(lines, strings.Split(m.renderRuleTable(w, tableH, list, 1), "\n")...)
	if detailH > 0 {
		lines = append(lines, strings.Split(m.renderRuleDetail(w, detailH, list), "\n")...)
	}
	return lines
}

func (m *Model) renderRuleTable(w, h int, list []mihomo.Rule, baseY int) string {
	bodyH := max(1, h-2)
	visible := max(1, bodyH-2)
	m.ruleIdx = clamp(m.ruleIdx, 0, max(0, len(list)-1))
	m.ruleScroll = adjustScroll(m.ruleScroll, m.ruleIdx, visible)
	body := []string{ruleHeader(w), mutedStyle.Render(strings.Repeat("─", max(1, w-4)))}
	if len(list) == 0 {
		body = append(body, mutedStyle.Render(" 没有规则数据"))
	} else {
		end := min(len(list), m.ruleScroll+visible)
		for i := m.ruleScroll; i < end; i++ {
			idx := i
			m.addPageZone(0, baseY+3+(i-m.ruleScroll), w, 1, func() tea.Cmd {
				m.ruleIdx = idx
				return nil
			})
			body = append(body, m.ruleLine(i, list[i], w, i == m.ruleIdx))
		}
	}
	for len(body) < h-2 {
		body = append(body, "")
	}
	if len(body) > h-2 {
		body = body[:h-2]
	}
	return box("规则", w, h, body, cBorder, cPanel)
}

type ruleCols struct {
	index, typ, payload, proxy int
}

func ruleColumns(w int) ruleCols {
	inner := w - 4
	index := 5
	proxy := 14
	typ := 14
	if inner < 60 {
		index = 4
		proxy = 10
		typ = 10
	}
	payload := inner - index - typ - proxy - 5
	if payload < 10 {
		payload = 10
	}
	return ruleCols{index: index, typ: typ, payload: payload, proxy: proxy}
}

func ruleHeader(w int) string {
	c := ruleColumns(w)
	line := "  " + padANSI("#", c.index) + " " + padANSI("类型", c.typ) + " " + padANSI("匹配内容", c.payload) + " " + padANSI("策略", c.proxy)
	return dimStyle.Render(fitANSI(line, w-4))
}

func (m *Model) ruleLine(i int, r mihomo.Rule, w int, selected bool) string {
	c := ruleColumns(w)
	marker := "  "
	if selected {
		marker = "▸ "
	}
	line := marker + padANSI(fmt.Sprintf("%d", i+1), c.index) +
		" " + padANSI(fitPlain(r.Type, c.typ), c.typ) +
		" " + padANSI(fitPlain(r.Payload, c.payload), c.payload) +
		" " + padANSI(fitPlain(r.Proxy, c.proxy), c.proxy)
	line = fitANSI(line, w-4)
	if selected {
		return renderSelectedLine(selectedStyle.Render(line), w-4)
	}
	return fgStyle.Render(line)
}

func (m *Model) renderRuleDetail(w, h int, list []mihomo.Rule) string {
	if len(list) == 0 {
		return box("规则详情", w, h, []string{"—"}, cBorder, cPanel)
	}
	r := list[clamp(m.ruleIdx, 0, len(list)-1)]
	line1 := dimStyle.Render("类型  ") + fgStyle.Render(r.Type) + mutedStyle.Render("   策略  ") + mintStyle.Render(r.Proxy)
	line2 := dimStyle.Render("匹配  ") + fgStyle.Render(fitPlain(r.Payload, max(8, w-10)))
	line3 := mutedStyle.Render("提示：规则顺序决定匹配优先级；规则内容来自当前订阅的运行时配置。")
	return box("规则详情", w, h, []string{line1, line2, line3}, cBorder, cPanel)
}
