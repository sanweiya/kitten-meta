package tray

import (
	"errors"
	"testing"
	"time"

	"github.com/cx/kitten-meta/internal/ipc"
)

func TestMenuLayoutAndActions(t *testing.T) {
	state := ipc.State{
		AppRunning:      true,
		CoreState:       "running",
		Mode:            "rule",
		ProfileID:       "p1",
		ProfileName:     "本地直连",
		SystemProxy:     true,
		SystemProxyPref: true,
		TUN:             false,
		AllowLAN:        true,
		Profiles: []ipc.ProfileLite{
			{ID: "p1", Name: "本地直连", Current: true},
			{ID: "p2", Name: "机场", Kind: "remote"},
		},
	}
	m := &menuService{state: state, connected: true}
	items := m.buildLocked()
	if len(items) == 0 {
		t.Fatal("empty menu")
	}
	if items[0].ID != idShow || items[0].Label != "显示" || items[1].Label != "暂停" {
		t.Fatalf("unexpected items: %+v", items)
	}
	cmd, args, ok := m.action(idSystemProxy)
	if !ok || cmd != ipc.CmdSetSystemProxy || args["enabled"] != false {
		t.Fatalf("proxy action = %q %#v %v", cmd, args, ok)
	}
	cmd, args, ok = m.action(idProfileBase + 1)
	if !ok || cmd != ipc.CmdSelectProfile || args["id"] != "p2" {
		t.Fatalf("profile action = %q %#v %v", cmd, args, ok)
	}
	if _, _, ok := m.action(idSep1); ok {
		t.Fatal("separator should not have an action")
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
