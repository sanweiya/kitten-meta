package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/controller"
	"github.com/cx/kitten-meta/internal/core"
	"github.com/cx/kitten-meta/internal/system"
)

type tickMsg time.Time
type spinnerTickMsg time.Time
type toastExpireMsg uint64
type saveLastPageMsg struct {
	seq  uint64
	page string
}
type eventMsg controller.Event
type profilesMsg []controller.ProfileSummary
type logsLoadedMsg struct {
	logs []controller.LogEntry
}
type logsClearedMsg struct{}
type actionDoneMsg struct {
	label        string
	err          error
	info         string
	restoreMouse bool
}
type coreUpdateMsg struct {
	rel core.Release
	err error
}
type coreInstallMsg struct {
	path string
	err  error
}
type manualCreatedMsg struct {
	id  string
	err error
}
type execEditorMsg struct {
	cmd      *exec.Cmd
	path     string
	id       string
	original string
}
type refreshedMsg struct{}
type reconcileMsg struct {
	settings  config.Settings
	snap      controller.Snapshot
	autostart bool
}

// NavigateMsg asks the running TUI to switch pages.
type NavigateMsg struct{ Page string }

// ShowMsg asks the running TUI to surface itself.
type ShowMsg struct{}

// QuitMsg asks the running TUI to exit.
type QuitMsg struct{}

func (m *Model) startBusy(label string, cmd tea.Cmd) tea.Cmd {
	m.busy = label
	if !m.spinnerActive {
		m.spinnerActive = true
		return tea.Batch(cmd, spinnerTickCmd())
	}
	return cmd
}

func (m *Model) run(label string, fn func() error) tea.Cmd {
	return m.startBusy(label, func() tea.Msg {
		return actionDoneMsg{label: label, err: fn()}
	})
}

func (m *Model) toggleCoreCmd() tea.Cmd {
	return m.run("切换内核", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		defer cancel()
		return m.ctrl.Toggle(ctx)
	})
}

func (m *Model) startCoreCmd() tea.Cmd {
	return m.run("启动内核", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		defer cancel()
		return m.ctrl.Start(ctx)
	})
}

func (m *Model) stopCoreCmd() tea.Cmd {
	return m.run("停止内核", func() error {
		m.ctrl.Stop(context.Background())
		return nil
	})
}

func (m *Model) restartCoreCmd() tea.Cmd {
	return m.run("重启内核", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		defer cancel()
		return m.ctrl.Restart(ctx)
	})
}

func (m *Model) setModeCmd(mode string) tea.Cmd {
	return m.run("切换模式", func() error { return m.ctrl.SetMode(mode) })
}

func (m *Model) setSystemProxyCmd(enabled bool) tea.Cmd {
	return m.run("设置系统代理", func() error { return m.ctrl.SetSystemProxy(enabled) })
}

func (m *Model) setTUNCmd(enabled bool) tea.Cmd {
	return m.run("设置 TUN", func() error { return m.ctrl.SetTUN(enabled) })
}

func (m *Model) setTUNStackCmd(stack string) tea.Cmd {
	return m.run("设置 TUN 栈", func() error { return m.ctrl.SetTUNStack(stack) })
}

func (m *Model) setLANCmd(enabled bool) tea.Cmd {
	return m.run("设置局域网", func() error { return m.ctrl.SetAllowLAN(enabled) })
}

func (m *Model) setIPv6Cmd(enabled bool) tea.Cmd {
	return m.run("设置 IPv6", func() error { return m.ctrl.SetIPv6(enabled) })
}

func (m *Model) setAutostartCmd(enabled bool) tea.Cmd {
	return m.run("设置开机启动", func() error { return m.ctrl.SetAutostart(enabled, "") })
}

func (m *Model) setAutoStartCoreCmd(enabled bool) tea.Cmd {
	return m.run("设置自动启动", func() error { return m.ctrl.SetAutoStartCore(enabled) })
}

func (m *Model) setStopOnQuitCmd(enabled bool) tea.Cmd {
	return m.run("设置退出行为", func() error { return m.ctrl.SetStopCoreOnQuit(enabled) })
}

func (m *Model) setAutoUpdateCmd(enabled bool) tea.Cmd {
	return m.run("设置订阅更新", func() error { return m.ctrl.SetAutoUpdateProfiles(enabled) })
}

func (m *Model) setSilentStartCmd(enabled bool) tea.Cmd {
	return m.run("设置静默启动", func() error { return m.ctrl.SetSilentStart(enabled) })
}

func (m *Model) setShowTrayCmd(enabled bool) tea.Cmd {
	return m.startBusy("设置托盘", func() tea.Msg {
		return actionDoneMsg{label: "设置托盘", err: m.ctrl.SetShowTray(enabled)}
	})
}

// reconcileCmd re-reads the authoritative settings and snapshot after an
// action. It is a safety net for lost/throttled event frames: a successful
// action must never leave the visible row stuck on the old value.
func (m *Model) reconcileCmd() tea.Cmd {
	ctrl := m.ctrl
	return func() tea.Msg {
		return reconcileMsg{
			settings:  ctrl.Settings(),
			snap:      ctrl.Snapshot(),
			autostart: system.AutostartEnabled(),
		}
	}
}

func (m *Model) refreshPageCmd() tea.Cmd {
	ctrl := m.ctrl
	page := m.page
	return func() tea.Msg {
		switch page {
		case PageProxies:
			ctrl.RefreshProxies()
		case PageProfiles:
			return profilesMsg(ctrl.Profiles())
		case PageConnections:
			ctrl.RefreshConnections()
		case PageRules:
			ctrl.RefreshRules()
		}
		return refreshedMsg{}
	}
}

func (m *Model) testProxyCmd(name string) tea.Cmd {
	return m.startBusy("测试延迟", func() tea.Msg {
		delay, err := m.ctrl.TestProxy(name)
		if err != nil {
			return actionDoneMsg{label: "测试延迟", err: err}
		}
		if delay <= 0 {
			return actionDoneMsg{label: "测试延迟", err: fmt.Errorf("%s 延迟测试超时", name)}
		}
		return actionDoneMsg{label: "测试延迟", info: fmt.Sprintf("%s · %d ms", name, delay)}
	})
}

func (m *Model) testGroupCmd(group string) tea.Cmd {
	return m.startBusy("测试分组", func() tea.Msg {
		result, err := m.ctrl.TestGroup(group)
		if err != nil {
			return actionDoneMsg{label: "测试分组", err: err}
		}
		ok, total := 0, len(result)
		for _, d := range result {
			if d > 0 {
				ok++
			}
		}
		return actionDoneMsg{label: "测试分组", info: fmt.Sprintf("%s · %d/%d 可用", group, ok, total)}
	})
}

func (m *Model) selectProxyCmd(group, name string) tea.Cmd {
	return m.run("切换节点", func() error { return m.ctrl.SelectProxy(group, name) })
}

func (m *Model) addRemoteCmd(url string) tea.Cmd {
	return m.startBusy("下载订阅", func() tea.Msg {
		_, err := m.ctrl.AddRemoteProfile(url, "")
		return actionDoneMsg{label: "下载订阅", err: err}
	})
}

func (m *Model) addLocalCmd(path string) tea.Cmd {
	return m.startBusy("导入配置", func() tea.Msg {
		_, err := m.ctrl.AddLocalProfile(path, "")
		return actionDoneMsg{label: "导入配置", err: err}
	})
}

func (m *Model) addManualCmd(name string) tea.Cmd {
	return m.startBusy("创建配置", func() tea.Msg {
		p, err := m.ctrl.AddManualProfile(name, config.SampleProfile)
		if err != nil {
			return manualCreatedMsg{err: err}
		}
		return manualCreatedMsg{id: p.ID}
	})
}

func (m *Model) updateProfileCmd(id string) tea.Cmd {
	return m.run("更新订阅", func() error {
		_, err := m.ctrl.UpdateProfile(id)
		return err
	})
}

func (m *Model) updateAllProfilesCmd() tea.Cmd {
	return m.run("更新全部订阅", func() error {
		_, err := m.ctrl.UpdateAllProfiles()
		return err
	})
}

func (m *Model) deleteProfileCmd(id string) tea.Cmd {
	return m.run("删除配置", func() error { return m.ctrl.DeleteProfile(id) })
}

func (m *Model) selectProfileCmd(id string) tea.Cmd {
	return m.run("切换配置", func() error { return m.ctrl.SelectProfile(id) })
}

func (m *Model) renameProfileCmd(id, name string) tea.Cmd {
	return m.run("重命名配置", func() error { return m.ctrl.RenameProfile(id, name) })
}

func (m *Model) moveProfileCmd(id string, delta int) tea.Cmd {
	return m.run("调整配置顺序", func() error { return m.ctrl.MoveProfile(id, delta) })
}

func (m *Model) toggleProfileAutoCmd(id string, enabled bool) tea.Cmd {
	return m.run("设置自动更新", func() error { return m.ctrl.SetProfileAutoUpdate(id, enabled) })
}

func (m *Model) exportProfileCmd(id, path string) tea.Cmd {
	return m.run("导出配置", func() error { return m.ctrl.ExportProfile(id, config.ExpandPath(path)) })
}

func (m *Model) closeConnectionCmd(id string) tea.Cmd {
	return m.run("关闭连接", func() error { return m.ctrl.CloseConnection(id) })
}

func (m *Model) closeAllConnectionsCmd() tea.Cmd {
	return m.run("断开全部连接", func() error { return m.ctrl.CloseAllConnections() })
}

func (m *Model) exportLogsCmd() tea.Cmd {
	return m.startBusy("导出日志", func() tea.Msg {
		path := filepath.Join(m.opts.Paths.Logs, "tui-"+time.Now().Format("20060102-150405")+".log")
		if err := m.ctrl.ExportLogs(path); err != nil {
			return actionDoneMsg{label: "导出日志", err: err}
		}
		return actionDoneMsg{label: "导出日志", info: "已导出到 " + path}
	})
}

func (m *Model) copyEnvCmd() tea.Cmd {
	port := m.settings.MixedPort
	if port <= 0 {
		port = 7900
	}
	env := fmt.Sprintf("export http_proxy=http://127.0.0.1:%d\nexport https_proxy=http://127.0.0.1:%d\nexport all_proxy=socks5://127.0.0.1:%d\nexport HTTP_PROXY=http://127.0.0.1:%d\nexport HTTPS_PROXY=http://127.0.0.1:%d\nexport ALL_PROXY=socks5://127.0.0.1:%d\nexport no_proxy=localhost,127.0.0.1,::1\nexport NO_PROXY=localhost,127.0.0.1,::1\n", port, port, port, port, port, port)
	return func() tea.Msg {
		if err := system.CopyToClipboard(env); err != nil {
			return actionDoneMsg{label: "复制环境变量", err: err}
		}
		return actionDoneMsg{label: "复制环境变量", info: fmt.Sprintf("已复制代理环境变量（端口 %d）", port)}
	}
}

func (m *Model) checkCoreUpdateCmd() tea.Cmd {
	return m.startBusy("检查内核更新", func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		rel, err := m.ctrl.CheckCoreUpdate(ctx)
		return coreUpdateMsg{rel: rel, err: err}
	})
}

func (m *Model) installCoreCmd(rel core.Release) tea.Cmd {
	m.modal = &modal{kind: modalCoreProgress, title: "安装 mihomo", progress: controller.CoreProgress{Percent: 1, Message: "准备下载…"}}
	m.resizeModal()
	return m.startBusy("安装内核", func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		path, err := m.ctrl.InstallCore(ctx, rel)
		return coreInstallMsg{path: path, err: err}
	})
}

func (m *Model) grantTUNCmd() tea.Cmd {
	return m.run("授权 TUN", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		defer cancel()
		return m.ctrl.GrantTUN(ctx)
	})
}

func (m *Model) openDataDirCmd() tea.Cmd {
	return m.run("打开数据目录", func() error { return m.ctrl.OpenDataDir() })
}

func (m *Model) setCorePathCmd(path string) tea.Cmd {
	return m.run("设置内核路径", func() error { return m.ctrl.SetCorePath(path) })
}

func (m *Model) setTestURLCmd(url string) tea.Cmd {
	return m.run("设置测试地址", func() error { return m.ctrl.SetTestURL(url) })
}

func (m *Model) setLogLevelCmd(level string) tea.Cmd {
	return m.run("设置日志级别", func() error { return m.ctrl.SetLogLevel(level) })
}

func (m *Model) setPortsCmd(mixed, api int) tea.Cmd {
	return m.run("设置端口", func() error { return m.ctrl.SetPorts(mixed, api) })
}

func (m *Model) setUpdateIntervalCmd(hours int) tea.Cmd {
	return m.run("设置更新间隔", func() error { return m.ctrl.SetUpdateInterval(hours) })
}

func (m *Model) chooseAddProfile(choice int) tea.Cmd {
	switch choice {
	case 0:
		m.modal = newPrompt("远程订阅链接", "支持 Clash / mihomo YAML，或 base64 编码的订阅内容。", "", func(value string) tea.Cmd {
			if value == "" {
				m.setToast("error", "订阅链接不能为空")
				return nil
			}
			return m.addRemoteCmd(value)
		})
		m.resizeModal()
		return nil
	case 1:
		m.modal = newPrompt("本地 YAML 路径", "输入绝对路径或 ~/ 开头的路径。", "", func(value string) tea.Cmd {
			if value == "" {
				m.setToast("error", "路径不能为空")
				return nil
			}
			return m.addLocalCmd(value)
		})
		m.resizeModal()
		return nil
	case 2:
		m.modal = newPrompt("配置名称", "创建后会打开外部编辑器；保存并退出即可生效。", "我的配置", func(value string) tea.Cmd {
			if value == "" {
				value = "手动配置"
			}
			return m.addManualCmd(value)
		})
		m.resizeModal()
		return nil
	default:
		return nil
	}
}

func (m *Model) editProfileCmd(id string) tea.Cmd {
	return func() tea.Msg {
		content, err := m.ctrl.ProfileContent(id)
		if err != nil {
			return actionDoneMsg{label: "编辑配置", err: err}
		}
		tmp, err := os.CreateTemp("", "kitten-meta-*.yaml")
		if err != nil {
			return actionDoneMsg{label: "编辑配置", err: err}
		}
		path := tmp.Name()
		if _, err := tmp.WriteString(content); err != nil {
			_ = tmp.Close()
			_ = os.Remove(path)
			return actionDoneMsg{label: "编辑配置", err: err}
		}
		_ = tmp.Close()
		editor := os.Getenv("VISUAL")
		if editor == "" {
			editor = os.Getenv("EDITOR")
		}
		if editor == "" {
			editor = "vi"
		}
		parts := strings.Fields(editor)
		if len(parts) == 0 {
			parts = []string{"vi"}
		}
		cmd := exec.Command(parts[0], append(parts[1:], path)...)
		return execEditorMsg{cmd: cmd, path: path, id: id, original: content}
	}
}

func (m *Model) finishEditor(msg execEditorMsg, err error) tea.Msg {
	defer os.Remove(msg.path)
	if err != nil {
		return actionDoneMsg{label: "编辑配置", err: fmt.Errorf("编辑器退出异常：%w", err), restoreMouse: true}
	}
	content, readErr := os.ReadFile(msg.path)
	if readErr != nil {
		return actionDoneMsg{label: "编辑配置", err: readErr, restoreMouse: true}
	}
	if string(content) == msg.original {
		return actionDoneMsg{label: "编辑配置", info: "配置未修改", restoreMouse: true}
	}
	if err := m.ctrl.SaveProfileContent(msg.id, string(content)); err != nil {
		return actionDoneMsg{label: "编辑配置", err: err, restoreMouse: true}
	}
	return actionDoneMsg{label: "编辑配置", restoreMouse: true}
}

func (m *Model) loadLogsCmd() tea.Cmd {
	ctrl := m.ctrl
	return func() tea.Msg {
		return logsLoadedMsg{logs: ctrl.Logs()}
	}
}

func (m *Model) clearLogsCmd() tea.Cmd {
	ctrl := m.ctrl
	return func() tea.Msg {
		ctrl.ClearLogs()
		return logsClearedMsg{}
	}
}

func (m *Model) shutdownAllCmd() tea.Cmd {
	return tea.Sequence(
		func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := m.ctrl.ShutdownDaemon(ctx)
			return actionDoneMsg{label: "停止后台服务", err: err}
		},
		tea.Quit,
	)
}

func (m *Model) saveExportLogs() tea.Cmd { return m.exportLogsCmd() }

func (m *Model) openSettingsPage() tea.Cmd { return m.navigate(PageSettings, true) }

func (m *Model) openLogsPage() tea.Cmd { return m.navigate(PageLogs, true) }
