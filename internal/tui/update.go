package tui

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/controller"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
)

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	if tc := m.consumeToastCmd(); tc != nil {
		if cmd == nil {
			cmd = tc
		} else {
			cmd = tea.Batch(cmd, tc)
		}
	}
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.applyTheme(msg.IsDark())
		return m, nil
	case tea.ResumeMsg:
		return m, tea.RequestBackgroundColor
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ready = true
		m.compact = m.settings.Compact || m.width < 78
		m.searchInput.SetWidth(max(20, m.width-24))
		m.cmdInput.SetWidth(max(20, m.width-24))
		m.resizeModal()
		if m.opts.OnPage != nil && m.lastPageReport == "" {
			m.lastPageReport = m.currentPageID()
			m.opts.OnPage(m.lastPageReport)
		}
		return m, nil
	case tickMsg:
		m.tick++
		if m.snap.State == controller.StateRunning && !m.snap.StartedAt.IsZero() {
			m.snap.Uptime = time.Since(m.snap.StartedAt)
		}
		m.compact = m.settings.Compact || m.width < 78
		if !m.toast.Until.IsZero() && time.Now().After(m.toast.Until) {
			m.toast = Toast{}
		}
		if m.page == PageLogs && m.logFollow {
			m.logScroll = len(m.filteredLogs())
		}
		cmds := []tea.Cmd{m.nextTickCmd()}
		now := time.Now()
		if m.page == PageRules && m.snap.State == controller.StateRunning && now.Sub(m.lastRulesRefresh) >= 15*time.Second {
			m.lastRulesRefresh = now
			cmds = append(cmds, m.refreshPageCmd())
		}
		// Low-frequency authoritative resync: protects the UI from a dropped
		// event frame and picks up changes made by the tray or another client.
		if m.ctrl != nil && now.Sub(m.lastReconcile) >= 30*time.Second {
			m.lastReconcile = now
			cmds = append(cmds, m.reconcileCmd())
		}
		return m, tea.Batch(cmds...)
	case toastExpireMsg:
		if uint64(msg) == m.toastSeq && !m.toast.Until.IsZero() && !time.Now().Before(m.toast.Until) {
			m.toast = Toast{}
		}
		return m, nil
	case saveLastPageMsg:
		if msg.seq == m.pageSaveSeq && m.ctrl != nil && msg.page == m.currentPageID() && msg.page != m.settings.LastPage {
			m.settings.LastPage = msg.page
			go func(p string) { _ = m.ctrl.SetLastPage(p) }(msg.page)
		}
		return m, nil
	case spinnerTickMsg:
		if m.busy == "" {
			m.spinnerActive = false
			return m, nil
		}
		m.spinner++
		return m, spinnerTickCmd()
	case eventMsg:
		cmd := m.handleEvent(controller.Event(msg))
		return m, tea.Batch(cmd, waitEvent(m.ctrl.Events()))
	case logsLoadedMsg:
		m.logs = msg.logs
		m.pendingLogs = 0
		m.logFollow = true
		m.logScroll = len(m.filteredLogs())
		return m, nil
	case logsClearedMsg:
		m.logs = nil
		m.logScroll = 0
		return m, nil
	case profilesMsg:
		m.profiles = []controller.ProfileSummary(msg)
		m.syncProfileSelection()
		return m, nil
	case actionDoneMsg:
		m.busy = ""
		m.spinnerActive = false
		// Most commands change something that is already visible (a switch,
		// the current profile, the node highlight, …). Only report errors and
		// results that would otherwise be invisible, instead of a toast for
		// every key press.
		if msg.err != nil {
			m.setToast("error", msg.err.Error())
		} else {
			if msg.label == "重启内核" || msg.label == "启动内核" || msg.label == "停止内核" {
				m.pendingRestart = false
			}
			if msg.info != "" {
				m.setToast("info", msg.info)
			}
		}
		if msg.label == "编辑配置" {
			return m, tea.Batch(m.reconcileCmd(), tea.RequestBackgroundColor)
		}
		return m, m.reconcileCmd()
	case reconcileMsg:
		m.settings = msg.settings
		m.snap = msg.snap
		m.autostart = msg.autostart
		m.compact = msg.settings.Compact || m.width < 78
		return m, nil
	case coreUpdateMsg:
		m.busy = ""
		m.spinnerActive = false
		if msg.err != nil {
			m.setToast("error", msg.err.Error())
			return m, nil
		}
		if !core.IsNewer(msg.rel.Current, msg.rel.Tag) {
			m.setToast("info", "已是最新版本 "+msg.rel.Tag)
			return m, nil
		}
		m.modal = newCoreUpdateModal(msg.rel)
		m.resizeModal()
		return m, nil
	case coreInstallMsg:
		m.busy = ""
		m.spinnerActive = false
		m.modal = nil
		m.coreProgress = nil
		if msg.err != nil {
			m.setToast("error", msg.err.Error())
			return m, nil
		}
		m.setToast("success", "mihomo 已安装 · 按 R 重启内核")
		m.pendingRestart = true
		m.pendingRestartPID = m.snap.PID
		m.pendingRestartStarted = m.snap.StartedAt
		return m, nil
	case manualCreatedMsg:
		m.busy = ""
		m.spinnerActive = false
		if msg.err != nil {
			m.setToast("error", msg.err.Error())
			return m, nil
		}
		m.setToast("success", "配置已创建，正在打开编辑器…")
		return m, m.editProfileCmd(msg.id)
	case execEditorMsg:
		return m, tea.ExecProcess(msg.cmd, func(err error) tea.Msg {
			return m.finishEditor(msg, err)
		})
	case refreshedMsg:
		return m, nil
	case NavigateMsg:
		if msg.Page == "" {
			return m, nil
		}
		page := pageFromID(msg.Page)
		return m, m.navigate(page, true)
	case ShowMsg:
		// The app process already tried to raise the terminal window. Avoid a
		// toast here so external "show" requests do not cover the footer hints.
		return m, nil
	case QuitMsg:
		return m, tea.Quit
	case ToastMsg:
		m.setToast(msg.Level, msg.Text)
		return m, nil
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	default:
		if m.modal != nil && m.modal.kind == modalPrompt {
			return m, m.updateModal(msg)
		}
		if m.cmdMode {
			var cmd tea.Cmd
			m.cmdInput, cmd = m.cmdInput.Update(msg)
			return m, cmd
		}
		if m.searchMode {
			prev := m.searchInput.Value()
			var cmd tea.Cmd
			m.searchInput, cmd = m.searchInput.Update(msg)
			if next := m.searchInput.Value(); next != prev {
				m.search = next
				m.resetSelection()
			}
			return m, cmd
		}
	}
	return m, nil
}

func (m *Model) handleEvent(ev controller.Event) tea.Cmd {
	switch ev.Type {
	case controller.EventState:
		if snap, ok := ev.Data.(controller.Snapshot); ok {
			m.snap = snap
			if m.pendingRestart {
				if snap.State == controller.StateStopped ||
					snap.State == controller.StateStarting ||
					(snap.State == controller.StateRunning && (snap.PID != m.pendingRestartPID || !snap.StartedAt.Equal(m.pendingRestartStarted))) {
					m.pendingRestart = false
				}
			}
		}
	case controller.EventMetrics, controller.EventTraffic:
		if metrics, ok := ev.Data.(controller.Metrics); ok {
			m.metrics = metrics
			now := time.Now()
			if len(m.history) == 0 || now.Sub(m.history[len(m.history)-1].At) >= 700*time.Millisecond {
				m.history = append(m.history, controller.Sample{At: now, Up: metrics.Up, Down: metrics.Down})
				if len(m.history) > 120 {
					m.history = m.history[len(m.history)-120:]
				}
			}
		}
	case controller.EventLog:
		if m.logPause {
			m.pendingLogs++
			return nil
		}
		if entry, ok := ev.Data.(controller.LogEntry); ok {
			m.logs = append(m.logs, entry)
			if len(m.logs) > 2000 {
				m.logs = m.logs[len(m.logs)-2000:]
			}
			if m.logFollow {
				m.logScroll = len(m.filteredLogs())
			}
		}
	case controller.EventLogsCleared:
		m.logs = nil
		m.logScroll = 0
	case controller.EventConnections:
		if list, ok := ev.Data.([]mihomo.Connection); ok {
			m.connections = list
			m.connIdx = clamp(m.connIdx, 0, max(0, len(m.filteredConnections())-1))
		}
	case controller.EventProxies:
		if view, ok := ev.Data.(controller.ProxiesView); ok {
			m.proxies = view
			m.syncProxySelection()
		}
	case controller.EventRules:
		if list, ok := ev.Data.([]mihomo.Rule); ok {
			m.rules = list
			m.ruleIdx = clamp(m.ruleIdx, 0, max(0, len(m.filteredRules())-1))
		}
	case controller.EventProfiles:
		if list, ok := ev.Data.([]controller.ProfileSummary); ok {
			m.profiles = list
			m.syncProfileSelection()
		}
	case controller.EventSettings:
		if settings, ok := ev.Data.(config.Settings); ok {
			m.settings = settings
			m.compact = settings.Compact || m.width < 78
		}
	case controller.EventToast:
		if toast, ok := ev.Data.(controller.Toast); ok {
			m.setToast(toast.Level, toast.Text)
		}
	case controller.EventCoreProgress:
		if progress, ok := ev.Data.(controller.CoreProgress); ok {
			m.coreProgress = &progress
			if m.modal != nil && m.modal.kind == modalCoreProgress {
				m.modal.progress = progress
			}
		}
	case controller.EventType("navigate"):
		if page, ok := ev.Data.(string); ok {
			return m.navigate(pageFromID(page), true)
		}
	case controller.EventType("daemon-shutdown"), controller.EventType("daemon-gone"):
		m.setToast("info", "后台服务已停止")
		return tea.Quit
	case controller.EventNode, controller.EventMode, controller.EventConnectionsDel:
		// Snapshot follows on the state event; nothing else to do.
	}
	return nil
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	mouse := msg.Mouse()
	delta := 0
	if _, isWheel := msg.(tea.MouseWheelMsg); isWheel {
		switch mouse.Button {
		case tea.MouseWheelUp:
			delta = -1
		case tea.MouseWheelDown:
			delta = 1
		}
	}
	_, isClick := msg.(tea.MouseClickMsg)
	if m.modal != nil {
		if delta != 0 && m.modal.kind == modalHelp {
			m.modal.scroll = max(0, m.modal.scroll+delta)
			return m, nil
		}
		if isClick && mouse.Button == tea.MouseLeft {
			if zone, ok := m.zoneAt(mouse.X, mouse.Y); ok {
				return m, zone.action()
			}
			if m.modal.kind == modalHelp || m.modal.kind == modalMode {
				m.modal = nil
			}
		}
		return m, nil
	}
	if delta != 0 {
		m.scrollPage(delta)
		return m, nil
	}
	if !isClick || mouse.Button != tea.MouseLeft {
		return m, nil
	}
	if zone, ok := m.zoneAt(mouse.X, mouse.Y); ok {
		return m, zone.action()
	}
	return m, nil
}

func (m *Model) scrollPage(delta int) {
	switch m.page {
	case PageProxies:
		if m.proxyFocus == 0 {
			m.moveProxyGroup(delta)
		} else {
			m.moveProxyNode(delta * 2)
		}
	case PageProfiles:
		m.profileIdx = clamp(m.profileIdx+delta*2, 0, max(0, len(m.filteredProfiles())-1))
	case PageConnections:
		m.connIdx = clamp(m.connIdx+delta*2, 0, max(0, len(m.filteredConnections())-1))
	case PageRules:
		m.ruleIdx = clamp(m.ruleIdx+delta*4, 0, max(0, len(m.filteredRules())-1))
	case PageLogs:
		m.logFollow = false
		m.logScroll = max(0, m.logScroll+delta*3)
	case PageSettings:
		m.moveSetting(delta)
	}
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if m.modal != nil {
		return m, m.updateModal(msg)
	}
	if m.cmdMode {
		switch msg.String() {
		case "esc":
			m.cmdMode = false
			m.cmdInput.Blur()
			return m, nil
		case "enter":
			value := strings.TrimSpace(m.cmdInput.Value())
			m.cmdMode = false
			m.cmdInput.Blur()
			return m, m.executeCommand(value)
		default:
			var cmd tea.Cmd
			m.cmdInput, cmd = m.cmdInput.Update(msg)
			return m, cmd
		}
	}
	if m.searchMode {
		switch msg.String() {
		case "esc":
			m.searchMode = false
			m.search = ""
			m.searchInput.Blur()
			m.resetSelection()
			return m, nil
		case "enter":
			m.searchMode = false
			m.searchInput.Blur()
			return m, nil
		case "ctrl+u":
			m.searchInput.SetValue("")
			m.search = ""
			m.resetSelection()
			return m, nil
		default:
			var cmd tea.Cmd
			m.searchInput, cmd = m.searchInput.Update(msg)
			m.search = m.searchInput.Value()
			m.resetSelection()
			return m, cmd
		}
	}

	// Page-specific keys that would otherwise be swallowed by global
	// shortcuts. Logs uses 1–4 for levels, profiles uses R to rename.
	if m.page == PageLogs {
		switch msg.String() {
		case "1", "2", "3", "4":
			return m.handleLogsKey(msg)
		}
	}
	if m.page == PageProfiles && msg.String() == "R" {
		return m.handleProfilesKey(msg)
	}

	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "q":
		m.modal = newConfirm("关闭 TUI", "只关闭终端界面；内核、后台服务与托盘继续运行。下次运行 kitten-meta 会自动接管。", func() tea.Cmd { return tea.Quit })
		m.resizeModal()
		return m, nil
	case "Q":
		m.modal = newConfirm("停止全部", "停止后台服务并关闭托盘？内核是否停止取决于「服务退出时停止内核」设置。", func() tea.Cmd { return m.shutdownAllCmd() })
		m.resizeModal()
		return m, nil
	case "?":
		m.openHelp()
		return m, nil
	case ":":
		m.cmdMode = true
		m.cmdInput.SetValue("")
		return m, m.cmdInput.Focus()
	case "/":
		m.searchMode = true
		m.searchInput.SetValue(m.search)
		m.searchInput.CursorEnd()
		return m, m.searchInput.Focus()
	case "esc":
		if m.search != "" {
			m.search = ""
			m.resetSelection()
		}
		return m, nil
	case "1", "2", "3", "4", "5", "6", "7":
		n, _ := strconv.Atoi(msg.String())
		return m, m.navigate(Page(n-1), true)
	case "tab":
		return m, m.navigate((m.page+1)%pageCount, true)
	case "shift+tab":
		return m, m.navigate((m.page+pageCount-1)%pageCount, true)
	case "m":
		next := map[string]string{"rule": "global", "global": "direct", "direct": "rule"}[m.snap.Mode]
		if next == "" {
			next = "rule"
		}
		return m, m.setModeCmd(next)
	case "S":
		return m, m.toggleCoreCmd()
	case "R":
		return m, m.restartCoreCmd()
	case "r":
		return m, m.refreshPageCmd()
	}

	switch m.page {
	case PageOverview:
		return m.handleOverviewKey(msg)
	case PageProxies:
		return m.handleProxiesKey(msg)
	case PageProfiles:
		return m.handleProfilesKey(msg)
	case PageConnections:
		return m.handleConnectionsKey(msg)
	case PageRules:
		return m.handleRulesKey(msg)
	case PageLogs:
		return m.handleLogsKey(msg)
	case PageSettings:
		return m.handleSettingsKey(msg)
	}
	return m, nil
}

func (m *Model) resetSelection() {
	m.proxyGroupIdx, m.proxyNodeIdx = 0, 0
	m.profileIdx, m.connIdx, m.ruleIdx = 0, 0, 0
	m.connScroll, m.ruleScroll, m.proxyGroupScroll, m.proxyNodeScroll = 0, 0, 0, 0
	m.profileScroll, m.settingsScroll = 0, 0
	if m.page == PageLogs {
		m.logScroll = 0
	}
}

func (m *Model) handleOverviewKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "s":
		return m, m.setSystemProxyCmd(!m.snap.SystemProxy)
	case "t":
		return m, m.setTUNCmd(!m.snap.TUN)
	case "l":
		return m, m.setLANCmd(!m.snap.AllowLAN)
	case "a":
		return m, m.setAutostartCmd(!m.autostart)
	case "c":
		return m, m.copyEnvCmd()
	case "i":
		return m, m.checkCoreUpdateCmd()
	case "g", "y":
		return m, m.grantTUNCmd()
	case "enter":
		if m.snap.State != controller.StateRunning {
			return m, m.startCoreCmd()
		}
	}
	return m, nil
}

func (m *Model) selectProxyGroup(idx int) {
	groups := m.proxies.Groups
	if len(groups) == 0 {
		return
	}
	m.proxyGroupIdx = clamp(idx, 0, len(groups)-1)
	m.proxyGroupName = groups[m.proxyGroupIdx]
	m.proxyNodeIdx = 0
	m.proxyNodeName = ""
	m.proxyNodeScroll = 0
	m.selectActiveNodeInGroup()
}

func (m *Model) moveProxyGroup(delta int) {
	m.selectProxyGroup(m.proxyGroupIdx + delta)
}

func (m *Model) selectProxyNode(idx int) {
	nodes := m.visibleNodes()
	if len(nodes) == 0 {
		m.proxyNodeIdx = 0
		m.proxyNodeName = ""
		return
	}
	m.proxyNodeIdx = clamp(idx, 0, len(nodes)-1)
	m.proxyNodeName = nodes[m.proxyNodeIdx].Name
}

func (m *Model) moveProxyNode(delta int) {
	m.selectProxyNode(m.proxyNodeIdx + delta)
}

func (m *Model) handleProxiesKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if m.proxyFocus == 0 {
			m.moveProxyGroup(-1)
		} else {
			m.moveProxyNode(-1)
		}
	case "down", "j":
		if m.proxyFocus == 0 {
			m.moveProxyGroup(1)
		} else {
			m.moveProxyNode(1)
		}
	case "left", "h":
		m.proxyFocus = 0
	case "right", "l":
		m.proxyFocus = 1
	case "enter":
		node, ok := m.selectedNode()
		group := m.currentGroupName()
		if ok && group != "" {
			if m.currentGroupAuto() {
				m.setToast("info", "自动策略组由内核选择节点，不能手动切换")
				return m, nil
			}
			return m, m.selectProxyCmd(group, node.Name)
		}
	case "t":
		if node, ok := m.selectedNode(); ok {
			return m, m.testProxyCmd(node.Name)
		}
	case "T":
		if group := m.currentGroupName(); group != "" {
			return m, m.testGroupCmd(group)
		}
	case "o":
		m.proxySort = (m.proxySort + 1) % 3
		m.proxyNodeIdx = 0
		m.proxyNodeName = ""
		m.proxyNodeScroll = 0
		label := []string{"默认顺序", "按延迟排序（最快优先）", "按名称排序"}[m.proxySort]
		m.setToast("info", label)
	case "pgup":
		m.moveProxyNode(-8)
	case "pgdown":
		m.moveProxyNode(8)
	case "g":
		m.selectProxyNode(0)
	case "G":
		m.selectProxyNode(len(m.visibleNodes()) - 1)
	}
	return m, nil
}

func (m *Model) selectProfileIdx(idx int) {
	list := m.filteredProfiles()
	if len(list) == 0 {
		m.profileIdx = 0
		m.profileSelectedID = ""
		return
	}
	m.profileIdx = clamp(idx, 0, len(list)-1)
	m.profileSelectedID = list[m.profileIdx].ID
}

func (m *Model) openDeleteProfileModal(p controller.ProfileSummary) {
	id := p.ID
	m.modal = newConfirm("删除配置", "确认删除「"+p.Name+"」？此操作不可撤销。", func() tea.Cmd {
		return m.deleteProfileCmd(id)
	})
	m.resizeModal()
}

func (m *Model) openRenameProfileModal(p controller.ProfileSummary) {
	id := p.ID
	m.modal = newPrompt("重命名配置", "输入新的显示名称。", p.Name, func(value string) tea.Cmd {
		if value == "" {
			m.setToast("error", "名称不能为空")
			return nil
		}
		return m.renameProfileCmd(id, value)
	})
	m.resizeModal()
}

func (m *Model) triggerUpdateProfile(p controller.ProfileSummary) tea.Cmd {
	if p.Kind != config.KindRemote {
		m.setToast("info", "本地配置无需从网络更新")
		return nil
	}
	return m.updateProfileCmd(p.ID)
}

func (m *Model) handleProfilesKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		m.selectProfileIdx(m.profileIdx - 1)
	case "down", "j":
		m.selectProfileIdx(m.profileIdx + 1)
	case "pgup":
		m.selectProfileIdx(m.profileIdx - 8)
	case "pgdown":
		m.selectProfileIdx(m.profileIdx + 8)
	case "[":
		if p, ok := m.currentProfile(); ok {
			m.profileSelectedID = p.ID
			return m, m.moveProfileCmd(p.ID, -1)
		}
	case "]":
		if p, ok := m.currentProfile(); ok {
			m.profileSelectedID = p.ID
			return m, m.moveProfileCmd(p.ID, 1)
		}
	case "n":
		m.modal = newAddProfileModal()
		m.resizeModal()
	case "enter":
		if p, ok := m.currentProfile(); ok {
			return m, m.selectProfileCmd(p.ID)
		}
	case "u":
		if p, ok := m.currentProfile(); ok {
			return m, m.triggerUpdateProfile(p)
		}
	case "U":
		return m, m.updateAllProfilesCmd()
	case "e":
		if p, ok := m.currentProfile(); ok {
			return m, m.editProfileCmd(p.ID)
		}
	case "d":
		if p, ok := m.currentProfile(); ok {
			m.openDeleteProfileModal(p)
		}
	case "R":
		if p, ok := m.currentProfile(); ok {
			m.openRenameProfileModal(p)
		}
	case "a":
		if p, ok := m.currentProfile(); ok {
			return m, m.toggleProfileAutoCmd(p.ID, !p.AutoUpdate)
		}
	case "x":
		if p, ok := m.currentProfile(); ok {
			id := p.ID
			defaultPath := "~/" + sanitizeFilename(p.Name) + ".yaml"
			m.modal = newPrompt("导出配置", "输入目标路径。", defaultPath, func(value string) tea.Cmd {
				if value == "" {
					return nil
				}
				return m.exportProfileCmd(id, value)
			})
			m.resizeModal()
		}
	case "r":
		return m, func() tea.Msg { return profilesMsg(m.ctrl.Profiles()) }
	}
	return m, nil
}

func sanitizeFilename(name string) string {
	repl := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", "\"", "-", "<", "-", ">", "-", "|", "-", " ", "-")
	out := strings.Trim(repl.Replace(name), "-.")
	if out == "" {
		return "kitten-meta"
	}
	return out
}

func (m *Model) handleConnectionsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	list := m.filteredConnections()
	switch msg.String() {
	case "up", "k":
		m.connIdx = clamp(m.connIdx-1, 0, max(0, len(list)-1))
	case "down", "j":
		m.connIdx = clamp(m.connIdx+1, 0, max(0, len(list)-1))
	case "pgup":
		m.connIdx = clamp(m.connIdx-10, 0, max(0, len(list)-1))
	case "pgdown":
		m.connIdx = clamp(m.connIdx+10, 0, max(0, len(list)-1))
	case "g":
		m.connIdx = 0
	case "G":
		m.connIdx = max(0, len(list)-1)
	case "x":
		if c, ok := m.currentConnection(); ok {
			return m, m.closeConnectionCmd(c.ID)
		}
	case "X":
		m.modal = newConfirm("断开全部连接", "确认关闭所有活动连接？", func() tea.Cmd {
			return m.closeAllConnectionsCmd()
		})
		m.resizeModal()
	case "o":
		m.connSort = (m.connSort + 1) % 3
		label := []string{"按主机排序", "按流量排序", "最新连接优先"}[m.connSort]
		m.setToast("info", label)
	case "r":
		return m, m.refreshPageCmd()
	}
	return m, nil
}

func (m *Model) handleRulesKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	list := m.filteredRules()
	switch msg.String() {
	case "up", "k":
		m.ruleIdx = clamp(m.ruleIdx-1, 0, max(0, len(list)-1))
	case "down", "j":
		m.ruleIdx = clamp(m.ruleIdx+1, 0, max(0, len(list)-1))
	case "pgup":
		m.ruleIdx = clamp(m.ruleIdx-12, 0, max(0, len(list)-1))
	case "pgdown":
		m.ruleIdx = clamp(m.ruleIdx+12, 0, max(0, len(list)-1))
	case "g":
		m.ruleIdx = 0
	case "G":
		m.ruleIdx = max(0, len(list)-1)
	case "r":
		return m, m.refreshPageCmd()
	}
	return m, nil
}

func (m *Model) handleLogsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	logs := m.filteredLogs()
	switch msg.String() {
	case "up", "k":
		m.logFollow = false
		m.logScroll = max(0, m.logScroll-1)
	case "down", "j":
		m.logScroll = min(len(logs), m.logScroll+1)
		if m.logScroll >= len(logs)-1 {
			m.logFollow = true
		}
	case "pgup":
		m.logFollow = false
		m.logScroll = max(0, m.logScroll-10)
	case "pgdown":
		m.logScroll = min(len(logs), m.logScroll+10)
	case "g":
		m.logFollow = false
		m.logScroll = 0
	case "G":
		m.logFollow = true
		m.logScroll = len(logs)
	case "f":
		m.logFollow = !m.logFollow
		if m.logFollow {
			m.logScroll = len(logs)
		}
	case "p":
		m.logPause = !m.logPause
		if !m.logPause {
			m.logFollow = true
			return m, m.loadLogsCmd()
		}
	case "1":
		m.logLevel = ""
		m.logFollow = true
	case "2":
		m.logLevel = "info"
	case "3":
		m.logLevel = "warning"
	case "4":
		m.logLevel = "error"
	case "c":
		m.logs = nil
		m.logScroll = 0
		return m, m.clearLogsCmd()
	case "s":
		return m, m.exportLogsCmd()
	}
	return m, nil
}

func (m *Model) handleSettingsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	items := m.settingsItems()
	switch msg.String() {
	case "up", "k":
		m.moveSetting(-1)
	case "down", "j":
		m.moveSetting(1)
	case "pgup":
		for i := 0; i < 6; i++ {
			m.moveSetting(-1)
		}
	case "pgdown":
		for i := 0; i < 6; i++ {
			m.moveSetting(1)
		}
	case "g":
		m.settingsIdx = 0
		m.moveSetting(1)
	case "G":
		m.settingsIdx = max(0, len(items)-1)
		m.moveSetting(-1)
	case "enter":
		if m.settingsIdx >= 0 && m.settingsIdx < len(items) && items[m.settingsIdx].activate != nil {
			return m, items[m.settingsIdx].activate()
		}
	case "i":
		return m, m.checkCoreUpdateCmd()
	case "y":
		return m, m.grantTUNCmd()
	case "o":
		return m, m.openDataDirCmd()
	case "R":
		return m, m.restartCoreCmd()
	}
	return m, nil
}

func (m *Model) executeCommand(line string) tea.Cmd {
	if line == "" {
		return nil
	}
	fields := strings.Fields(line)
	cmd := strings.ToLower(fields[0])
	args := fields[1:]
	switch cmd {
	case "start":
		return m.startCoreCmd()
	case "stop":
		return m.stopCoreCmd()
	case "restart":
		return m.restartCoreCmd()
	case "toggle":
		return m.toggleCoreCmd()
	case "quit", "exit":
		return tea.Quit
	case "shutdown", "quit-all":
		m.modal = newConfirm("停止全部", "停止后台服务并关闭托盘？内核是否停止取决于「服务退出时停止内核」设置。", func() tea.Cmd { return m.shutdownAllCmd() })
		m.resizeModal()
		return nil
	case "mode":
		if len(args) == 0 {
			m.setToast("error", "用法：mode rule|global|direct")
			return nil
		}
		return m.setModeCmd(args[0])
	case "proxy":
		if len(args) == 0 {
			m.setToast("error", "用法：proxy on|off")
			return nil
		}
		return m.setSystemProxyCmd(args[0] == "on" || args[0] == "true")
	case "tun":
		if len(args) == 0 {
			m.setToast("error", "用法：tun on|off")
			return nil
		}
		return m.setTUNCmd(args[0] == "on" || args[0] == "true")
	case "lan":
		if len(args) == 0 {
			m.setToast("error", "用法：lan on|off")
			return nil
		}
		return m.setLANCmd(args[0] == "on" || args[0] == "true")
	case "page":
		if len(args) == 0 {
			m.setToast("error", "用法：page overview|proxies|profiles|connections|rules|logs|settings")
			return nil
		}
		return m.navigate(pageFromID(args[0]), true)
	case "refresh":
		return m.refreshPageCmd()
	case "update":
		if len(args) > 0 && args[0] == "all" {
			return m.updateAllProfilesCmd()
		}
		if p, ok := m.currentProfile(); ok {
			return m.updateProfileCmd(p.ID)
		}
	case "install-core", "core-update":
		return m.checkCoreUpdateCmd()
	case "help":
		m.openHelp()
		return nil
	case "logs":
		return m.navigate(PageLogs, true)
	case "settings":
		return m.navigate(PageSettings, true)
	case "test":
		if node, ok := m.selectedNode(); ok {
			return m.testProxyCmd(node.Name)
		}
	case "copy-env":
		return m.copyEnvCmd()
	default:
		m.setToast("error", "未知命令："+line)
	}
	return nil
}
