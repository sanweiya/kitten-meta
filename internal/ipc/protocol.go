// Package ipc is the local Unix-socket protocol shared by the TUI and the
// separate tray process.
package ipc

import "encoding/json"

// Envelope is a newline-delimited JSON message.
type Envelope struct {
	Type    string          `json:"type"`
	ID      int64           `json:"id,omitempty"`
	Role    string          `json:"role,omitempty"`
	Command string          `json:"command,omitempty"`
	Args    map[string]any  `json:"args,omitempty"`
	State   *State          `json:"state,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Event   *Event          `json:"event,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// Event is a controller event forwarded to attached TUI clients.
type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Handler executes a command and may return a JSON-serialisable result.
type Handler func(cmd string, args map[string]any) (any, error)

// State is the small state snapshot pushed from the TUI to the tray.
type State struct {
	AppRunning      bool          `json:"app_running"`
	CoreState       string        `json:"core_state"`
	Error           string        `json:"error,omitempty"`
	Mode            string        `json:"mode"`
	SystemProxy     bool          `json:"system_proxy"`
	SystemProxyPref bool          `json:"system_proxy_pref"`
	TUN             bool          `json:"tun"`
	AllowLAN        bool          `json:"allow_lan"`
	Autostart       bool          `json:"autostart"`
	IPv6            bool          `json:"ipv6"`
	ProfileID       string        `json:"profile_id"`
	ProfileName     string        `json:"profile_name"`
	SpeedUp         int64         `json:"speed_up"`
	SpeedDown       int64         `json:"speed_down"`
	UpTotal         int64         `json:"up_total"`
	DownTotal       int64         `json:"down_total"`
	Connections     int           `json:"connections"`
	Memory          int64         `json:"memory"`
	Version         string        `json:"version"`
	Page            string        `json:"page"`
	CurrentGroup    string        `json:"current_group,omitempty"`
	CurrentNode     string        `json:"current_node,omitempty"`
	ProxyGroup      string        `json:"proxy_group,omitempty"`
	ProxyNodes      []string      `json:"proxy_nodes,omitempty"`
	Profiles        []ProfileLite `json:"profiles,omitempty"`
	UpdatedAt       int64         `json:"updated_at"`
}

// ProfileLite is a tray menu entry.
type ProfileLite struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Current bool   `json:"current"`
}

// Command names.
const (
	CmdHello          = "hello"
	CmdPing           = "ping"
	CmdShow           = "show"
	CmdToggleCore     = "toggle-core"
	CmdStart          = "start"
	CmdStop           = "stop"
	CmdRestart        = "restart"
	CmdSetMode        = "set-mode"
	CmdSetSystemProxy = "set-system-proxy"
	CmdSetTUN         = "set-tun"
	CmdSetTUNStack    = "set-tun-stack"
	CmdSetShowTray    = "set-show-tray"
	CmdSetSilentStart = "set-silent-start"
	CmdSetAutostart   = "set-autostart"
	CmdCopyEnv        = "copy-env"
	CmdSetLAN         = "set-lan"
	CmdSelectProfile  = "select-profile"
	CmdUpdateProfile  = "update-profile"
	CmdMoveProfile    = "move-profile"
	CmdQuit           = "quit"
	CmdQuitTray       = "quit-tray"
	CmdRefresh        = "refresh"
	CmdPage           = "page"
	CmdSelectProxy    = "select-proxy"
)

// Reply names.
const (
	TypeHello = "hello"
	TypeState = "state"
	TypeCmd   = "cmd"
	TypeAck   = "ack"
	TypePing  = "ping"
	TypeEvent = "event"
)

// Equal reports whether two tray states are equivalent. UpdatedAt is ignored
// so a 1 Hz heartbeat does not force a redraw.
func (s State) Equal(other State) bool {
	if s.AppRunning != other.AppRunning || s.CoreState != other.CoreState || s.Error != other.Error ||
		s.Mode != other.Mode || s.SystemProxy != other.SystemProxy || s.SystemProxyPref != other.SystemProxyPref ||
		s.TUN != other.TUN || s.AllowLAN != other.AllowLAN || s.Autostart != other.Autostart || s.IPv6 != other.IPv6 ||
		s.ProfileID != other.ProfileID || s.ProfileName != other.ProfileName ||
		s.CurrentGroup != other.CurrentGroup || s.CurrentNode != other.CurrentNode ||
		s.ProxyGroup != other.ProxyGroup ||
		s.SpeedUp != other.SpeedUp || s.SpeedDown != other.SpeedDown ||
		s.UpTotal != other.UpTotal || s.DownTotal != other.DownTotal ||
		s.Connections != other.Connections || s.Memory != other.Memory ||
		s.Version != other.Version || s.Page != other.Page {
		return false
	}
	if len(s.ProxyNodes) != len(other.ProxyNodes) {
		return false
	}
	for i := range s.ProxyNodes {
		if s.ProxyNodes[i] != other.ProxyNodes[i] {
			return false
		}
	}
	if len(s.Profiles) != len(other.Profiles) {
		return false
	}
	for i := range s.Profiles {
		if s.Profiles[i] != other.Profiles[i] {
			return false
		}
	}
	return true
}
