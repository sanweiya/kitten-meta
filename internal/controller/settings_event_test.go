package controller

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/paths"
	"github.com/sanweiya/kitten-meta/internal/system"
)

func newSettingsTestController(t *testing.T) *Controller {
	t.Helper()
	dir := t.TempDir()
	p := paths.Paths{
		Data:       dir,
		Profiles:   filepath.Join(dir, "profiles"),
		Settings:   filepath.Join(dir, "settings.json"),
		ProfileIdx: filepath.Join(dir, "profiles.json"),
		State:      dir,
	}
	st, err := config.LoadSettings(p.Settings)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := config.LoadProfiles(p.ProfileIdx, p.Profiles)
	if err != nil {
		t.Fatal(err)
	}
	return &Controller{
		paths:       p,
		settings:    st,
		profiles:    profiles,
		core:        core.New(p, st),
		systemProxy: system.NewEnvSystemProxy(p),
		state:       StateStopped,
		events:      make(chan Event, 64),
	}
}

// waitSettings waits for an EventSettings whose data satisfies pred. This
// catches settings that are persisted but never pushed to the TUI/tray.
func waitSettings(t *testing.T, c *Controller, pred func(config.Settings) bool) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-c.events:
			if ev.Type != EventSettings {
				continue
			}
			st, ok := ev.Data.(config.Settings)
			if !ok {
				t.Fatalf("settings event has %T", ev.Data)
			}
			if pred(st) {
				return
			}
		case <-deadline:
			t.Fatal("no matching EventSettings was emitted")
		}
	}
}

func TestEverySettingsActionPublishesChange(t *testing.T) {
	c := newSettingsTestController(t)

	cases := []struct {
		name  string
		apply func() error
		match func(config.Settings) bool
	}{
		{"silent-start", func() error { return c.SetSilentStart(true) }, func(s config.Settings) bool { return s.SilentStart }},
		{"auto-start-core", func() error { return c.SetAutoStartCore(true) }, func(s config.Settings) bool { return s.AutoStartCore }},
		{"stop-on-quit", func() error { return c.SetStopCoreOnQuit(false) }, func(s config.Settings) bool { return !s.StopCoreOnQuit }},
		{"show-tray", func() error { return c.SetShowTray(false) }, func(s config.Settings) bool { return !s.ShowTray }},
		{"auto-update", func() error { return c.SetAutoUpdateProfiles(false) }, func(s config.Settings) bool { return !s.AutoUpdateProfiles }},
		{"update-interval", func() error { return c.SetUpdateInterval(12) }, func(s config.Settings) bool { return s.UpdateIntervalHours == 12 }},
		{"test-url", func() error { return c.SetTestURL("https://example.com/204") }, func(s config.Settings) bool { return s.TestURL == "https://example.com/204" }},
		{"log-level", func() error { return c.SetLogLevel("debug") }, func(s config.Settings) bool { return s.LogLevel == "debug" }},
		{"ports", func() error { return c.SetPorts(7901, 19099) }, func(s config.Settings) bool { return s.MixedPort == 7901 && s.APIPort == 19099 }},
		{"tun-stack", func() error { return c.SetTUNStack("gvisor") }, func(s config.Settings) bool { return s.TUNStack == "gvisor" }},
		{"compact", func() error { return c.SetCompact(true) }, func(s config.Settings) bool { return s.Compact }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.apply(); err != nil {
				t.Fatal(err)
			}
			waitSettings(t, c, tc.match)
		})
	}
}

func TestAutostartPublishesChange(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := newSettingsTestController(t)
	if err := c.SetAutostart(true, "/bin/true"); err != nil {
		t.Fatal(err)
	}
	waitSettings(t, c, func(s config.Settings) bool { return s.AutoStart })
}

func TestProfileAutoUpdatePublishesProfiles(t *testing.T) {
	c := newSettingsTestController(t)
	list := c.Profiles()
	if len(list) == 0 {
		t.Fatal("no sample profile")
	}
	if err := c.SetProfileAutoUpdate(list[0].ID, false); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-c.events:
		if ev.Type != EventProfiles {
			t.Fatalf("event type = %s", ev.Type)
		}
		updated, ok := ev.Data.([]ProfileSummary)
		if !ok || len(updated) == 0 || updated[0].AutoUpdate {
			t.Fatalf("profiles event = %#v", ev.Data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no profiles event")
	}
}
