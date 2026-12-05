package tui

import (
	"context"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/controller"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
)

// Backend is the subset of controller operations the TUI needs. The daemon
// implements it in-process; the TUI process uses controller.Remote.
type Backend interface {
	Events() <-chan controller.Event
	Snapshot() controller.Snapshot
	Settings() config.Settings
	Metrics() controller.Metrics
	History() []controller.Sample
	Logs() []controller.LogEntry
	Connections() []mihomo.Connection
	Rules() []mihomo.Rule
	Proxies() controller.ProxiesView
	Profiles() []controller.ProfileSummary
	ProfileContent(id string) (string, error)

	Start(ctx context.Context) error
	Stop(ctx context.Context)
	Toggle(ctx context.Context) error
	Restart(ctx context.Context) error
	SetMode(mode string) error
	SetSystemProxy(enabled bool) error
	SetTUN(enabled bool) error
	SetTUNStack(stack string) error
	SetAllowLAN(enabled bool) error
	SetIPv6(enabled bool) error
	SetAutostart(enabled bool, execPath string) error
	SetAutoStartCore(enabled bool) error
	SetStopCoreOnQuit(enabled bool) error
	SetAutoUpdateProfiles(enabled bool) error
	SetShowTray(enabled bool) error
	SetSilentStart(enabled bool) error
	SetUpdateInterval(hours int) error
	SetPorts(mixed, api int) error
	SetTestURL(url string) error
	SetLogLevel(level string) error
	SetCorePath(path string) error
	SetProfileAutoUpdate(id string, enabled bool) error

	AddRemoteProfile(url, name string) (config.Profile, error)
	AddLocalProfile(path, name string) (config.Profile, error)
	AddManualProfile(name, text string) (config.Profile, error)
	UpdateProfile(id string) (config.Profile, error)
	UpdateAllProfiles() (int, error)
	DeleteProfile(id string) error
	SelectProfile(id string) error
	SaveProfileContent(id, text string) error
	RenameProfile(id, name string) error
	MoveProfile(id string, delta int) error
	ExportProfile(id, destination string) error

	TestProxy(name string) (int, error)
	TestGroup(group string) (map[string]int, error)
	SelectProxy(group, name string) error
	CloseConnection(id string) error
	CloseAllConnections() error
	ExportLogs(path string) error
	ClearLogs()

	CheckCoreUpdate(ctx context.Context) (core.Release, error)
	InstallCore(ctx context.Context, rel core.Release) (string, error)
	GrantTUN(ctx context.Context) error
	OpenDataDir() error

	RefreshProxies()
	RefreshConnections()
	RefreshRules()

	SetLastPage(page string) error
	SetCompact(enabled bool) error
	SetPage(page string) error
	ShutdownDaemon(ctx context.Context) error
}
