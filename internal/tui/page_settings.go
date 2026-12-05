package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/version"
)

type settingItem struct {
	header   bool
	label    string
	desc     string
	value    string
	kind     string
	activate func() tea.Cmd
}

func (m *Model) settingsItems() []settingItem {
	s := m.settings
	snap := m.snap
	onOff := func(v bool) string {
		if v {
			return "开启"
		}
		return "关闭"
	}
	items := []settingItem{
		{header: true, label: "运行与会话"},
		{label: "mihomo 内核", desc: "启动或停止当前内核进程", value: stateLabel(string(snap.State)), kind: "action", activate: func() tea.Cmd {
			return m.toggleCoreCmd()
		}},
		{label: "开机启动", desc: "登录桌面后自动启动后台服务与托盘", value: onOff(m.autostart), kind: "toggle", activate: func() tea.Cmd {
			return m.setAutostartCmd(!m.autostart)
		}},
		{label: "启动时启动内核", desc: "应用启动后自动拉起 mihomo", value: onOff(s.AutoStartCore), kind: "toggle", activate: func() tea.Cmd {
			return m.setAutoStartCoreCmd(!s.AutoStartCore)
		}},
		{label: "静默启动", desc: "从桌面快捷方式启动时不打开 TUI，只启动托盘和后台服务", value: onOff(s.SilentStart), kind: "toggle", activate: func() tea.Cmd {
			return m.setSilentStartCmd(!s.SilentStart)
		}},
		{label: "显示托盘图标", desc: "启动独立的 kitten-meta-tray 进程", value: onOff(s.ShowTray), kind: "toggle", activate: func() tea.Cmd {
			return m.setShowTrayCmd(!s.ShowTray)
		}},
		{label: "服务退出时停止内核", desc: "关闭后台服务时一并结束 mihomo", value: onOff(s.StopCoreOnQuit), kind: "toggle", activate: func() tea.Cmd {
			return m.setStopOnQuitCmd(!s.StopCoreOnQuit)
		}},
		{label: "自动更新订阅", desc: "按间隔刷新远程订阅", value: onOff(s.AutoUpdateProfiles), kind: "toggle", activate: func() tea.Cmd {
			return m.setAutoUpdateCmd(!s.AutoUpdateProfiles)
		}},
		{label: "订阅更新间隔", desc: "远程订阅的自动刷新周期", value: fmt.Sprintf("%d 小时", s.UpdateIntervalHours), kind: "edit", activate: func() tea.Cmd {
			m.modal = newPrompt("订阅更新间隔", "输入 1–720 之间的小时数。", strconv.Itoa(s.UpdateIntervalHours), func(value string) tea.Cmd {
				n, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil || n < 1 || n > 720 {
					m.setToast("error", "更新间隔需在 1–720 小时之间")
					return nil
				}
				return m.setUpdateIntervalCmd(n)
			})
			m.resizeModal()
			return nil
		}},
		{header: true, label: "网络与代理"},
		{label: "代理模式", desc: "规则分流 / 全局代理 / 全部直连", value: modeLabel(snap.Mode) + "模式", kind: "edit", activate: func() tea.Cmd {
			m.modal = newModeModal(m.snap.Mode)
			m.resizeModal()
			return nil
		}},
		{label: "系统代理", desc: snap.SystemProxyLabel + " · 指向 127.0.0.1:" + strconv.Itoa(s.MixedPort), value: onOff(snap.SystemProxy), kind: "toggle", activate: func() tea.Cmd {
			return m.setSystemProxyCmd(!snap.SystemProxy)
		}},
		{label: "TUN 模式", desc: "创建虚拟网卡接管全部流量", value: onOff(s.TUN), kind: "toggle", activate: func() tea.Cmd {
			return m.setTUNCmd(!s.TUN)
		}},
		{label: "TUN 栈", desc: "mixed 兼容性最好，system 依赖系统网络栈", value: s.TUNStack, kind: "edit", activate: func() tea.Cmd {
			next := map[string]string{"mixed": "gvisor", "gvisor": "system", "system": "mixed"}[s.TUNStack]
			if next == "" {
				next = "mixed"
			}
			return m.setTUNStackCmd(next)
		}},
		{label: "允许局域网", desc: "允许同一网络中的设备使用本代理", value: onOff(s.AllowLAN), kind: "toggle", activate: func() tea.Cmd {
			return m.setLANCmd(!s.AllowLAN)
		}},
		{label: "IPv6", desc: "在内核中启用 IPv6 解析", value: onOff(s.IPv6), kind: "toggle", activate: func() tea.Cmd {
			return m.setIPv6Cmd(!s.IPv6)
		}},
		{label: "混合代理端口", desc: "HTTP 与 SOCKS 共用的本地端口", value: strconv.Itoa(s.MixedPort), kind: "edit", activate: func() tea.Cmd {
			m.modal = newPrompt("混合代理端口", "输入 1024–65535 之间的端口，不能与控制器端口相同。", strconv.Itoa(s.MixedPort), func(value string) tea.Cmd {
				port, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil || port < 1024 || port > 65535 {
					m.setToast("error", "端口需在 1024–65535 之间")
					return nil
				}
				return m.setPortsCmd(port, s.APIPort)
			})
			m.resizeModal()
			return nil
		}},
		{label: "控制器端口", desc: "mihomo REST / WebSocket 控制端口", value: strconv.Itoa(s.APIPort), kind: "edit", activate: func() tea.Cmd {
			m.modal = newPrompt("控制器端口", "输入 1024–65535 之间的端口，不能与混合代理端口相同。", strconv.Itoa(s.APIPort), func(value string) tea.Cmd {
				port, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil || port < 1024 || port > 65535 {
					m.setToast("error", "端口需在 1024–65535 之间")
					return nil
				}
				return m.setPortsCmd(s.MixedPort, port)
			})
			m.resizeModal()
			return nil
		}},
		{label: "延迟测试地址", desc: "测速使用的 HTTP 204 地址", value: truncateMiddle(s.TestURL, 38), kind: "edit", activate: func() tea.Cmd {
			m.modal = newPrompt("延迟测试地址", "输入 http/https URL。", s.TestURL, func(value string) tea.Cmd {
				return m.setTestURLCmd(value)
			})
			m.resizeModal()
			return nil
		}},
		{label: "日志级别", desc: "内核日志与 /logs 订阅级别", value: s.LogLevel, kind: "edit", activate: func() tea.Cmd {
			m.modal = newPrompt("日志级别", "可选 silent / error / warning / info / debug。", s.LogLevel, func(value string) tea.Cmd {
				value = strings.ToLower(strings.TrimSpace(value))
				return m.setLogLevelCmd(value)
			})
			m.resizeModal()
			return nil
		}},
		{header: true, label: "mihomo 内核"},
		{label: "内核路径", desc: "留空则自动查找 bin/mihomo 或 PATH", value: emptyIf(snap.CorePath, "自动发现"), kind: "edit", activate: func() tea.Cmd {
			m.modal = newPrompt("mihomo 内核路径", "输入可执行文件路径，留空恢复自动发现。", s.CorePath, func(value string) tea.Cmd {
				return m.setCorePathCmd(strings.TrimSpace(value))
			})
			m.resizeModal()
			return nil
		}},
		{label: "内核版本", desc: "当前检测到的 mihomo", value: emptyIf(snap.CoreVersion, "未安装"), kind: "info"},
		{label: "下载 / 更新内核", desc: "从 GitHub 获取当前架构的最新 release", value: "检查更新", kind: "action", activate: func() tea.Cmd {
			return m.checkCoreUpdateCmd()
		}},
		{label: "TUN 授权", desc: "通过 pkexec 授予 CAP_NET_ADMIN / CAP_NET_RAW", value: map[bool]string{true: "已授权", false: "未授权"}[snap.NetAdmin], kind: "action", activate: func() tea.Cmd {
			return m.grantTUNCmd()
		}},
		{label: "打开数据目录", desc: "配置、日志、内核与 Geo 数据", value: "打开", kind: "action", activate: func() tea.Cmd {
			return m.openDataDirCmd()
		}},
		{header: true, label: "界面"},
		{label: "紧凑导航", desc: "窄终端下自动切换为顶部标签", value: onOff(s.Compact), kind: "toggle", activate: func() tea.Cmd {
			return m.startBusy("保存界面设置", func() tea.Msg {
				err := m.ctrl.SetCompact(!s.Compact)
				return actionDoneMsg{label: "保存界面设置", err: err}
			})
		}},
		{label: "托盘程序", desc: "独立可执行文件 kitten-meta-tray", value: "D-Bus StatusNotifierItem", kind: "info"},
		{label: "关于", desc: "Kitten Meta · Bubble Tea + mihomo", value: version.Version, kind: "info"},
	}
	return items
}

func (m *Model) moveSetting(delta int) {
	items := m.settingsItems()
	if len(items) == 0 {
		return
	}
	m.settingsIdx = clamp(m.settingsIdx, 0, len(items)-1)
	step := 1
	if delta < 0 {
		step = -1
	}
	remaining := delta
	for remaining != 0 {
		next := m.settingsIdx + step
		if next < 0 || next >= len(items) {
			break
		}
		m.settingsIdx = next
		remaining -= step
		if !items[m.settingsIdx].header {
			if (delta > 0 && remaining <= 0) || (delta < 0 && remaining >= 0) {
				break
			}
		}
	}
	// Skip headers in either direction.
	for m.settingsIdx >= 0 && m.settingsIdx < len(items) && items[m.settingsIdx].header {
		m.settingsIdx += step
	}
	m.settingsIdx = clamp(m.settingsIdx, 0, len(items)-1)
}

func (m *Model) renderSettings(cw, ch int) []string {
	items := m.settingsItems()
	if len(items) == 0 {
		return emptyState(cw, ch, "没有可配置项", "按 r 刷新")
	}
	m.settingsIdx = clamp(m.settingsIdx, 0, len(items)-1)
	if m.settingsIdx < 0 || items[m.settingsIdx].header {
		m.settingsIdx = 0
		for m.settingsIdx < len(items) && items[m.settingsIdx].header {
			m.settingsIdx++
		}
	}
	visible := max(3, ch)
	m.settingsScroll = adjustScroll(m.settingsScroll, m.settingsIdx, visible)
	lines := make([]string, 0, ch)
	bodyH := max(1, ch)
	end := min(len(items), m.settingsScroll+bodyH)
	y := 0
	for i := m.settingsScroll; i < end; i++ {
		item := items[i]
		if item.header {
			lines = append(lines, sectionHeader(item.label, cw))
			y++
			continue
		}
		selected := i == m.settingsIdx
		idx := i
		wasSelected := selected
		zoneH := 1
		if selected {
			zoneH = 2
		}
		m.addPageZone(0, y, cw, zoneH, func() tea.Cmd {
			if wasSelected {
				if items[idx].activate != nil {
					return items[idx].activate()
				}
				return nil
			}
			m.settingsIdx = idx
			return nil
		})
		marker := "  "
		if selected {
			marker = "▸ "
		}
		label := item.label
		value := item.value
		desc := item.desc
		lineW := cw - 2
		valueW := min(30, max(12, lineW/3))
		leftW := lineW - valueW - 1
		left := marker + fitPlain(label, leftW-2)
		if selected {
			padW := max(1, lineW-lipgloss.Width(left)-lipgloss.Width(value))
			row := rowStyle(cMint, true, true).Render(left) +
				selectedBg.Render(strings.Repeat(" ", padW)) +
				rowStyle(cFg, true, true).Render(value)
			line := renderSelectedLine(row, lineW)
			descLine := mutedStyle.Render("    " + fitPlain(desc, lineW-4))
			lines = append(lines, line, descLine)
			y += 2
		} else {
			line := alignRow(fgStyle.Render(left), valueStyle(value, item.kind), lineW)
			lines = append(lines, panelStyle.Render(padANSI(line, lineW)))
			y++
		}
	}
	for len(lines) < ch {
		lines = append(lines, panelStyle.Render(strings.Repeat(" ", cw)))
	}
	if len(lines) > ch {
		lines = lines[:ch]
	}
	return lines
}

func valueStyle(value, kind string) string {
	value = sanitize(value)
	switch kind {
	case "toggle":
		if value == "开启" || value == "已授权" {
			return mintStyle.Render("● " + value)
		}
		return mutedStyle.Render("○ " + value)
	case "action":
		return blueStyle.Render(value + " ›")
	case "info":
		return dimStyle.Render(value)
	default:
		return amberStyle.Render(value)
	}
}

func adjustScroll(scroll, selected, visible int) int {
	if visible <= 0 {
		return 0
	}
	if selected < scroll {
		return selected
	}
	if selected >= scroll+visible {
		return selected - visible + 1
	}
	return scroll
}
