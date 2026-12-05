package tui

import (
	"fmt"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/controller"
)

func (m *Model) renderProfiles(w, h int) []string {
	list := m.filteredProfiles()
	if len(list) == 0 {
		if m.search == "" {
			m.addPageZone(0, 0, w, h, func() tea.Cmd {
				m.modal = newAddProfileModal()
				m.resizeModal()
				return nil
			})
		}
		return emptyState(w, h, "还没有配置", "按 n 或点击此处导入订阅、本地 YAML 或创建手动配置")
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
	detailBox := m.renderProfileDetail(dw, contentH, list, lw+1, 1)
	combined := lipgloss.JoinHorizontal(lipgloss.Top, listBox, " ", detailBox)
	lines = append(lines, strings.Split(combined, "\n")...)
	return lines
}

func (m *Model) renderProfileList(w, h int, list []controller.ProfileSummary, baseY int) string {
	bodyH := max(1, h-2)
	totalRows := len(list) + 1
	m.profileIdx = clamp(m.profileIdx, 0, len(list)-1)
	m.profileScroll = adjustScroll(m.profileScroll, m.profileIdx, bodyH)
	if m.profileIdx == len(list)-1 && m.profileScroll+bodyH < totalRows {
		m.profileScroll = max(0, totalRows-bodyH)
	}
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
		nameW := w - 4 - 5 - lipgloss.Width(kind)
		if nameW < 4 {
			nameW = 4
		}
		namePart := marker + " " + current + " " + padANSI(fitPlain(p.Name, nameW), nameW)
		idx := i
		wasSelected := i == m.profileIdx
		m.addPageZone(0, baseY+1+(i-m.profileScroll), w, 1, func() tea.Cmd {
			if wasSelected {
				return m.selectProfileCmd(list[idx].ID)
			}
			m.selectProfileIdx(idx)
			return nil
		})
		if i == m.profileIdx {
			row := rowStyle(cMint, true, true).Render(namePart)
			if kind != "" {
				row += rowStyle(cDim, true, false).Render(" " + kind)
			}
			body = append(body, renderSelectedLine(row, w-4))
		} else if p.Current {
			row := lipgloss.NewStyle().Foreground(cMint).Render(namePart)
			if kind != "" {
				row += " " + dimStyle.Render(kind)
			}
			body = append(body, fitANSI(row, w-4))
		} else {
			row := fgStyle.Render(namePart)
			if kind != "" {
				row += " " + mutedStyle.Render(kind)
			}
			body = append(body, fitANSI(row, w-4))
		}
	}
	if len(body) < bodyH {
		m.addPageZone(0, baseY+1+len(body), w, 1, func() tea.Cmd {
			m.modal = newAddProfileModal()
			m.resizeModal()
			return nil
		})
		plusRow := "    " + blueStyle.Bold(true).Render("+")
		if w >= 22 {
			plusRow += " " + dimStyle.Render("新增配置")
		}
		body = append(body, fitANSI(plusRow, w-4))
	}
	for len(body) < bodyH {
		body = append(body, "")
	}
	if len(body) > bodyH {
		body = body[:bodyH]
	}
	return box("配置", w, h, body, cBorder, cPanel)
}

type profileButton struct {
	label  string
	fg     color.Color
	bold   bool
	action func() tea.Cmd
}

func (m *Model) renderProfileButtonRow(baseX, baseY, rowIdx, maxW int, btns []profileButton) string {
	var parts []string
	xOff := 0
	const gap = "   "
	const gapW = 3
	for _, btn := range btns {
		bracketFg := cDim
		switch btn.fg {
		case cCoral:
			bracketFg = cCoral
		case cBlue:
			bracketFg = cBlue
		case cMuted:
			bracketFg = cMuted
		}
		bracketStyle := lipgloss.NewStyle().Foreground(bracketFg)
		labelStyle := lipgloss.NewStyle().Foreground(btn.fg)
		if btn.bold {
			labelStyle = labelStyle.Bold(true)
		}
		rendered := bracketStyle.Render("[ ") + labelStyle.Render(btn.label) + bracketStyle.Render(" ]")
		bw := lipgloss.Width(rendered)
		if xOff > 0 && xOff+gapW+bw > maxW {
			break
		}
		if xOff > 0 {
			xOff += gapW
		}
		m.addPageZone(baseX+2+xOff, baseY+1+rowIdx, bw, 1, btn.action)
		parts = append(parts, rendered)
		xOff += bw
	}
	return fitANSI(strings.Join(parts, gap), maxW)
}

func (m *Model) renderProfileDetail(w, h int, list []controller.ProfileSummary, baseX, baseY int) string {
	if len(list) == 0 {
		return box("详情", w, h, []string{"没有选中配置"}, cBorder, cPanel)
	}
	idx := clamp(m.profileIdx, 0, len(list)-1)
	p := list[idx]
	bodyH := max(1, h-2)
	innerW := w - 4
	body := []string{
		boldStyle.Render(fitPlain(p.Name, innerW)),
		dimStyle.Render(p.KindLabel() + " · 创建于 " + timeAgo(p.CreatedAt) + " · 更新于 " + timeAgo(p.UpdatedAt)),
		"",
	}
	if p.Kind == config.KindRemote {
		body = append(body, kvLine("订阅链接", truncateMiddle(p.URL, max(8, w-14)), innerW))
	} else {
		body = append(body, kvLine("来源", "本地文件", innerW))
	}
	body = append(body,
		kvLine("代理 / 策略组", fmt.Sprintf("%d / %d", p.Stats.Proxies, p.Stats.Groups), innerW),
		kvLine("规则 / Provider", fmt.Sprintf("%d / %d", p.Stats.Rules, p.Stats.Providers), innerW),
		kvLine("自动更新", map[bool]string{true: "开启", false: "关闭"}[p.AutoUpdate], innerW),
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

	// Keep enough rows at the bottom for the section header + 3 action rows,
	// adding clean blank spacing when vertical height allows.
	if len(body)+8 <= bodyH {
		body = append(body, "")
	}
	if len(body) < bodyH {
		body = append(body, sectionHeader("操作", innerW))
	}
	spacious := len(body)+6 <= bodyH
	if spacious && len(body) < bodyH {
		body = append(body, "")
	}

	updateFg := cMuted
	if p.Kind == config.KindRemote {
		updateFg = cBlue
	}
	upFg := cMuted
	if idx > 0 {
		upFg = cFg
	}
	downFg := cMuted
	if idx < len(list)-1 {
		downFg = cFg
	}
	profile := p
	rows := [][]profileButton{
		{
			{label: "更新", fg: updateFg, action: func() tea.Cmd { return m.triggerUpdateProfile(profile) }},
			{label: "编辑配置", fg: cFg, action: func() tea.Cmd { return m.editProfileCmd(profile.ID) }},
			{label: "重命名", fg: cFg, action: func() tea.Cmd { m.openRenameProfileModal(profile); return nil }},
		},
		{
			{label: "↑ 上移", fg: upFg, action: func() tea.Cmd {
				if idx > 0 {
					m.profileSelectedID = profile.ID
					return m.moveProfileCmd(profile.ID, -1)
				}
				return nil
			}},
			{label: "↓ 下移", fg: downFg, action: func() tea.Cmd {
				if idx < len(list)-1 {
					m.profileSelectedID = profile.ID
					return m.moveProfileCmd(profile.ID, 1)
				}
				return nil
			}},
		},
		{
			{label: "删除", fg: cCoral, bold: true, action: func() tea.Cmd { m.openDeleteProfileModal(profile); return nil }},
		},
	}
	for ri, rowBtns := range rows {
		if len(body) >= bodyH {
			break
		}
		if ri > 0 && spacious && len(body)+1 < bodyH {
			body = append(body, "")
		}
		body = append(body, m.renderProfileButtonRow(baseX, baseY, len(body), innerW, rowBtns))
	}

	for len(body) < bodyH {
		body = append(body, "")
	}
	if len(body) > bodyH {
		body = body[:bodyH]
	}
	return box("详情", w, h, body, cBorder, cPanel)
}
