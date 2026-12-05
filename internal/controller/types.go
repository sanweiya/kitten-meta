// Package controller orchestrates the core, subscriptions, metrics and
// desktop integration. It is safe for concurrent use.
package controller

import (
	"fmt"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
)

// State is the core lifecycle state.
type State string

const (
	StateStopped  State = "stopped"
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateStopping State = "stopping"
	StateError    State = "error"
)

// EventType identifies a controller event.
type EventType string

const (
	EventState          EventType = "state"
	EventMetrics        EventType = "metrics"
	EventTraffic        EventType = "traffic"
	EventLog            EventType = "log"
	EventConnections    EventType = "connections"
	EventProxies        EventType = "proxies"
	EventRules          EventType = "rules"
	EventProfiles       EventType = "profiles"
	EventSettings       EventType = "settings"
	EventMode           EventType = "mode"
	EventNode           EventType = "node"
	EventToast          EventType = "toast"
	EventCoreProgress   EventType = "core-progress"
	EventConnectionsDel EventType = "connections-cleared"
	EventLogsCleared    EventType = "logs-cleared"
)

// Event is a controller notification.
type Event struct {
	Type EventType
	Data any
}

// Toast is a transient UI message.
type Toast struct {
	Level string `json:"level"` // info, success, error
	Text  string `json:"text"`
}

// CoreProgress is emitted while the core is prepared or downloaded.
type CoreProgress struct {
	Percent int    `json:"percent"`
	Message string `json:"message"`
}

// Metrics are live counters.
type Metrics struct {
	Up          int64     `json:"up"`
	Down        int64     `json:"down"`
	UpTotal     int64     `json:"up_total"`
	DownTotal   int64     `json:"down_total"`
	Connections int       `json:"connections"`
	Memory      int64     `json:"memory"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Sample is one traffic history point.
type Sample struct {
	At   time.Time `json:"at"`
	Up   int64     `json:"up"`
	Down int64     `json:"down"`
}

// LogEntry is one core log line.
type LogEntry struct {
	At      time.Time `json:"at"`
	Level   string    `json:"level"`
	Payload string    `json:"payload"`
}

// Snapshot is a consistent view of the controller's small state.
type Snapshot struct {
	State              State               `json:"state"`
	Error              string              `json:"error"`
	ProfileID          string              `json:"profile_id"`
	ProfileName        string              `json:"profile_name"`
	ProfileKind        string              `json:"profile_kind"`
	Subscription       config.Subscription `json:"subscription"`
	Mode               string              `json:"mode"`
	StartedAt          time.Time           `json:"started_at"`
	Uptime             time.Duration       `json:"uptime"`
	MixedPort          int                 `json:"mixed_port"`
	APIPort            int                 `json:"api_port"`
	SystemProxy        bool                `json:"system_proxy"`
	SystemProxyPref    bool                `json:"system_proxy_pref"`
	SystemProxyBackend string              `json:"system_proxy_backend"`
	TUN                bool                `json:"tun"`
	AllowLAN           bool                `json:"allow_lan"`
	IPv6               bool                `json:"ipv6"`
	LogLevel           string              `json:"log_level"`
	TestURL            string              `json:"test_url"`
	CoreVersion        string              `json:"core_version"`
	CorePath           string              `json:"core_path"`
	CoreInstalled      bool                `json:"core_installed"`
	NetAdmin           bool                `json:"net_admin"`
	PID                int                 `json:"pid"`
	SystemProxyLabel   string              `json:"system_proxy_label"`
	AutoStartCore      bool                `json:"auto_start_core"`
	StopCoreOnQuit     bool                `json:"stop_core_on_quit"`
	AutoUpdateProfiles bool                `json:"auto_update_profiles"`
	UpdateInterval     int                 `json:"update_interval_hours"`
	CurrentGroup       string              `json:"current_group"`
	CurrentNode        string              `json:"current_node"`
}

// ProfileSummary is a profile with cached statistics.
type ProfileSummary struct {
	config.Profile
	Stats   config.Stats `json:"stats"`
	Current bool         `json:"current"`
}

// ProxiesView is the sorted proxy table used by the UI and tray.
type ProxiesView struct {
	Groups []string                `json:"groups"`
	Nodes  map[string]mihomo.Proxy `json:"nodes"`
	Order  map[string][]string     `json:"order"`
}

// ActionError is a user-facing controller error.
type ActionError struct{ Message string }

func (e *ActionError) Error() string { return e.Message }

func actionErr(format string, args ...any) error {
	return &ActionError{Message: fmt.Sprintf(format, args...)}
}
