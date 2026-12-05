package tray

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/godbus/dbus/v5"
)

func TestMenuLayoutAndActions(t *testing.T) {
	state := ipc.State{
		AppRunning:      true,
		CoreState:       "running",
		Mode:            "rule",
		ProfileID:       "p2",
		ProfileName:     "机场",
		CurrentGroup:    "节点选择",
		CurrentNode:     "香港",
		ProxyGroup:      "节点选择",
		ProxyNodes:      []string{"香港", "日本"},
		SystemProxy:     true,
		SystemProxyPref: true,
		TUN:             false,
		AllowLAN:        true,
		Profiles: []ipc.ProfileLite{
			{ID: "p1", Name: "本地直连", Current: false},
			{ID: "p2", Name: "机场", Kind: "remote", Current: true},
		},
	}
	m := &menuService{state: state, connected: true}
	items := m.buildLocked()
	if len(items) == 0 {
		t.Fatal("empty menu")
	}
	if items[0].ID != idShow || items[0].Label != "打开主界面" {
		t.Fatalf("unexpected first item: %+v", items[0])
	}
	if items[1].ID != idToggle || items[1].Label != "停止内核" || items[1].ToggleType != "" {
		t.Fatalf("unexpected toggle item when running: %+v", items[1])
	}
	stoppedMenu := (&menuService{state: ipc.State{CoreState: "stopped"}, connected: true}).buildLocked()
	if stoppedMenu[1].Label != "启动内核" || stoppedMenu[1].ToggleType != "" {
		t.Fatalf("unexpected toggle item when stopped: %+v", stoppedMenu[1])
	}
	cmd, args, ok := m.action(idSystemProxy)
	if !ok || cmd != ipc.CmdSetSystemProxy || args["enabled"] != false {
		t.Fatalf("proxy action = %q %#v %v", cmd, args, ok)
	}
	cmd, args, ok = m.action(idProfileBase + 1)
	if !ok || cmd != ipc.CmdSelectProfile || args["id"] != "p2" {
		t.Fatalf("profile action = %q %#v %v", cmd, args, ok)
	}
	cmd, args, ok = m.action(idNodeBase + 1)
	if !ok || cmd != ipc.CmdSelectProxy || args["group"] != "节点选择" || args["name"] != "日本" {
		t.Fatalf("node action = %q %#v %v", cmd, args, ok)
	}
	cmd, _, ok = m.action(idRestart)
	if !ok || cmd != ipc.CmdRestart {
		t.Fatalf("restart action = %q %v", cmd, ok)
	}
	cmd, _, ok = m.action(idLAN)
	if !ok || cmd != ipc.CmdSetLAN {
		t.Fatalf("lan action = %q %v", cmd, ok)
	}
	if _, _, ok := m.action(idSep1); ok {
		t.Fatal("separator should not have an action")
	}
	hasModeSub, hasNodeSub, hasProfileSub, hasUpdate, hasSettings := false, false, false, false, false
	for _, it := range items {
		if it.ID == idMode && len(it.Children) == 3 {
			hasModeSub = true
		}
		if it.ID == idNode && len(it.Children) == 2 {
			hasNodeSub = true
		}
		if it.ID == idProfile && len(it.Children) == 2 {
			hasProfileSub = true
		}
		if it.ID == idUpdate {
			hasUpdate = true
		}
		if it.ID == idSettings {
			hasSettings = true
		}
	}
	if !hasModeSub || !hasNodeSub || !hasProfileSub || !hasUpdate || hasSettings {
		t.Fatalf("menu checks: mode=%v node=%v profile=%v update=%v settings=%v", hasModeSub, hasNodeSub, hasProfileSub, hasUpdate, hasSettings)
	}
}

func TestMenuDisconnected(t *testing.T) {
	m := &menuService{connected: false}
	items := m.buildLocked()
	if len(items) != 3 || items[0].Label != "Kitten Meta 未运行" {
		t.Fatalf("unexpected disconnected menu: %+v", items)
	}
	if _, _, ok := m.action(idToggle); ok {
		t.Fatal("toggle must be disabled while disconnected")
	}
}

func TestBuildPixmaps(t *testing.T) {
	pix := BuildPixmaps("running")
	if len(pix) != 3 {
		t.Fatalf("pixmaps = %d", len(pix))
	}
	for _, p := range pix {
		if int(p.Width)*int(p.Height)*4 != len(p.Data) {
			t.Fatalf("bad pixmap %dx%d len=%d", p.Width, p.Height, len(p.Data))
		}
	}
}

func TestEventGroupClicks(t *testing.T) {
	clicked := make(chan int32, 2)
	m := &menuService{connected: true, onAction: func(id int32) { clicked <- id }}
	if err := m.EventGroup([]menuEvent{
		{ID: idQuit, EventID: "clicked"},
		{ID: idCopyEnv, EventID: "clicked"},
	}); err != nil {
		t.Fatal(err)
	}
	got := map[int32]bool{}
	for i := 0; i < 2; i++ {
		select {
		case id := <-clicked:
			got[id] = true
		case <-time.After(time.Second):
			t.Fatal("click not delivered")
		}
	}
	if !got[idQuit] || !got[idCopyEnv] {
		t.Fatalf("clicked = %#v", got)
	}
}

func TestMenuStateEqualIgnoresLiveSpeeds(t *testing.T) {
	a := ipc.State{CoreState: "running", Mode: "rule", SystemProxyPref: true, SpeedUp: 1, SpeedDown: 2}
	b := a
	b.SpeedUp, b.SpeedDown, b.Connections, b.Memory = 99, 100, 7, 123
	b.UpdatedAt++
	if !menuStateEqual(a, b) {
		t.Fatal("speed-only changes must not rebuild the menu")
	}
	b.Mode = "global"
	if menuStateEqual(a, b) {
		t.Fatal("mode change must rebuild the menu")
	}
}

func TestMenuNotificationPolicy(t *testing.T) {
	routine := []string{
		ipc.CmdToggleCore,
		ipc.CmdSetSystemProxy,
		ipc.CmdSetTUN,
		ipc.CmdSetLAN,
		ipc.CmdSelectProfile,
		ipc.CmdUpdateProfile,
		ipc.CmdSetAutostart,
	}
	for _, cmd := range routine {
		if _, _, ok := menuNotification(cmd, nil); ok {
			t.Errorf("%s must not send a notification", cmd)
		}
	}
	if title, _, ok := menuNotification(ipc.CmdCopyEnv, nil); !ok || title == "" {
		t.Error("copy-env should confirm completion")
	}
	title, body, ok := menuNotification(ipc.CmdToggleCore, errors.New("boom"))
	if !ok || title == "" || body != "boom" {
		t.Errorf("failure notification = %q %q %v", title, body, ok)
	}
}

func makeTestCallMsg(t *testing.T, serial uint32, path dbus.ObjectPath) *dbus.Message {
	t.Helper()
	m := &dbus.Message{
		Type: dbus.TypeMethodCall,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldPath:      dbus.MakeVariant(path),
			dbus.FieldInterface: dbus.MakeVariant("com.canonical.dbusmenu"),
			dbus.FieldMember:    dbus.MakeVariant("GetGroupProperties"),
		},
	}
	var buf bytes.Buffer
	if err := m.EncodeTo(&buf, binary.LittleEndian); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	binary.LittleEndian.PutUint32(raw[8:12], serial)
	decoded, err := dbus.DecodeMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestMenuSerializerOrdersMenuCalls(t *testing.T) {
	ms := newMenuSerializer()
	m1 := makeTestCallMsg(t, 14, menuPath)
	m2 := makeTestCallMsg(t, 15, menuPath)
	ms.in(m1)

	secondEntered := make(chan struct{})
	go func() {
		ms.in(m2)
		close(secondEntered)
	}()

	select {
	case <-secondEntered:
		t.Fatal("second /MenuBar call should wait until first replies")
	case <-time.After(30 * time.Millisecond):
	}

	reply1 := &dbus.Message{
		Type: dbus.TypeMethodReply,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldReplySerial: dbus.MakeVariant(uint32(14)),
		},
	}
	ms.out(reply1)

	select {
	case <-secondEntered:
	case <-time.After(time.Second):
		t.Fatal("second /MenuBar call did not unblock after first reply")
	}
}
