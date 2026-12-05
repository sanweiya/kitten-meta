package tray

import (
	"fmt"
	"sync"

	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const menuPath = dbus.ObjectPath("/MenuBar")

const (
	idShow        int32 = 1
	idToggle      int32 = 2
	idStatus      int32 = 3
	idSep1        int32 = 4
	idSystemProxy int32 = 5
	idTUN         int32 = 6
	idLAN         int32 = 7
	idMode        int32 = 8
	idModeRule    int32 = 801
	idModeGlobal  int32 = 802
	idModeDirect  int32 = 803
	idProfile     int32 = 9
	idProfileBase int32 = 1000
	idSep2        int32 = 10
	idUpdate      int32 = 11
	idRefresh     int32 = 12
	idSettings    int32 = 13
	idQuit        int32 = 14
	idSep3        int32 = 15
	idAutostart   int32 = 16
	idCopyEnv     int32 = 17
	idSep4        int32 = 18
	idRestart     int32 = 19
	idNode        int32 = 20
	idNodeBase    int32 = 2000
	idSep5        int32 = 21
)

// MenuItem is a node in the tray menu.
type MenuItem struct {
	ID         int32
	Label      string
	Enabled    bool
	Visible    bool
	Type       string
	ToggleType string
	Toggle     int32
	Icon       string
	Children   []MenuItem
}

// MenuLayout is the wire representation expected by dbusmenu.
type MenuLayout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

// GroupProperties is one entry of GetGroupProperties.
type GroupProperties struct {
	ID         int32
	Properties map[string]dbus.Variant
}

type menuService struct {
	conn      *dbus.Conn
	props     *prop.Properties
	mu        sync.RWMutex
	state     ipc.State
	connected bool
	revision  uint32
	onAction  func(id int32)

	exported bool
}

func newMenuService(conn *dbus.Conn, onAction func(id int32)) (*menuService, error) {
	m := &menuService{conn: conn, onAction: onAction, revision: 1}
	props, err := prop.Export(conn, menuPath, prop.Map{
		"com.canonical.dbusmenu": {
			"Version":       {Value: uint32(3), Emit: prop.EmitConst},
			"TextDirection": {Value: "ltr", Emit: prop.EmitConst},
			"Status":        {Value: "normal", Emit: prop.EmitTrue},
			"IconThemePath": {Value: []string{}, Emit: prop.EmitConst},
		},
	})
	if err != nil {
		return nil, err
	}
	m.props = props
	if err := conn.Export(m, menuPath, "com.canonical.dbusmenu"); err != nil {
		return nil, err
	}
	node := &dbusIntrospectNode{
		Name: string(menuPath),
		Interfaces: []dbusIntrospectInterface{
			prop.IntrospectData,
			dbusmenuIntrospect,
		},
	}
	if err := conn.Export(newIntrospectable(node), menuPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return nil, err
	}
	return m, nil
}

// SetState updates the menu content and notifies the host. The state stream
// ticks at 1 Hz with live speeds; only fields that actually affect the menu
// should invalidate it, otherwise Cinnamon rebuilds the open menu every second.
func (m *menuService) SetState(state ipc.State, connected bool) {
	m.mu.Lock()
	same := m.connected == connected && menuStateEqual(m.state, state)
	m.state = state
	m.connected = connected
	if same {
		m.mu.Unlock()
		return
	}
	m.revision++
	rev := m.revision
	m.mu.Unlock()
	_ = m.conn.Emit(menuPath, "com.canonical.dbusmenu.LayoutUpdated", rev, int32(0))
}

func menuStateEqual(a, b ipc.State) bool {
	if a.AppRunning != b.AppRunning || a.CoreState != b.CoreState ||
		a.Mode != b.Mode || a.TUN != b.TUN || a.SystemProxy != b.SystemProxy || a.SystemProxyPref != b.SystemProxyPref ||
		a.Autostart != b.Autostart || a.AllowLAN != b.AllowLAN ||
		a.ProfileID != b.ProfileID || a.ProfileName != b.ProfileName ||
		a.CurrentGroup != b.CurrentGroup || a.CurrentNode != b.CurrentNode ||
		a.ProxyGroup != b.ProxyGroup {
		return false
	}
	if len(a.ProxyNodes) != len(b.ProxyNodes) {
		return false
	}
	for i := range a.ProxyNodes {
		if a.ProxyNodes[i] != b.ProxyNodes[i] {
			return false
		}
	}
	if len(a.Profiles) != len(b.Profiles) {
		return false
	}
	for i := range a.Profiles {
		if a.Profiles[i] != b.Profiles[i] {
			return false
		}
	}
	return true
}

func (m *menuService) current() (ipc.State, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state, m.connected
}

// GetLayout implements com.canonical.dbusmenu.GetLayout.
func (m *menuService) GetLayout(parentID int32, depth int32, names []string) (uint32, MenuLayout, *dbus.Error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := m.buildLocked()
	if parentID == 0 {
		root := MenuLayout{ID: 0, Properties: map[string]dbus.Variant{}, Children: layoutChildren(items, depth, 0)}
		return m.revision, root, nil
	}
	for _, item := range items {
		if found, ok := findLayout(item, parentID, depth, 0); ok {
			return m.revision, found, nil
		}
	}
	return m.revision, MenuLayout{ID: parentID, Properties: map[string]dbus.Variant{}}, nil
}

func layoutChildren(items []MenuItem, depth int32, level int32) []dbus.Variant {
	out := make([]dbus.Variant, 0, len(items))
	for _, item := range items {
		if !item.Visible {
			continue
		}
		node := MenuLayout{ID: item.ID, Properties: propertiesFor(item)}
		if (depth < 0 || level < depth) && len(item.Children) > 0 {
			node.Children = layoutChildren(item.Children, depth, level+1)
		}
		out = append(out, dbus.MakeVariant(node))
	}
	return out
}

func findLayout(item MenuItem, id int32, depth, level int32) (MenuLayout, bool) {
	if item.ID == id {
		node := MenuLayout{ID: item.ID, Properties: propertiesFor(item)}
		if depth < 0 || level < depth {
			node.Children = layoutChildren(item.Children, depth, level+1)
		}
		return node, true
	}
	for _, child := range item.Children {
		if found, ok := findLayout(child, id, depth, level+1); ok {
			return found, true
		}
	}
	return MenuLayout{}, false
}

func propertiesFor(item MenuItem) map[string]dbus.Variant {
	p := map[string]dbus.Variant{
		"label":   dbus.MakeVariant(item.Label),
		"enabled": dbus.MakeVariant(item.Enabled),
		"visible": dbus.MakeVariant(item.Visible),
		"type":    dbus.MakeVariant(item.Type),
	}
	if item.ToggleType != "" {
		p["toggle-type"] = dbus.MakeVariant(item.ToggleType)
		p["toggle-state"] = dbus.MakeVariant(item.Toggle)
	}
	if len(item.Children) > 0 {
		p["children-display"] = dbus.MakeVariant("submenu")
	}
	if item.Icon != "" {
		p["icon-name"] = dbus.MakeVariant(item.Icon)
	}
	return p
}

// GetGroupProperties implements com.canonical.dbusmenu.GetGroupProperties.
func (m *menuService) GetGroupProperties(ids []int32, names []string) ([]GroupProperties, *dbus.Error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := m.buildLocked()
	wanted := map[int32]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	var out []GroupProperties
	var walk func([]MenuItem)
	walk = func(list []MenuItem) {
		for _, item := range list {
			if len(wanted) == 0 || wanted[item.ID] {
				out = append(out, GroupProperties{ID: item.ID, Properties: propertiesFor(item)})
			}
			walk(item.Children)
		}
	}
	walk(items)
	return out, nil
}

// GetProperty implements com.canonical.dbusmenu.GetProperty.
func (m *menuService) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := m.buildLocked()
	for _, item := range items {
		if v, ok := findProperty(item, id, name); ok {
			return v, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

func findProperty(item MenuItem, id int32, name string) (dbus.Variant, bool) {
	if item.ID == id {
		v, ok := propertiesFor(item)[name]
		return v, ok
	}
	for _, child := range item.Children {
		if v, ok := findProperty(child, id, name); ok {
			return v, true
		}
	}
	return dbus.Variant{}, false
}

// menuEvent is one element of the a(isvu) EventGroup argument.
type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

// Event implements com.canonical.dbusmenu.Event.
func (m *menuService) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	m.click(id, eventID)
	return nil
}

// EventGroup implements com.canonical.dbusmenu.EventGroup. Cinnamon (and some
// other SNI hosts) batch clicks through this method instead of Event.
func (m *menuService) EventGroup(events []menuEvent) *dbus.Error {
	for _, ev := range events {
		m.click(ev.ID, ev.EventID)
	}
	return nil
}

func (m *menuService) click(id int32, eventID string) {
	if eventID != "clicked" || m.onAction == nil {
		return
	}
	go m.onAction(id)
}

// AboutToShow implements com.canonical.dbusmenu.AboutToShow.
func (m *menuService) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

// AboutToShowGroup implements com.canonical.dbusmenu.AboutToShowGroup.
func (m *menuService) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return nil, nil, nil
}

func (m *menuService) buildLocked() []MenuItem {
	state := m.state
	connected := m.connected
	if !connected {
		return []MenuItem{
			{ID: idStatus, Label: "Kitten Meta 未运行", Enabled: false, Visible: true, Type: "standard"},
			{ID: idSep1, Type: "separator", Visible: true, Enabled: false},
			{ID: idQuit, Label: "退出", Enabled: true, Visible: true, Type: "standard"},
		}
	}
	coreLabel := "启动内核"
	switch state.CoreState {
	case "running":
		coreLabel = "停止内核"
	case "starting":
		coreLabel = "正在启动…"
	case "stopping":
		coreLabel = "正在停止…"
	}
	busy := state.CoreState == "starting" || state.CoreState == "stopping"
	modeMenu := MenuItem{
		ID:      idMode,
		Label:   "代理模式：" + modeCN(state.Mode),
		Enabled: true,
		Visible: true,
		Type:    "standard",
		Children: []MenuItem{
			{ID: idModeRule, Label: "规则", Enabled: true, Visible: true, Type: "standard", ToggleType: "checkmark", Toggle: boolInt(state.Mode == "rule")},
			{ID: idModeGlobal, Label: "全局", Enabled: true, Visible: true, Type: "standard", ToggleType: "checkmark", Toggle: boolInt(state.Mode == "global")},
			{ID: idModeDirect, Label: "直连", Enabled: true, Visible: true, Type: "standard", ToggleType: "checkmark", Toggle: boolInt(state.Mode == "direct")},
		},
	}
	items := []MenuItem{
		{ID: idShow, Label: "打开主界面", Enabled: true, Visible: true, Type: "standard"},
		{ID: idToggle, Label: coreLabel, Enabled: !busy, Visible: true, Type: "standard"},
		{ID: idRestart, Label: "重启内核", Enabled: !busy && (state.CoreState == "running" || state.CoreState == "error"), Visible: true, Type: "standard"},
		{ID: idSep1, Type: "separator", Visible: true, Enabled: false},
		modeMenu,
	}
	if state.CoreState == "running" && state.ProxyGroup != "" && len(state.ProxyNodes) > 0 {
		nodeChildren := make([]MenuItem, 0, len(state.ProxyNodes))
		for i, name := range state.ProxyNodes {
			if i >= 100 {
				break
			}
			nodeChildren = append(nodeChildren, MenuItem{
				ID:         idNodeBase + int32(i),
				Label:      name,
				Enabled:    true,
				Visible:    true,
				Type:       "standard",
				ToggleType: "checkmark",
				Toggle:     boolInt(name == state.CurrentNode),
			})
		}
		nodeLabel := "切换节点"
		if state.CurrentNode != "" {
			nodeLabel = "节点：" + truncateRunes(state.CurrentNode, 24)
		}
		items = append(items, MenuItem{
			ID:       idNode,
			Label:    nodeLabel,
			Enabled:  true,
			Visible:  true,
			Type:     "standard",
			Children: nodeChildren,
		})
	}
	if len(state.Profiles) > 0 {
		profileChildren := make([]MenuItem, 0, len(state.Profiles))
		for i, p := range state.Profiles {
			if i >= 100 {
				break
			}
			profileChildren = append(profileChildren, MenuItem{
				ID:         idProfileBase + int32(i),
				Label:      p.Name,
				Enabled:    true,
				Visible:    true,
				Type:       "standard",
				ToggleType: "checkmark",
				Toggle:     boolInt(p.Current),
			})
		}
		profileLabel := "切换配置"
		if state.ProfileName != "" {
			profileLabel = "配置：" + truncateRunes(state.ProfileName, 24)
		}
		items = append(items, MenuItem{
			ID:       idProfile,
			Label:    profileLabel,
			Enabled:  true,
			Visible:  true,
			Type:     "standard",
			Children: profileChildren,
		})
	}
	isRemote := false
	for _, p := range state.Profiles {
		if p.ID == state.ProfileID && p.Kind == "remote" {
			isRemote = true
			break
		}
	}
	if isRemote {
		items = append(items, MenuItem{ID: idUpdate, Label: "更新当前订阅", Enabled: true, Visible: true, Type: "standard"})
	}
	items = append(items,
		MenuItem{ID: idSep3, Type: "separator", Visible: true, Enabled: false},
		MenuItem{ID: idSystemProxy, Label: "系统代理", Enabled: true, Visible: true, Type: "standard", ToggleType: "checkmark", Toggle: boolInt(state.SystemProxy)},
		MenuItem{ID: idTUN, Label: "虚拟网卡", Enabled: true, Visible: true, Type: "standard", ToggleType: "checkmark", Toggle: boolInt(state.TUN)},
		MenuItem{ID: idLAN, Label: "允许局域网", Enabled: true, Visible: true, Type: "standard", ToggleType: "checkmark", Toggle: boolInt(state.AllowLAN)},
		MenuItem{ID: idSep4, Type: "separator", Visible: true, Enabled: false},
		MenuItem{ID: idAutostart, Label: "自启动", Enabled: true, Visible: true, Type: "standard", ToggleType: "checkmark", Toggle: boolInt(state.Autostart)},
		MenuItem{ID: idCopyEnv, Label: "复制环境变量", Enabled: true, Visible: true, Type: "standard"},
		MenuItem{ID: idSep5, Type: "separator", Visible: true, Enabled: false},
		MenuItem{ID: idQuit, Label: "退出", Enabled: true, Visible: true, Type: "standard"},
	)
	return items
}

func shortBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f TB", v/1024)
}

func boolInt(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func (m *menuService) action(id int32) (string, map[string]any, bool) {
	state, connected := m.current()
	if !connected {
		if id == idQuit {
			return ipc.CmdQuitTray, nil, true
		}
		return "", nil, false
	}
	switch {
	case id == idShow:
		return ipc.CmdShow, nil, true
	case id == idToggle:
		return ipc.CmdToggleCore, nil, true
	case id == idRestart:
		return ipc.CmdRestart, nil, true
	case id == idSystemProxy:
		// If the core is paused the preference may still be on, but the
		// desktop proxy is off; clicking should bring it back up.
		return ipc.CmdSetSystemProxy, map[string]any{"enabled": !state.SystemProxy}, true
	case id == idTUN:
		return ipc.CmdSetTUN, map[string]any{"enabled": !state.TUN}, true
	case id == idLAN:
		return ipc.CmdSetLAN, map[string]any{"enabled": !state.AllowLAN}, true
	case id == idModeRule:
		return ipc.CmdSetMode, map[string]any{"mode": "rule"}, true
	case id == idModeGlobal:
		return ipc.CmdSetMode, map[string]any{"mode": "global"}, true
	case id == idModeDirect:
		return ipc.CmdSetMode, map[string]any{"mode": "direct"}, true
	case id == idUpdate:
		return ipc.CmdUpdateProfile, map[string]any{"id": state.ProfileID}, true
	case id == idRefresh:
		return ipc.CmdRefresh, nil, true
	case id == idSettings:
		return ipc.CmdPage, map[string]any{"page": "settings"}, true
	case id == idAutostart:
		return ipc.CmdSetAutostart, map[string]any{"enabled": !state.Autostart}, true
	case id == idCopyEnv:
		return ipc.CmdCopyEnv, nil, true
	case id == idQuit:
		return ipc.CmdQuit, nil, true
	case id >= idProfileBase && id < idProfileBase+100:
		idx := int(id - idProfileBase)
		if idx < len(state.Profiles) {
			return ipc.CmdSelectProfile, map[string]any{"id": state.Profiles[idx].ID}, true
		}
	case id >= idNodeBase && id < idNodeBase+100:
		idx := int(id - idNodeBase)
		if state.ProxyGroup != "" && idx < len(state.ProxyNodes) {
			return ipc.CmdSelectProxy, map[string]any{"group": state.ProxyGroup, "name": state.ProxyNodes[idx]}, true
		}
	}
	return "", nil, false
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max || max <= 1 {
		return s
	}
	return string(r[:max-1]) + "…"
}

// dbusmenuIntrospect is the introspection description of the menu object.
var dbusmenuIntrospect = dbusIntrospectInterface{
	Name: "com.canonical.dbusmenu",
	Methods: []dbusIntrospectMethod{
		{Name: "GetLayout", Args: []dbusIntrospectArg{
			{Name: "parentID", Type: "i", Direction: "in"},
			{Name: "recursionDepth", Type: "i", Direction: "in"},
			{Name: "propertyNames", Type: "as", Direction: "in"},
			{Name: "revision", Type: "u", Direction: "out"},
			{Name: "layout", Type: "(ia{sv}av)", Direction: "out"},
		}},
		{Name: "GetGroupProperties", Args: []dbusIntrospectArg{
			{Name: "ids", Type: "ai", Direction: "in"},
			{Name: "propertyNames", Type: "as", Direction: "in"},
			{Name: "properties", Type: "a(ia{sv})", Direction: "out"},
		}},
		{Name: "GetProperty", Args: []dbusIntrospectArg{
			{Name: "id", Type: "i", Direction: "in"},
			{Name: "name", Type: "s", Direction: "in"},
			{Name: "value", Type: "v", Direction: "out"},
		}},
		{Name: "Event", Args: []dbusIntrospectArg{
			{Name: "id", Type: "i", Direction: "in"},
			{Name: "eventId", Type: "s", Direction: "in"},
			{Name: "data", Type: "v", Direction: "in"},
			{Name: "timestamp", Type: "u", Direction: "in"},
		}},
		{Name: "EventGroup", Args: []dbusIntrospectArg{
			{Name: "events", Type: "a(isvu)", Direction: "in"},
		}},
		{Name: "AboutToShow", Args: []dbusIntrospectArg{
			{Name: "id", Type: "i", Direction: "in"},
			{Name: "needUpdate", Type: "b", Direction: "out"},
		}},
		{Name: "AboutToShowGroup", Args: []dbusIntrospectArg{
			{Name: "ids", Type: "ai", Direction: "in"},
			{Name: "updatesNeeded", Type: "ai", Direction: "out"},
			{Name: "idErrors", Type: "ai", Direction: "out"},
		}},
	},
	Properties: []dbusIntrospectProperty{
		{Name: "Version", Type: "u", Access: "read"},
		{Name: "TextDirection", Type: "s", Access: "read"},
		{Name: "Status", Type: "s", Access: "read"},
		{Name: "IconThemePath", Type: "as", Access: "read"},
	},
	Signals: []dbusIntrospectSignal{
		{Name: "LayoutUpdated", Args: []dbusIntrospectArg{
			{Name: "revision", Type: "u", Direction: "out"},
			{Name: "parent", Type: "i", Direction: "out"},
		}},
	},
}
