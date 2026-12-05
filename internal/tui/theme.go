package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Palette: a warm ink console rather than a copy of the GTK client.
var (
	cBg      = lipgloss.Color("#0f1117")
	cPanel   = lipgloss.Color("#171b24")
	cPanelHi = lipgloss.Color("#2a3140")
	cBorder  = lipgloss.Color("#2b3444")
	cFg      = lipgloss.Color("#e9e3d6")
	cDim     = lipgloss.Color("#9aa3b5")
	cMuted   = lipgloss.Color("#657089")
	cMint    = lipgloss.Color("#7fd1ae")
	cAmber   = lipgloss.Color("#e8b86d")
	cCoral   = lipgloss.Color("#e07a5f")
	cBlue    = lipgloss.Color("#8ab4f8")
	cPurple  = lipgloss.Color("#c4a7e7")
	cRose    = lipgloss.Color("#e09a9a")
)

var (
	baseStyle      = lipgloss.NewStyle().Foreground(cFg)
	dimStyle       = lipgloss.NewStyle().Foreground(cDim)
	mutedStyle     = lipgloss.NewStyle().Foreground(cMuted)
	fgStyle        = lipgloss.NewStyle().Foreground(cFg)
	boldStyle      = lipgloss.NewStyle().Foreground(cFg).Bold(true)
	mintStyle      = lipgloss.NewStyle().Foreground(cMint)
	amberStyle     = lipgloss.NewStyle().Foreground(cAmber)
	coralStyle     = lipgloss.NewStyle().Foreground(cCoral)
	blueStyle      = lipgloss.NewStyle().Foreground(cBlue)
	purpleStyle    = lipgloss.NewStyle().Foreground(cPurple)
	selectedStyle  = lipgloss.NewStyle().Background(cPanelHi).Foreground(cMint).Bold(true)
	selectedBg     = lipgloss.NewStyle().Background(cPanelHi)
	sidebarStyle   = lipgloss.NewStyle().Foreground(cFg)
	activeNavStyle = lipgloss.NewStyle().Background(cPanelHi).Foreground(cMint).Bold(true)
	panelStyle     = lipgloss.NewStyle().Foreground(cFg)
	panelHiStyle   = lipgloss.NewStyle().Foreground(cFg)
	keyCapStyle    = lipgloss.NewStyle().Foreground(cBlue).Bold(true)
)

func hintPair(key, label string) string {
	return keyCapStyle.Render(key) + " " + dimStyle.Render(label)
}

func rowStyle(fg lipgloss.Color, selected, bold bool) lipgloss.Style {
	st := lipgloss.NewStyle().Foreground(fg)
	if selected {
		st = st.Background(cPanelHi)
	}
	if bold {
		st = st.Bold(true)
	}
	return st
}

func renderSelectedLine(s string, w int) string {
	s = fitANSI(s, w)
	pad := w - lipgloss.Width(s)
	if pad > 0 {
		s += selectedBg.Render(strings.Repeat(" ", pad))
	}
	return s
}

func sectionHeader(title string, w int) string {
	prefix := mintStyle.Bold(true).Render("  " + title)
	pw := lipgloss.Width(prefix)
	rest := max(0, w-pw-2)
	if rest < 4 {
		return prefix
	}
	return prefix + " " + lipgloss.NewStyle().Foreground(cBorder).Render(strings.Repeat("─", rest))
}

func stateColor(state string) lipgloss.Color {
	switch state {
	case "running":
		return cMint
	case "starting", "stopping":
		return cAmber
	case "error":
		return cCoral
	default:
		return cMuted
	}
}

func stateLabel(state string) string {
	switch state {
	case "running":
		return "已连接"
	case "starting":
		return "正在启动"
	case "stopping":
		return "正在停止"
	case "error":
		return "运行异常"
	default:
		return "未运行"
	}
}

type modeSpec struct {
	key   string
	label string
	desc  string
}

var proxyModes = []modeSpec{
	{key: "rule", label: "规则", desc: "按规则分流（推荐）"},
	{key: "global", label: "全局", desc: "全部流量走 GLOBAL 策略组"},
	{key: "direct", label: "直连", desc: "全部流量直接连接，不经代理"},
}

type modePill struct {
	mode string
	xOff int
	w    int
}

func modeLabel(mode string) string {
	for _, spec := range proxyModes {
		if spec.key == mode {
			return spec.label
		}
	}
	return "规则"
}

func renderModePills(active string, withPrefix bool) (string, []modePill) {
	if active != "global" && active != "direct" {
		active = "rule"
	}
	var b strings.Builder
	xOff := 0
	if withPrefix {
		prefix := dimStyle.Render("模式 ")
		b.WriteString(prefix)
		xOff += lipgloss.Width(prefix)
	}
	pills := make([]modePill, 0, len(proxyModes))
	for i, spec := range proxyModes {
		if i > 0 {
			b.WriteByte(' ')
			xOff++
		}
		var rendered string
		if spec.key == active {
			rendered = lipgloss.NewStyle().Background(cPanelHi).Foreground(cBlue).Bold(true).Render("[" + spec.label + "]")
		} else {
			rendered = dimStyle.Render("[" + spec.label + "]")
		}
		pw := lipgloss.Width(rendered)
		pills = append(pills, modePill{mode: spec.key, xOff: xOff, w: pw})
		b.WriteString(rendered)
		xOff += pw
	}
	return b.String(), pills
}

func levelColor(level string) lipgloss.Color {
	switch strings.ToLower(level) {
	case "error", "fatal":
		return cCoral
	case "warning", "warn":
		return cAmber
	case "debug":
		return cPurple
	default:
		return cBlue
	}
}

func levelLabel(level string) string {
	switch strings.ToLower(level) {
	case "error", "fatal":
		return "ERR"
	case "warning", "warn":
		return "WRN"
	case "debug":
		return "DBG"
	default:
		return "INF"
	}
}

func delayColor(ms int) lipgloss.Color {
	switch {
	case ms <= 0:
		return cMuted
	case ms < 200:
		return cMint
	case ms < 500:
		return cAmber
	default:
		return cCoral
	}
}

func dot(state string) string {
	return lipgloss.NewStyle().Foreground(stateColor(state)).Render("●")
}

func chip(text string, fg lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(fg).Bold(true).Render("[" + text + "]")
}

// box draws a titled rounded panel with exact outer dimensions.
func box(title string, w, h int, body []string, borderColor lipgloss.Color, bg lipgloss.Color) string {
	if w < 6 || h < 3 {
		return ""
	}
	if borderColor == "" {
		borderColor = cBorder
	}
	if bg == "" {
		bg = cPanel
	}
	border := lipgloss.NewStyle().Foreground(borderColor)
	titleStyle := lipgloss.NewStyle().Foreground(cFg).Bold(true)
	inner := w - 4
	top := ""
	if strings.TrimSpace(title) == "" {
		top = border.Render("╭" + strings.Repeat("─", w-2) + "╮")
	} else {
		title = fitPlain(title, max(0, w-6))
		dashes := w - 5 - ansi.StringWidth(title)
		if dashes < 0 {
			dashes = 0
		}
		top = border.Render("╭─ ") + titleStyle.Render(title) + border.Render(" "+strings.Repeat("─", dashes)+"╮")
	}
	lines := make([]string, 0, h)
	lines = append(lines, top)
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		line = padANSI(line, inner)
		lines = append(lines, border.Render("│")+" "+line+" "+border.Render("│"))
	}
	lines = append(lines, border.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return strings.Join(lines, "\n")
}

// flatBox is a borderless block with a subtle background.
func flatBox(w, h int, body []string, bg lipgloss.Color) string {
	if w < 2 || h < 1 {
		return ""
	}
	lines := make([]string, h)
	for i := 0; i < h; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		lines[i] = padANSI(line, w)
	}
	return strings.Join(lines, "\n")
}

func isEmojiRune(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF:
		return true
	case r >= 0xE0020 && r <= 0xE007F:
		return true
	case r == 0xFE0E || r == 0xFE0F || r == 0x200D || r == 0x20E3:
		return true
	case r >= 0x2600 && r <= 0x26FF:
		return r != 0x2699
	case r >= 0x2700 && r <= 0x27BF:
		return r != 0x2713 && r != 0x2715 && r != 0x2717
	case r >= 0x2B00 && r <= 0x2BFF:
		return true
	case r >= 0x231A && r <= 0x23FF:
		return true
	default:
		return false
	}
}

func sanitize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	skipSpaceAfterEmoji := false
	hasVisible := false
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			if !skipSpaceAfterEmoji {
				b.WriteByte(' ')
				hasVisible = true
			}
			skipSpaceAfterEmoji = false
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			continue
		case isEmojiRune(r):
			if b.Len() == 0 || strings.HasSuffix(b.String(), " ") {
				skipSpaceAfterEmoji = true
			}
		case r == ' ':
			if skipSpaceAfterEmoji {
				continue
			}
			b.WriteByte(' ')
		default:
			skipSpaceAfterEmoji = false
			b.WriteRune(r)
			hasVisible = true
		}
	}
	out := strings.TrimRight(b.String(), " ")
	if out == "" && strings.TrimSpace(s) != "" && !hasVisible {
		return "—"
	}
	return out
}

func fitPlain(s string, w int) string {
	s = sanitize(s)
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= w {
		return s
	}
	if w == 1 {
		return "…"
	}
	return ansi.Truncate(s, w, "…")
}

func fitANSI(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

func padANSI(s string, w int) string {
	s = fitANSI(s, w)
	pad := w - lipgloss.Width(s)
	if pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

func alignRow(left, right string, w int) string {
	right = fitANSI(right, max(0, w/2))
	leftW := w - lipgloss.Width(right)
	return padANSI(fitANSI(left, leftW), leftW) + right
}

func center(s string, w int) string {
	s = fitANSI(s, w)
	pad := w - lipgloss.Width(s)
	if pad <= 0 {
		return s
	}
	left := pad / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", pad-left)
}

func humanSpeed(n int64) string {
	v := float64(max64(n, 0))
	if v < 1024 {
		return fmt.Sprintf("%.0f B/s", v)
	}
	units := []string{"KB/s", "MB/s", "GB/s"}
	for _, u := range units {
		v /= 1024
		if v < 1024 {
			if v >= 100 {
				return fmt.Sprintf("%.0f %s", v, u)
			}
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f TB/s", v/1024)
}

func humanBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	v := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	for _, u := range units {
		if v < 1024 || u == units[len(units)-1] {
			if v >= 100 {
				return fmt.Sprintf("%.0f %s", v, u)
			}
			if v >= 10 {
				return fmt.Sprintf("%.1f %s", v, u)
			}
			return fmt.Sprintf("%.2f %s", v, u)
		}
		v /= 1024
	}
	return "0 B"
}

func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Seconds())
	days := sec / 86400
	hours := (sec % 86400) / 3600
	mins := (sec % 3600) / 60
	ss := sec % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02d:%02d", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", hours, mins, ss)
	}
	return fmt.Sprintf("%02d:%02d", mins, ss)
}

func timeAgo(unix int64) string {
	if unix <= 0 {
		return "从未"
	}
	d := time.Since(time.Unix(unix, 0))
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	default:
		return time.Unix(unix, 0).Format("2006-01-02")
	}
}

func expiryText(unix int64) string {
	if unix <= 0 {
		return "到期时间未知"
	}
	d := time.Until(time.Unix(unix, 0))
	if d <= 0 {
		return "已过期"
	}
	return "剩余 " + humanDuration(d)
}

func truncateMiddle(s string, w int) string {
	s = sanitize(s)
	if w <= 0 {
		return ""
	}
	total := ansi.StringWidth(s)
	if total <= w {
		return s
	}
	if w < 5 {
		return fitPlain(s, w)
	}
	left := (w - 1) / 2
	right := w - 1 - left
	out := ansi.Truncate(s, left, "") + "…" + ansi.TruncateLeft(s, total-right, "")
	if ansi.StringWidth(out) > w {
		return ansi.Truncate(out, w, "")
	}
	return out
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func lipglossPlaceStyle(w, h int, content string) string {
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, content, lipgloss.WithWhitespaceBackground(cBg))
}

func progressBar(fraction float64, width int, fg lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	fraction = minFloat(maxFloat(fraction, 0), 1)
	filled := int(float64(width) * fraction)
	style := lipgloss.NewStyle().Foreground(fg)
	return style.Render(strings.Repeat("█", filled)) + mutedStyle.Render(strings.Repeat("░", width-filled))
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
