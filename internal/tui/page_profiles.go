package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/controller"
)

func (m *Model) renderProfiles(w, h int) []string {
	list := m.filteredProfiles()
	if len(list) == 0 {
		return emptyState(w, h, "还没有配置", "按 n 导入订阅、本地 YAML 或创建手动配置")
	}
	if h < 4 {
		return nil
	}
	lw := 30
	if w < 76 {
		lw = 24
	}
	if w < 62 {
		lw = 20
	}
	dw := w - lw - 1
	if dw < 28 {
		lw = max(14, w-29)
		dw = w - lw - 1
	}
	auto := "自动更新关闭"
	if m.settings.AutoUpdateProfiles {
		auto = fmt.Sprintf("自动更新 %d 小时", m.settings.UpdateIntervalHours)
	}
	toolbar := alignRow(
		dimStyle.Render(fmt.Sprintf("%d 个配置", len(list))),
		mutedStyle.Render(auto), w)
	lines := []string{panelStyle.Render(padANSI(toolbar, w))}
	contentH := h - 1
	listBox := m.renderProfileList(lw, contentH, list, 1)
	detailBox := m.renderProfileDetail(dw, contentH, list)
	combined := lipgloss.JoinHorizontal(lipgloss.Top, listBox, " ", detailBox)
	lines = append(lines, strings.Split(combined, "\n")...)
	return lines
}

func (m *Model) renderProfileList(w, h int, list []controller.ProfileSummary, baseY int) string {
	bodyH := max(1, h-2)
	m.profileIdx = clamp(m.profileIdx, 0, len(list)-1)
	m.profileScroll = adjustScroll(m.profileScroll, m.profileIdx, bodyH)
	var body []string
	end := min(len(list), m.profileScroll+bodyH)
	for i := m.profileScroll; i < end; i++ {
		p := list[i]
		marker := " "
		if i == m.profileIdx {
			marker = "▸"
		}
		current := " "
		if p.Current {
			current = "●"
		}
		kind := p.KindLabel()
		if w < 26 {
			kind = ""
		}
		nameW := w - 4 - 4 - lipgloss.Width(kind)
		if nameW < 4 {
			nameW = 4
		}
		name := marker + current + " " + padANSI(fitPlain(p.Name, nameW), nameW) + " " + kind
		idx := i
		wasSelected := i == m.profileIdx
		m.addPageZone(0, baseY+1+(i-m.profileScroll), w, 1, func() tea.Cmd {
			if wasSelected {
				return m.selectProfileCmd(list[idx].ID)
			}
			m.profileIdx = idx
			return m.loadProfilePreviewCmd()
		})
		if i == m.profileIdx {
			body = append(body, selectedStyle.Render(padANSI(name, w-4)))
		} else if p.Current {
			body = append(body, lipgloss.NewStyle().Foreground(cMint).Render(padANSI(name, w-4)))
		} else {
			body = append(body, fgStyle.Render(name))
		}
	}
	for len(body) < bodyH {
		body = append(body, "")
	}
	if len(body) > bodyH {
		body = body[:bodyH]
	}
	return box("配置", w, h, body, cBorder, cPanel)
}

func (m *Model) renderProfileDetail(w, h int, list []controller.ProfileSummary) string {
	if len(list) == 0 {
		return box("详情", w, h, []string{"没有选中配置"}, cBorder, cPanel)
	}
	p := list[clamp(m.profileIdx, 0, len(list)-1)]
	body := []string{
		boldStyle.Render(fitPlain(p.Name, w-4)),
		dimStyle.Render(p.KindLabel() + " · 创建于 " + timeAgo(p.CreatedAt) + " · 更新于 " + timeAgo(p.UpdatedAt)),
		"",
	}
	if p.Kind == config.KindRemote {
		body = append(body, kvLine("订阅链接", truncateMiddle(p.URL, max(8, w-14)), w-4))
	} else {
		body = append(body, kvLine("来源", "本地文件", w-4))
	}
	body = append(body,
		kvLine("代理 / 策略组", fmt.Sprintf("%d / %d", p.Stats.Proxies, p.Stats.Groups), w-4),
		kvLine("规则 / Provider", fmt.Sprintf("%d / %d", p.Stats.Rules, p.Stats.Providers), w-4),
		kvLine("自动更新", map[bool]string{true: "开启", false: "关闭"}[p.AutoUpdate], w-4),
	)
	if p.Subscription.Total > 0 {
		used := p.Subscription.Upload + p.Subscription.Download
		frac := float64(used) / float64(p.Subscription.Total)
		body = append(body, "", dimStyle.Render("订阅流量"),
			"  "+barLine(frac, max(10, w-12), cMint),
			dimStyle.Render(fmt.Sprintf("  %s / %s · %s", humanBytes(used), humanBytes(p.Subscription.Total), expiryText(p.Subscription.Expire))))
	} else if p.Kind == config.KindRemote {
		body = append(body, "", mutedStyle.Render("订阅服务未提供流量信息。"))
	}
	body = append(body, "", dimStyle.Render("配置预览"))
	if m.profilePreviewID == p.ID && len(m.profilePreview) > 0 {
		for _, line := range m.profilePreview {
			body = append(body, mutedStyle.Render("  "+fitPlain(line, max(8, w-6))))
		}
	} else {
		body = append(body, mutedStyle.Render("  正在读取…"))
	}

	for len(body) < h-2 {
		body = append(body, "")
	}
	if len(body) > h-2 {
		body = body[:h-2]
	}
	return box("详情", w, h, body, cBorder, cPanel)
}
