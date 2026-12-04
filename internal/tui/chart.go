package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/cx/kitten-meta/internal/controller"
)

var blocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

func sparklineRow(values []int64, width int) string {
	if width <= 0 {
		return ""
	}
	if len(values) == 0 {
		return mutedStyle.Render(strings.Repeat("▁", width))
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
		// All samples are zero. Rendering a full row of ▁ looks like a
		// horizontal border; leave the plot empty instead.
		return strings.Repeat(" ", width)
	}
	var b strings.Builder
	for i := 0; i < width-len(values); i++ {
		b.WriteRune(' ')
	}
	for _, v := range values {
		if maxV <= 0 {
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
	return b.String()
}

func renderTrafficChart(samples []controller.Sample, w, h int) []string {
	if w < 20 || h < 3 {
		return nil
	}
	down := make([]int64, 0, len(samples))
	up := make([]int64, 0, len(samples))
	for _, s := range samples {
		down = append(down, s.Down)
		up = append(up, s.Up)
	}
	graphW := w - 4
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
		alignRow(mintStyle.Render("↓ 下载")+"   "+blueStyle.Render("↑ 上传"), mutedStyle.Render("最近 60 秒"), w),
		mintStyle.Render("↓ ") + mintStyle.Render(sparklineRow(down, graphW)),
		blueStyle.Render("↑ ") + blueStyle.Render(sparklineRow(up, graphW)),
		dimStyle.Render("峰值 ↓ " + humanSpeed(maxDown) + "  ↑ " + humanSpeed(maxUp)),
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
