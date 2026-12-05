package tui

import tea "github.com/charmbracelet/bubbletea"

type mouseZone struct {
	x, y, w, h int
	action     func() tea.Cmd
}

func (m *Model) addZone(x, y, w, h int, action func() tea.Cmd) {
	if w <= 0 || h <= 0 || action == nil {
		return
	}
	m.mouseZones = append(m.mouseZones, mouseZone{x: x, y: y, w: w, h: h, action: action})
}

// addPageZone registers a zone relative to the current page body's top-left.
func (m *Model) addPageZone(x, y, w, h int, action func() tea.Cmd) {
	m.addZone(m.zoneBaseX+x, m.zoneBaseY+y, w, h, action)
}

func (m *Model) addModePillZones(baseX, baseY int, pills []modePill) {
	for _, pill := range pills {
		targetMode := pill.mode
		m.addPageZone(baseX+pill.xOff, baseY, pill.w, 1, func() tea.Cmd {
			if m.snap.Mode == targetMode {
				return nil
			}
			return m.setModeCmd(targetMode)
		})
	}
}

func (m *Model) zoneAt(x, y int) (mouseZone, bool) {
	for i := len(m.mouseZones) - 1; i >= 0; i-- {
		z := m.mouseZones[i]
		if x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h {
			return z, true
		}
	}
	return mouseZone{}, false
}
