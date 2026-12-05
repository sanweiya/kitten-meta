package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/controller"
	"github.com/cx/kitten-meta/internal/mihomo"
)

func (m *Model) renderProxies(w, h int) []string {
	if m.snap.State != controller.StateRunning && len(m.proxies.Groups) == 0 {
		hint := "内核未运行，启动后即可查看节点。"
		if !m.snap.CoreInstalled {
			hint = "未找到 mihomo 内核。到设置页按 i 下载。"
		}
		return emptyState(w, h, "暂无代理数据", hint+"  按 Enter 启动 / 按 3 管理订阅")
	}
	if len(m.proxies.Groups) == 0 {
		return emptyState(w, h, "配置中没有策略组", "请在订阅页检查配置，或按 r 刷新")
	}
	if h < 4 {
		return nil
	}
	gw := 24
	switch {
	case w < 62:
		gw = 16
	case w < 76:
		gw = 19
	}
	nodeW := w - gw - 1
	if nodeW < 24 {
		gw = max(12, w-25)
		nodeW = w - gw - 1
	}
	sortLabel := []string{"默认顺序", "延迟优先", "按名称"}[m.proxySort%3]
	leftInfo := dimStyle.Render(fmt.Sprintf("%d 个策略组", len(m.proxies.Groups))) + mutedStyle.Render("  ·  "+sortLabel)
	if w >= 68 {
		leftInfo += mutedStyle.Render(fmt.Sprintf("  ·  %d 个节点", len(m.visibleNodes())))
	}
	modeText, pills := renderModePills(m.snap.Mode, w >= 74)
	var toolbar string
	if lipgloss.Width(leftInfo)+2+lipgloss.Width(modeText) <= w && lipgloss.Width(modeText) <= w/2 {
		toolbar = alignRow(leftInfo, modeText, w)
		m.addModePillZones(w-lipgloss.Width(modeText), 0, pills)
	} else {
		toolbar = alignRow(leftInfo, mutedStyle.Render(fmt.Sprintf("%d 个节点", len(m.visibleNodes()))), w)
	}
	lines := []string{panelStyle.Render(padANSI(toolbar, w))}
	contentH := h - 1
	groupBorder := cBorder
	nodeBorder := cBorder
	if m.proxyFocus == 0 {
		groupBorder = cBlue
	} else {
		nodeBorder = cBlue
	}
	groupBox := m.renderProxyGroups(gw, contentH, groupBorder, 1)
	nodeBox := m.renderProxyNodes(nodeW, contentH, nodeBorder, gw+1, 1)
	combined := lipgloss.JoinHorizontal(lipgloss.Top, groupBox, " ", nodeBox)
	lines = append(lines, strings.Split(combined, "\n")...)
	return lines
}

func (m *Model) renderProxyGroups(w, h int, border lipgloss.Color, baseY int) string {
	bodyH := max(1, h-2)
	m.proxyGroupIdx = clamp(m.proxyGroupIdx, 0, len(m.proxies.Groups)-1)
	m.proxyGroupScroll = adjustScroll(m.proxyGroupScroll, m.proxyGroupIdx, bodyH)
	var body []string
	end := min(len(m.proxies.Groups), m.proxyGroupScroll+bodyH)
	for i := m.proxyGroupScroll; i < end; i++ {
		name := m.proxies.Groups[i]
		marker := " "
		if i == m.proxyGroupIdx {
			marker = "▸"
		}
		line := marker + " " + fitPlain(name, max(4, w-6))
		idx := i
		m.addPageZone(0, baseY+1+(i-m.proxyGroupScroll), w, 1, func() tea.Cmd {
			m.proxyFocus = 0
			m.selectProxyGroup(idx)
			return nil
		})
		if i == m.proxyGroupIdx {
			body = append(body, renderSelectedLine(selectedStyle.Render(fitPlain(line, w-4)), w-4))
		} else {
			body = append(body, fgStyle.Render(line))
		}
	}
	for len(body) < bodyH {
		body = append(body, "")
	}
	return box("策略组", w, h, body, border, cPanel)
}

func (m *Model) renderProxyNodes(w, h int, border lipgloss.Color, baseX, baseY int) string {
	nodes := m.visibleNodes()
	visible := max(1, h-4)
	m.proxyNodeIdx = clamp(m.proxyNodeIdx, 0, max(0, len(nodes)-1))
	m.proxyNodeScroll = adjustScroll(m.proxyNodeScroll, m.proxyNodeIdx, visible)
	group := m.currentGroupName()
	now := ""
	groupTitle := group
	if p, ok := m.proxies.Nodes[group]; ok {
		now = p.Now
		if p.Type != "Selector" {
			groupTitle = group + " · 自动"
		}
	}
	header := proxyHeader(w)
	body := []string{header, mutedStyle.Render(strings.Repeat("─", max(1, w-4)))}
	if len(nodes) == 0 {
		body = append(body, mutedStyle.Render(" 没有可显示的节点"))
	} else {
		end := min(len(nodes), m.proxyNodeScroll+visible)
		for i := m.proxyNodeScroll; i < end; i++ {
			idx := i
			wasSelected := i == m.proxyNodeIdx
			groupName := group
			nodeName := nodes[i].Name
			m.addPageZone(baseX, baseY+3+(i-m.proxyNodeScroll), w, 1, func() tea.Cmd {
				m.proxyFocus = 1
				m.selectProxyNode(idx)
				if wasSelected {
					if m.currentGroupAuto() {
						m.setToast("info", "自动策略组由内核选择节点，不能手动切换")
						return nil
					}
					return m.selectProxyCmd(groupName, nodeName)
				}
				return nil
			})
			body = append(body, m.proxyNodeLine(nodes[i], w, i == m.proxyNodeIdx, nodes[i].Name == now))
		}
	}
	for len(body) < h-2 {
		body = append(body, "")
	}
	return box("节点 · "+fitPlain(groupTitle, max(6, w-12)), w, h, body, border, cPanel)
}

func proxyHeader(w int) string {
	nameW, typeW, delayW, stateW := proxyColumns(w)
	line := "  " + padANSI("节点", nameW) + " " + padANSI("类型", typeW) + " " + padANSI("延迟", delayW) + " " + padANSI("状态", stateW)
	return dimStyle.Render(fitANSI(line, w-4))
}

func proxyColumns(w int) (name, typ, delay, state int) {
	inner := w - 4
	state = 4
	delay = 8
	typ = 8
	if inner < 44 {
		typ = 0
		delay = 7
		state = 2
	}
	name = inner - 2 - typ - delay - state - 3
	if name < 8 {
		name = 8
	}
	return
}

func (m *Model) proxyNodeLine(p mihomo.Proxy, w int, selected, current bool) string {
	nameW, typeW, delayW, stateW := proxyColumns(w)
	marker := " "
	if selected {
		marker = "▸"
	}
	delay := p.Delay()
	delayText := "—"
	delayCol := delayColor(delay)
	if delay > 0 {
		delayText = fmt.Sprintf("%d ms", delay)
	} else if len(p.History) > 0 && !p.IsGroup() {
		delayText = "超时"
		delayCol = cCoral
	} else if p.IsGroup() {
		if targetDelay := m.effectiveDelay(p); targetDelay > 0 {
			delay = targetDelay
			delayText = fmt.Sprintf("%d ms", targetDelay)
			delayCol = delayColor(targetDelay)
		} else {
			delayText = "组"
		}
	}
	state := ""
	if current {
		state = "●"
	}
	nameColor := cFg
	if selected {
		nameColor = cMint
	} else if current {
		nameColor = cMint
	}
	line := rowStyle(nameColor, selected, selected || current).Render(marker + " " + padANSI(fitPlain(p.Name, nameW), nameW))
	if typeW > 0 {
		typeColor := cDim
		if current && !selected {
			typeColor = cMint
		}
		line += rowStyle(typeColor, selected, false).Render(" " + padANSI(fitPlain(nodeTypeLabel(p.Type), typeW), typeW))
	}
	line += rowStyle(delayCol, selected, false).Render(" " + padANSI(delayText, delayW))
	if stateW > 0 {
		line += rowStyle(cMint, selected, current).Render(" " + padANSI(state, stateW))
	}
	if selected {
		return renderSelectedLine(line, w-4)
	}
	return fitANSI(line, w-4)
}

func nodeTypeLabel(t string) string {
	switch t {
	case "Selector":
		return "手动"
	case "URLTest":
		return "自动"
	case "Fallback":
		return "故障转移"
	case "LoadBalance":
		return "负载"
	case "Relay":
		return "链式"
	case "Direct":
		return "直连"
	case "Reject":
		return "拒绝"
	case "Shadowsocks":
		return "SS"
	case "ShadowsocksR":
		return "SSR"
	case "Vmess":
		return "VMess"
	case "Vless":
		return "VLESS"
	case "Trojan":
		return "Trojan"
	case "Hysteria":
		return "Hysteria"
	case "Hysteria2":
		return "Hy2"
	case "WireGuard":
		return "WG"
	default:
		return fitPlain(t, 8)
	}
}
