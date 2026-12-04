package tray

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/cx/kitten-meta/internal/ipc"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const sniPath = dbus.ObjectPath("/StatusNotifierItem")

type dbusIntrospectNode = introspect.Node
type dbusIntrospectInterface = introspect.Interface
type dbusIntrospectMethod = introspect.Method
type dbusIntrospectArg = introspect.Arg
type dbusIntrospectProperty = introspect.Property
type dbusIntrospectSignal = introspect.Signal

func newIntrospectable(node *introspect.Node) introspect.Introspectable {
	return introspect.NewIntrospectable(node)
}

// ToolTip is the StatusNotifierItem tooltip tuple.
type ToolTip struct {
	IconName   string
	IconPixmap []IconPixmap
	Title      string
	Subtitle   string
}

// SNI is a StatusNotifierItem plus its dbusmenu.
type SNI struct {
	conn          *dbus.Conn
	service       string
	props         *prop.Properties
	menu          *menuService
	onShow        func()
	onToggle      func()
	onMenu        func(id int32)
	mu            sync.Mutex
	closed        bool
	lastIconState string
	lastStatus    string
	lastTitle     string
	lastTooltip   string
	pix           []IconPixmap
}

// NewSNI connects to the session bus and registers a tray icon.
func NewSNI(onShow, onToggle func(), onMenu func(id int32)) (*SNI, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("无法连接会话 D-Bus：%w", err)
	}
	service := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(service, dbus.NameFlagDoNotQueue)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("请求托盘总线名称失败：%w", err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		return nil, errors.New("托盘图标已存在")
	}
	s := &SNI{conn: conn, service: service, onShow: onShow, onToggle: onToggle, onMenu: onMenu}
	EnsureIcon()
	menu, err := newMenuService(conn, func(id int32) {
		if s.onMenu != nil {
			s.onMenu(id)
		}
	})
	if err != nil {
		s.Close()
		return nil, err
	}
	s.menu = menu
	props, err := prop.Export(conn, sniPath, prop.Map{
		"org.kde.StatusNotifierItem": {
			"Category":            {Value: "ApplicationStatus", Emit: prop.EmitConst},
			"Id":                  {Value: "kitten-meta", Emit: prop.EmitConst},
			"Title":               {Value: "Kitten Meta", Emit: prop.EmitTrue},
			"Status":              {Value: "Passive", Emit: prop.EmitTrue},
			"IconName":            {Value: "kitten-meta", Emit: prop.EmitTrue},
			"IconPixmap":          {Value: BuildPixmaps("stopped"), Emit: prop.EmitTrue},
			"OverlayIconName":     {Value: "", Emit: prop.EmitTrue},
			"OverlayIconPixmap":   {Value: []IconPixmap{}, Emit: prop.EmitTrue},
			"AttentionIconName":   {Value: "", Emit: prop.EmitTrue},
			"AttentionIconPixmap": {Value: []IconPixmap{}, Emit: prop.EmitTrue},
			"AttentionMovieName":  {Value: "", Emit: prop.EmitTrue},
			"ToolTip":             {Value: toolTip(), Emit: prop.EmitTrue},
			"ItemIsMenu":          {Value: false, Emit: prop.EmitConst},
			"Menu":                {Value: menuPath, Emit: prop.EmitConst},
			"WindowId":            {Value: int32(0), Emit: prop.EmitConst},
		},
	})
	if err != nil {
		s.Close()
		return nil, err
	}
	s.props = props
	if err := conn.Export(s, sniPath, "org.kde.StatusNotifierItem"); err != nil {
		s.Close()
		return nil, err
	}
	node := &introspect.Node{
		Name: string(sniPath),
		Interfaces: []introspect.Interface{
			prop.IntrospectData,
			sniIntrospect,
			introspect.IntrospectData,
		},
	}
	if err := conn.Export(introspect.NewIntrospectable(node), sniPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		s.Close()
		return nil, err
	}
	if err := registerItem(conn, service); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func registerItem(conn *dbus.Conn, service string) error {
	watcher := conn.Object("org.kde.StatusNotifierWatcher", dbus.ObjectPath("/StatusNotifierWatcher"))
	if watcher == nil {
		return errors.New("未找到 StatusNotifierWatcher")
	}
	var last error
	for _, arg := range []string{service, string(sniPath), conn.Names()[0]} {
		if arg == "" {
			continue
		}
		call := watcher.Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, arg)
		if call.Err == nil {
			return nil
		}
		last = call.Err
	}
	return fmt.Errorf("注册托盘图标失败：%w", last)
}

// Update refreshes icon, tooltip and menu.
func (s *SNI) Update(state ipc.State, connected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	// Cinnamon (and several other hosts) hide Passive items entirely. Keep the
	// icon visible at all times, and reserve NeedsAttention for real errors.
	status := "Active"
	if connected && state.CoreState == "error" {
		status = "NeedsAttention"
	}
	title := "Kitten Meta"
	subtitle := "未连接"
	if connected {
		switch state.CoreState {
		case "running":
			subtitle = fmt.Sprintf("%s · %s · ↓ %s/s ↑ %s/s", state.ProfileName, modeCN(state.Mode), shortBytes(state.SpeedDown), shortBytes(state.SpeedUp))
		case "starting":
			subtitle = "内核正在启动"
		case "stopping":
			subtitle = "内核正在停止"
		case "error":
			subtitle = "运行异常：" + firstLine(state.Error)
		default:
			subtitle = "内核未运行"
		}
	}
	pix := s.pix
	if state.CoreState != s.lastIconState || len(pix) == 0 {
		pix = BuildPixmaps(state.CoreState)
		s.pix = pix
		s.lastIconState = state.CoreState
		s.props.SetMust("org.kde.StatusNotifierItem", "IconPixmap", pix)
		_ = s.conn.Emit(sniPath, "org.kde.StatusNotifierItem.NewIcon")
	}
	if status != s.lastStatus {
		s.props.SetMust("org.kde.StatusNotifierItem", "Status", status)
		s.lastStatus = status
		_ = s.conn.Emit(sniPath, "org.kde.StatusNotifierItem.NewStatus", status)
	}
	if title != s.lastTitle {
		s.props.SetMust("org.kde.StatusNotifierItem", "Title", title)
		s.lastTitle = title
		_ = s.conn.Emit(sniPath, "org.kde.StatusNotifierItem.NewTitle")
	}
	tipKey := title + "\x00" + subtitle + "\x00" + state.CoreState
	if tipKey != s.lastTooltip {
		s.props.SetMust("org.kde.StatusNotifierItem", "ToolTip", ToolTip{
			IconName: "kitten-meta", IconPixmap: pix, Title: title, Subtitle: subtitle,
		})
		_ = s.conn.Emit(sniPath, "org.kde.StatusNotifierItem.NewToolTip")
		s.lastTooltip = tipKey
	}
	s.menu.SetState(state, connected)
}

func toolTip() ToolTip {
	return ToolTip{IconName: "kitten-meta", IconPixmap: BuildPixmaps("stopped"), Title: "Kitten Meta", Subtitle: "未连接"}
}

func modeCN(mode string) string {
	switch mode {
	case "global":
		return "全局"
	case "direct":
		return "直连"
	default:
		return "规则"
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// Close unregisters the item.
func (s *SNI) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.conn != nil {
		_, _ = s.conn.ReleaseName(s.service)
		_ = s.conn.Close()
	}
}

// Activate handles a primary click.
func (s *SNI) Activate(x, y int32) *dbus.Error {
	if s.onShow != nil {
		go s.onShow()
	}
	return nil
}

// SecondaryActivate handles a middle click.
func (s *SNI) SecondaryActivate(x, y int32) *dbus.Error {
	if s.onToggle != nil {
		go s.onToggle()
	}
	return nil
}

// ContextMenu is a no-op: the host renders the exported dbusmenu.
func (s *SNI) ContextMenu(x, y int32) *dbus.Error { return nil }

// Scroll is a no-op.
func (s *SNI) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// ProvideXdgActivationToken is part of newer SNI drafts.
func (s *SNI) ProvideXdgActivationToken(token string) *dbus.Error { return nil }

// Action maps a menu id to a controller command.
func (s *SNI) Action(id int32) (string, map[string]any, bool) {
	return s.menu.action(id)
}

var sniIntrospect = introspect.Interface{
	Name: "org.kde.StatusNotifierItem",
	Methods: []introspect.Method{
		{Name: "Activate", Args: []introspect.Arg{
			{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"},
		}},
		{Name: "SecondaryActivate", Args: []introspect.Arg{
			{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"},
		}},
		{Name: "ContextMenu", Args: []introspect.Arg{
			{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"},
		}},
		{Name: "Scroll", Args: []introspect.Arg{
			{Name: "delta", Type: "i", Direction: "in"}, {Name: "orientation", Type: "s", Direction: "in"},
		}},
		{Name: "ProvideXdgActivationToken", Args: []introspect.Arg{
			{Name: "token", Type: "s", Direction: "in"},
		}},
	},
	Properties: []introspect.Property{
		{Name: "Category", Type: "s", Access: "read"},
		{Name: "Id", Type: "s", Access: "read"},
		{Name: "Title", Type: "s", Access: "read"},
		{Name: "Status", Type: "s", Access: "read"},
		{Name: "WindowId", Type: "i", Access: "read"},
		{Name: "IconName", Type: "s", Access: "read"},
		{Name: "IconPixmap", Type: "a(iiay)", Access: "read"},
		{Name: "OverlayIconName", Type: "s", Access: "read"},
		{Name: "OverlayIconPixmap", Type: "a(iiay)", Access: "read"},
		{Name: "AttentionIconName", Type: "s", Access: "read"},
		{Name: "AttentionIconPixmap", Type: "a(iiay)", Access: "read"},
		{Name: "AttentionMovieName", Type: "s", Access: "read"},
		{Name: "ToolTip", Type: "(sa(iiay)ss)", Access: "read"},
		{Name: "ItemIsMenu", Type: "b", Access: "read"},
		{Name: "Menu", Type: "o", Access: "read"},
	},
	Signals: []introspect.Signal{
		{Name: "NewTitle"}, {Name: "NewIcon"}, {Name: "NewAttentionIcon"},
		{Name: "NewOverlayIcon"}, {Name: "NewToolTip"}, {Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s", Direction: "out"}}},
	},
}
