package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
)

// Remote is a TUI-side proxy for the long-lived daemon. It implements the same
// operations the TUI needs while the core, tray and state live in another
// process.
type Remote struct {
	client *ipc.RPCClient
	events chan Event
	once   sync.Once
}

// NewRemote connects to a running daemon and verifies it is responsive.
func NewRemote(socket string) (*Remote, error) {
	r := &Remote{events: make(chan Event, 1024)}
	client, err := ipc.DialRPC(socket, r.onIPCEvent, func() {
		r.push(Event{Type: "daemon-gone"})
	})
	if err != nil {
		return nil, err
	}
	r.client = client
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := r.call(ctx, "ping", nil, nil); err != nil {
		client.Close()
		return nil, err
	}
	return r, nil
}

// Close closes the daemon connection without shutting the daemon down.
func (r *Remote) Close() {
	r.once.Do(func() {
		if r.client != nil {
			r.client.Close()
		}
	})
}

// Events returns the decoded controller event stream.
func (r *Remote) Events() <-chan Event { return r.events }

func (r *Remote) push(ev Event) {
	select {
	case r.events <- ev:
	default:
	}
}

func (r *Remote) onIPCEvent(ev ipc.Event) {
	decoded, ok := decodeRemoteEvent(ev)
	if ok {
		r.push(decoded)
	}
}

func decodeRemoteEvent(ev ipc.Event) (Event, bool) {
	et := EventType(ev.Type)
	var data any
	switch ev.Type {
	case "state":
		var v Snapshot
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "metrics", "traffic":
		var v Metrics
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "connections":
		var v []mihomo.Connection
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "proxies":
		var v ProxiesView
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "rules":
		var v []mihomo.Rule
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "profiles":
		var v []ProfileSummary
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "settings":
		var v config.Settings
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "toast":
		var v Toast
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "core-progress":
		var v CoreProgress
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "log":
		var v LogEntry
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "node":
		var v map[string]string
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "mode", "navigate":
		var v string
		if json.Unmarshal(ev.Data, &v) != nil {
			return Event{}, false
		}
		data = v
	case "logs-cleared", "connections-cleared", "daemon-shutdown":
		data = nil
	default:
		var v any
		_ = json.Unmarshal(ev.Data, &v)
		data = v
	}
	return Event{Type: et, Data: data}, true
}

func (r *Remote) call(ctx context.Context, method string, args map[string]any, out any) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
	}
	if r.client == nil {
		return fmt.Errorf("后台服务未连接")
	}
	return r.client.Call(ctx, method, args, out)
}

func remoteCtx(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), timeout)
}

func (r *Remote) callLong(method string, args map[string]any, out any, timeout time.Duration) error {
	ctx, cancel := remoteCtx(timeout)
	defer cancel()
	return r.call(ctx, method, args, out)
}

// Snapshot returns the daemon's current state.
func (r *Remote) Snapshot() Snapshot {
	ctx, cancel := remoteCtx(5 * time.Second)
	defer cancel()
	var out Snapshot
	if err := r.call(ctx, "snapshot", nil, &out); err != nil {
		return Snapshot{State: StateError, Error: err.Error()}
	}
	return out
}

// Settings returns persisted settings.
func (r *Remote) Settings() config.Settings {
	ctx, cancel := remoteCtx(5 * time.Second)
	defer cancel()
	var out config.Settings
	if err := r.call(ctx, "settings", nil, &out); err != nil {
		return config.Defaults()
	}
	return out
}

// Metrics returns live counters.
func (r *Remote) Metrics() Metrics {
	ctx, cancel := remoteCtx(5 * time.Second)
	defer cancel()
	var out Metrics
	_ = r.call(ctx, "metrics", nil, &out)
	return out
}

// History returns traffic samples.
func (r *Remote) History() []Sample {
	ctx, cancel := remoteCtx(5 * time.Second)
	defer cancel()
	var out []Sample
	_ = r.call(ctx, "history", nil, &out)
	return out
}

// Logs returns the daemon log ring.
func (r *Remote) Logs() []LogEntry {
	ctx, cancel := remoteCtx(5 * time.Second)
	defer cancel()
	var out []LogEntry
	_ = r.call(ctx, "logs", nil, &out)
	return out
}

// Connections returns the live connection list.
func (r *Remote) Connections() []mihomo.Connection {
	ctx, cancel := remoteCtx(5 * time.Second)
	defer cancel()
	var out []mihomo.Connection
	_ = r.call(ctx, "connections", nil, &out)
	return out
}

// Rules returns the active rule list.
func (r *Remote) Rules() []mihomo.Rule {
	ctx, cancel := remoteCtx(8 * time.Second)
	defer cancel()
	var out []mihomo.Rule
	_ = r.call(ctx, "rules", nil, &out)
	return out
}

// Proxies returns the proxy table.
func (r *Remote) Proxies() ProxiesView {
	ctx, cancel := remoteCtx(8 * time.Second)
	defer cancel()
	var out ProxiesView
	_ = r.call(ctx, "proxies", nil, &out)
	return out
}

// Profiles returns stored profiles with stats.
func (r *Remote) Profiles() []ProfileSummary {
	ctx, cancel := remoteCtx(8 * time.Second)
	defer cancel()
	var out []ProfileSummary
	_ = r.call(ctx, "profiles", nil, &out)
	return out
}

// ProfileContent returns a profile's YAML.
func (r *Remote) ProfileContent(id string) (string, error) {
	ctx, cancel := remoteCtx(8 * time.Second)
	defer cancel()
	var out string
	err := r.call(ctx, "profile-content", map[string]any{"id": id}, &out)
	return out, err
}

// Start starts the core.
func (r *Remote) Start(ctx context.Context) error { return r.call(ctx, "start", nil, nil) }

// Stop stops the core.
func (r *Remote) Stop(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_ = r.call(ctx, "stop", nil, nil)
}

// Toggle starts or stops the core.
func (r *Remote) Toggle(ctx context.Context) error { return r.call(ctx, "toggle", nil, nil) }

// Restart restarts the core.
func (r *Remote) Restart(ctx context.Context) error { return r.call(ctx, "restart", nil, nil) }

// SetMode switches the proxy mode.
func (r *Remote) SetMode(mode string) error {
	return r.call(nil, "set-mode", map[string]any{"mode": mode}, nil)
}

// SetSystemProxy toggles the desktop proxy.
func (r *Remote) SetSystemProxy(enabled bool) error {
	return r.callLong("set-system-proxy", map[string]any{"enabled": enabled}, nil, 180*time.Second)
}

// SetTUN toggles TUN mode.
func (r *Remote) SetTUN(enabled bool) error {
	return r.callLong("set-tun", map[string]any{"enabled": enabled}, nil, 180*time.Second)
}

// SetTUNStack selects the TUN stack.
func (r *Remote) SetTUNStack(stack string) error {
	return r.callLong("set-tun-stack", map[string]any{"stack": stack}, nil, 180*time.Second)
}

// SetAllowLAN toggles LAN access.
func (r *Remote) SetAllowLAN(enabled bool) error {
	return r.callLong("set-lan", map[string]any{"enabled": enabled}, nil, 180*time.Second)
}

// SetIPv6 toggles IPv6.
func (r *Remote) SetIPv6(enabled bool) error {
	return r.callLong("set-ipv6", map[string]any{"enabled": enabled}, nil, 180*time.Second)
}

// SetAutostart writes/removes the autostart entry.
func (r *Remote) SetAutostart(enabled bool, execPath string) error {
	return r.call(nil, "set-autostart", map[string]any{"enabled": enabled, "exec": execPath}, nil)
}

// SetAutoStartCore toggles core auto-start.
func (r *Remote) SetAutoStartCore(enabled bool) error {
	return r.call(nil, "set-auto-start-core", map[string]any{"enabled": enabled}, nil)
}

// SetStopCoreOnQuit toggles stopping the core on daemon shutdown.
func (r *Remote) SetStopCoreOnQuit(enabled bool) error {
	return r.call(nil, "set-stop-on-quit", map[string]any{"enabled": enabled}, nil)
}

// SetAutoUpdateProfiles toggles subscription auto-update.
func (r *Remote) SetAutoUpdateProfiles(enabled bool) error {
	return r.call(nil, "set-auto-update", map[string]any{"enabled": enabled}, nil)
}

// SetShowTray toggles the tray process.
func (r *Remote) SetShowTray(enabled bool) error {
	return r.call(nil, "set-show-tray", map[string]any{"enabled": enabled}, nil)
}

// SetSilentStart toggles desktop-shortcut silent startup.
func (r *Remote) SetSilentStart(enabled bool) error {
	return r.call(nil, "set-silent-start", map[string]any{"enabled": enabled}, nil)
}

// SetUpdateInterval sets the subscription update interval.
func (r *Remote) SetUpdateInterval(hours int) error {
	return r.call(nil, "set-update-interval", map[string]any{"hours": hours}, nil)
}

// SetPorts updates mixed/controller ports.
func (r *Remote) SetPorts(mixed, api int) error {
	return r.callLong("set-ports", map[string]any{"mixed": mixed, "api": api}, nil, 180*time.Second)
}

// SetTestURL updates the latency test URL.
func (r *Remote) SetTestURL(url string) error {
	return r.call(nil, "set-test-url", map[string]any{"url": url}, nil)
}

// SetLogLevel updates the core log level.
func (r *Remote) SetLogLevel(level string) error {
	return r.callLong("set-log-level", map[string]any{"level": level}, nil, 180*time.Second)
}

// SetCorePath stores a custom mihomo path.
func (r *Remote) SetCorePath(path string) error {
	return r.callLong("set-core-path", map[string]any{"path": path}, nil, 180*time.Second)
}

// SetProfileAutoUpdate toggles one profile's auto-update flag.
func (r *Remote) SetProfileAutoUpdate(id string, enabled bool) error {
	return r.call(nil, "set-profile-auto-update", map[string]any{"id": id, "enabled": enabled}, nil)
}

// AddRemoteProfile downloads a subscription.
func (r *Remote) AddRemoteProfile(url, name string) (config.Profile, error) {
	var out config.Profile
	err := r.callLong("add-remote", map[string]any{"url": url, "name": name}, &out, 180*time.Second)
	return out, err
}

// AddLocalProfile imports a local YAML file.
func (r *Remote) AddLocalProfile(path, name string) (config.Profile, error) {
	var out config.Profile
	err := r.call(nil, "add-local", map[string]any{"path": path, "name": name}, &out)
	return out, err
}

// AddManualProfile creates a manual profile.
func (r *Remote) AddManualProfile(name, text string) (config.Profile, error) {
	var out config.Profile
	err := r.call(nil, "add-manual", map[string]any{"name": name, "text": text}, &out)
	return out, err
}

// UpdateProfile refreshes a remote subscription.
func (r *Remote) UpdateProfile(id string) (config.Profile, error) {
	var out config.Profile
	err := r.callLong("update-profile", map[string]any{"id": id}, &out, 180*time.Second)
	return out, err
}

// UpdateAllProfiles refreshes all remote subscriptions.
func (r *Remote) UpdateAllProfiles() (int, error) {
	var out int
	err := r.callLong("update-all-profiles", nil, &out, 10*time.Minute)
	return out, err
}

// DeleteProfile removes a profile.
func (r *Remote) DeleteProfile(id string) error {
	return r.callLong("delete-profile", map[string]any{"id": id}, nil, 180*time.Second)
}

// SelectProfile selects the active profile.
func (r *Remote) SelectProfile(id string) error {
	return r.callLong("select-profile", map[string]any{"id": id}, nil, 180*time.Second)
}

// SaveProfileContent replaces a profile's YAML.
func (r *Remote) SaveProfileContent(id, text string) error {
	return r.callLong("save-profile-content", map[string]any{"id": id, "text": text}, nil, 180*time.Second)
}

// RenameProfile renames a profile.
func (r *Remote) RenameProfile(id, name string) error {
	return r.call(nil, "rename-profile", map[string]any{"id": id, "name": name}, nil)
}

// MoveProfile shifts a profile up (delta < 0) or down (delta > 0).
func (r *Remote) MoveProfile(id string, delta int) error {
	return r.call(nil, "move-profile", map[string]any{"id": id, "delta": delta}, nil)
}

// ExportProfile exports a profile.
func (r *Remote) ExportProfile(id, destination string) error {
	return r.call(nil, "export-profile", map[string]any{"id": id, "path": destination}, nil)
}

// TestProxy measures one proxy.
func (r *Remote) TestProxy(name string) (int, error) {
	var out int
	err := r.call(nil, "test-proxy", map[string]any{"name": name}, &out)
	return out, err
}

// TestGroup measures a group.
func (r *Remote) TestGroup(group string) (map[string]int, error) {
	var out map[string]int
	err := r.call(nil, "test-group", map[string]any{"group": group}, &out)
	return out, err
}

// SelectProxy selects a node in a group.
func (r *Remote) SelectProxy(group, name string) error {
	return r.call(nil, "select-proxy", map[string]any{"group": group, "name": name}, nil)
}

// CloseConnection closes one connection.
func (r *Remote) CloseConnection(id string) error {
	return r.call(nil, "close-connection", map[string]any{"id": id}, nil)
}

// CloseAllConnections closes all connections.
func (r *Remote) CloseAllConnections() error {
	return r.call(nil, "close-all-connections", nil, nil)
}

// ExportLogs writes logs to a path.
func (r *Remote) ExportLogs(path string) error {
	return r.call(nil, "export-logs", map[string]any{"path": path}, nil)
}

// ClearLogs clears the daemon log ring.
func (r *Remote) ClearLogs() { _ = r.call(nil, "clear-logs", nil, nil) }

// CheckCoreUpdate checks the latest mihomo release.
func (r *Remote) CheckCoreUpdate(ctx context.Context) (core.Release, error) {
	var out core.Release
	err := r.call(ctx, "check-core-update", nil, &out)
	return out, err
}

// InstallCore installs a mihomo release.
func (r *Remote) InstallCore(ctx context.Context, rel core.Release) (string, error) {
	var out string
	err := r.call(ctx, "install-core", map[string]any{"release": rel}, &out)
	return out, err
}

// GrantTUN asks polkit for TUN capabilities.
func (r *Remote) GrantTUN(ctx context.Context) error {
	return r.call(ctx, "grant-tun", nil, nil)
}

// OpenDataDir opens the data directory.
func (r *Remote) OpenDataDir() error { return r.call(nil, "open-data-dir", nil, nil) }

// RefreshProxies refreshes the proxy table.
func (r *Remote) RefreshProxies() { _ = r.call(nil, "refresh-proxies", nil, nil) }

// RefreshConnections refreshes connections.
func (r *Remote) RefreshConnections() { _ = r.call(nil, "refresh-connections", nil, nil) }

// RefreshRules refreshes rules.
func (r *Remote) RefreshRules() { _ = r.call(nil, "refresh-rules", nil, nil) }

// SetLastPage persists the last page.
func (r *Remote) SetLastPage(page string) error {
	return r.call(nil, "set-last-page", map[string]any{"page": page}, nil)
}

// SetCompact persists the compact-navigation preference.
func (r *Remote) SetCompact(enabled bool) error {
	return r.call(nil, "set-compact", map[string]any{"enabled": enabled}, nil)
}

// SetPage updates the page shown by the tray state.
func (r *Remote) SetPage(page string) error {
	return r.call(nil, "set-page", map[string]any{"page": page}, nil)
}

// ShutdownDaemon stops the daemon, tray and (optionally) core.
func (r *Remote) ShutdownDaemon(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return r.call(ctx, "shutdown", nil, nil)
}
