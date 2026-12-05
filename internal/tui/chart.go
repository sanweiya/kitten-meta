package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/controller"
)

var blocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

func sparklineRow(values []int64, width int, fg lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	baseStyle := lipgloss.NewStyle().Foreground(cBorder)
	barStyle := lipgloss.NewStyle().Foreground(fg)
	if len(values) == 0 {
		return baseStyle.Render(strings.Repeat("·", width))
	}
	if len(values) > width {
		values = values[len(values)-width:]
	}
	var maxV int64
	for _, v := range values {
		if v > maxV {
			maxV = v
		}
	}
	if maxV <= 0 {
		return baseStyle.Render(strings.Repeat("·", width))
	}
	pad := width - len(values)
	var b strings.Builder
	for _, v := range values {
		if v <= 0 {
			b.WriteRune('▁')
			continue
		}
		idx := int(float64(v) / float64(maxV) * float64(len(blocks)-1))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(blocks) {
			idx = len(blocks) - 1
		}
		b.WriteRune(blocks[idx])
	}
	if pad > 0 {
		return baseStyle.Render(strings.Repeat("·", pad)) + barStyle.Render(b.String())
	}
	return barStyle.Render(b.String())
}

func renderTrafficChart(samples []controller.Sample, w, h int) []string {
	if w < 20 || h < 2 {
		return nil
	}
	down := make([]int64, 0, len(samples))
	up := make([]int64, 0, len(samples))
	for _, s := range samples {
		down = append(down, s.Down)
		up = append(up, s.Up)
	}
	graphW := w - 3
	var maxDown, maxUp int64
	for _, v := range down {
		if v > maxDown {
			maxDown = v
		}
	}
	for _, v := range up {
		if v > maxUp {
			maxUp = v
		}
	}
	lines := []string{
		alignRow(mintStyle.Render("↓ 下载")+"  "+blueStyle.Render("↑ 上传"), dimStyle.Render("峰值 ↓ "+humanSpeed(maxDown)+"  ↑ "+humanSpeed(maxUp)), w),
		mintStyle.Render("↓ ") + sparklineRow(down, graphW, cMint),
		blueStyle.Render("↑ ") + sparklineRow(up, graphW, cBlue),
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	for i := range lines {
		lines[i] = panelStyle.Render(padANSI(lines[i], w))
	}
	return lines
}

func barLine(fraction float64, width int, color lipgloss.Color) string {
	if width < 1 {
		return ""
	}
	fraction = minFloat(maxFloat(fraction, 0), 1)
	filled := int(float64(width) * fraction)
	return lipgloss.NewStyle().Foreground(color).Render(strings.Repeat("█", filled)) +
		mutedStyle.Render(strings.Repeat("░", width-filled))
}
