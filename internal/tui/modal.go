package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/controller"
	"github.com/cx/kitten-meta/internal/core"
)

type modalKind int

const (
	modalHelp modalKind = iota + 1
	modalAddProfile
	modalPrompt
	modalConfirm
	modalCoreUpdate
	modalCoreProgress
)

type modal struct {
	kind     modalKind
	title    string
	hint     string
	input    textinput.Model
	options  []string
	selected int
	scroll   int
	onSubmit func(string) tea.Cmd
	onYes    func() tea.Cmd
	onNo     func() tea.Cmd
	release  core.Release
	progress controller.CoreProgress
	width    int
}

func newPrompt(title, hint, value string, onSubmit func(string) tea.Cmd) *modal {
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetValue(value)
	ti.CursorEnd()
	ti.Focus()
	ti.CharLimit = 512
	return &modal{kind: modalPrompt, title: title, hint: hint, input: ti, onSubmit: onSubmit}
}

func newConfirm(title, hint string, onYes func() tea.Cmd) *modal {
	return &modal{kind: modalConfirm, title: title, hint: hint, options: []string{"取消", "确认"}, selected: 1, onYes: onYes}
}

func newAddProfileModal() *modal {
	return &modal{
		kind:     modalAddProfile,
		title:    "新增配置",
		hint:     "选择一种导入方式。订阅支持 Clash / mihomo YAML 与 base64 编码。",
		options:  []string{"远程订阅链接", "导入本地 YAML 文件", "创建手动配置", "取消"},
		selected: 0,
	}
}

func newHelpModal() *modal {
	return &modal{kind: modalHelp, title: "快捷键", hint: "↑/↓ 滚动 · Esc 关闭"}
}

func newCoreUpdateModal(rel core.Release) *modal {
	return &modal{
		kind:     modalCoreUpdate,
		title:    "mihomo 内核更新",
		hint:     "下载完成后需要重启内核才会使用新版本。",
		options:  []string{"取消", "下载并安装"},
		selected: 1,
		release:  rel,
	}
}

func (m *Model) openHelp() {
	m.modal = newHelpModal()
	m.resizeModal()
}

func (m *Model) resizeModal() {
	if m.modal == nil {
		return
	}
	w := min(76, m.width-6)
	if w < 30 {
		w = max(20, m.width-2)
	}
	m.modal.width = w
	if m.modal.kind == modalPrompt {
		m.modal.input.Width = max(10, w-8)
	}
}

func (m *Model) updateModal(msg tea.Msg) tea.Cmd {
	mod := m.modal
	if mod == nil {
		return nil
	}
	key, isKey := msg.(tea.KeyMsg)
	if !isKey {
		if mod.kind == modalPrompt {
			var cmd tea.Cmd
			mod.input, cmd = mod.input.Update(msg)
			return cmd
		}
		return nil
	}
	switch mod.kind {
	case modalHelp:
		switch key.String() {
		case "esc", "q", "?":
			m.modal = nil
		case "up", "k":
			mod.scroll = max(0, mod.scroll-1)
		case "down", "j":
			mod.scroll++
		case "pgup":
			mod.scroll = max(0, mod.scroll-8)
		case "pgdown":
			mod.scroll += 8
		}
		return nil
	case modalPrompt:
		switch key.String() {
		case "esc":
			m.modal = nil
			return nil
		case "enter":
			value := strings.TrimSpace(mod.input.Value())
			m.modal = nil
			if mod.onSubmit != nil {
				return mod.onSubmit(value)
			}
			return nil
		default:
			var cmd tea.Cmd
			mod.input, cmd = mod.input.Update(msg)
			return cmd
		}
	case modalAddProfile:
		switch key.String() {
		case "esc":
			m.modal = nil
		case "up", "k":
			mod.selected = (mod.selected - 1 + len(mod.options)) % len(mod.options)
		case "down", "j", "tab":
			mod.selected = (mod.selected + 1) % len(mod.options)
		case "enter":
			choice := mod.selected
			m.modal = nil
			return m.chooseAddProfile(choice)
		}
		return nil
	case modalConfirm:
		switch key.String() {
		case "esc", "n", "N":
			m.modal = nil
			if mod.onNo != nil {
				return mod.onNo()
			}
		case "y", "Y":
			m.modal = nil
			if mod.onYes != nil {
				return mod.onYes()
			}
		case "left", "right", "tab", "shift+tab", "up", "down", "h", "l":
			if len(mod.options) == 2 {
				mod.selected = 1 - mod.selected
			}
		case "enter":
			yes := mod.selected == 1
			m.modal = nil
			if yes && mod.onYes != nil {
				return mod.onYes()
			}
			if !yes && mod.onNo != nil {
				return mod.onNo()
			}
		}
		return nil
	case modalCoreUpdate:
		switch key.String() {
		case "esc":
			m.modal = nil
		case "left", "right", "tab", "shift+tab", "up", "down", "h", "l":
			mod.selected = 1 - mod.selected
		case "enter":
			yes := mod.selected == 1
			rel := mod.release
			m.modal = nil
			if yes {
				return m.installCoreCmd(rel)
			}
		}
		return nil
	case modalCoreProgress:
		if key.String() == "esc" {
			m.modal = nil
		}
		return nil
	}
	return nil
}

func (m *Model) viewModal() string {
	mod := m.modal
	if mod == nil {
		return ""
	}
	innerW := mod.width - 4
	var body []string
	switch mod.kind {
	case modalHelp:
		lines := m.helpLines()
		available := max(4, m.height-8)
		if mod.scroll > len(lines)-available {
			mod.scroll = max(0, len(lines)-available)
		}
		end := min(len(lines), mod.scroll+available)
		for _, line := range lines[mod.scroll:end] {
			body = append(body, styleHelpLine(line))
		}
		if len(lines) > available {
			body = append(body, mutedStyle.Render(fmt.Sprintf("  … %d/%d 行", end, len(lines))))
		}
	case modalPrompt:
		body = append(body, dimStyle.Render(mod.hint), "", mod.input.View(), "", mutedStyle.Render("Enter 确认   Esc 取消"), "",
			mutedStyle.Render("  [ 取消 ]"), mintStyle.Render("  [ 确认 ]"))
	case modalAddProfile:
		body = append(body, dimStyle.Render(mod.hint), "")
		for i, option := range mod.options {
			if i == mod.selected {
				body = append(body, selectedStyle.Render(" "+option+" "))
			} else {
				body = append(body, fgStyle.Render(" "+option))
			}
		}
		body = append(body, "", mutedStyle.Render("↑/↓ 选择   Enter 确认   Esc 取消"))
	case modalConfirm:
		body = append(body, dimStyle.Render(mod.hint), "")
		for i, option := range mod.options {
			label := "  " + option
			if i == mod.selected {
				body = append(body, selectedStyle.Render(" "+label+" "))
			} else {
				body = append(body, fgStyle.Render(label))
			}
		}
		body = append(body, "", mutedStyle.Render("←/→ 选择   Enter 确认   y/n 快速选择   Esc 取消"))
	case modalCoreUpdate:
		body = append(body, dimStyle.Render(mod.hint), "")
		body = append(body, kvLine("当前版本", emptyIf(mod.release.Current, "未安装"), innerW))
		body = append(body, kvLine("最新版本", mod.release.Tag, innerW))
		body = append(body, kvLine("下载文件", mod.release.Asset, innerW))
		if mod.release.Size > 0 {
			body = append(body, kvLine("文件大小", humanBytes(mod.release.Size), innerW))
		}
		body = append(body, "")
		for i, option := range mod.options {
			if i == mod.selected {
				body = append(body, selectedStyle.Render(" "+option+" "))
			} else {
				body = append(body, fgStyle.Render("  "+option))
			}
		}
	case modalCoreProgress:
		body = append(body, "")
		body = append(body, mod.progress.Message)
		body = append(body, "")
		body = append(body, progressBar(float64(mod.progress.Percent)/100, max(10, innerW-4), cMint))
		body = append(body, fmt.Sprintf("%d%%", mod.progress.Percent))
		body = append(body, "", mutedStyle.Render("下载期间请保持网络连接 · Esc 隐藏"))
	}
	h := len(body) + 4
	if h > m.height-4 {
		h = m.height - 4
	}
	if h < 5 {
		h = 5
	}
	panel := box(mod.title, mod.width, h, body, cBlue, cPanel)
	panelX := (m.width - mod.width) / 2
	panelY := (m.height - h) / 2
	optionStart := 0
	switch mod.kind {
	case modalAddProfile, modalConfirm:
		optionStart = 2
	case modalCoreUpdate:
		optionStart = 6
		if mod.release.Size > 0 {
			optionStart++
		}
	}
	if mod.kind == modalPrompt {
		m.addZone(panelX, panelY+1+6, mod.width, 1, func() tea.Cmd {
			m.modal = nil
			return nil
		})
		m.addZone(panelX, panelY+1+7, mod.width, 1, func() tea.Cmd {
			value := strings.TrimSpace(mod.input.Value())
			m.modal = nil
			if mod.onSubmit != nil {
				return mod.onSubmit(value)
			}
			return nil
		})
	}
	if optionStart > 0 {
		for i := range mod.options {
			idx := i
			m.addZone(panelX, panelY+1+optionStart+i, mod.width, 1, func() tea.Cmd {
				if m.modal == nil {
					return nil
				}
				m.modal.selected = idx
				return m.updateModal(tea.KeyMsg{Type: tea.KeyEnter})
			})
		}
	}
	return lipglossPlace(m.width, m.height, panel)
}

func styleHelpLine(line string) string {
	if line == "" {
		return ""
	}
	if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "提示") {
		return lipgloss.NewStyle().Foreground(cMint).Bold(true).Render(line)
	}
	if strings.HasPrefix(line, "提示") {
		return mutedStyle.Render(line)
	}
	return fgStyle.Render(line)
}

func kvLine(label, value string, width int) string {
	left := dimStyle.Render(label)
	right := fgStyle.Render(fitPlain(value, max(4, width-14)))
	return alignRow(left, right, width)
}

func lipglossPlace(w, h int, content string) string {
	return lipglossPlaceStyle(w, h, content)
}
