// Package version holds build identity shared by the TUI and the tray.
package version

// These values may be overridden at build time with -ldflags.
var (
	Version   = "0.2.0"
	Commit    = "dev"
	BuildTime = "unknown"
)

const (
	AppName    = "Kitten Meta"
	AppID      = "io.github.kittenmeta.KittenMeta"
	DesktopID  = "kitten-meta"
	CoreRepo   = "MetaCubeX/mihomo"
	ConfigFile = "settings.json"
)

// UserAgent is sent for GitHub and subscription requests.
var UserAgent = "KittenMeta/" + Version
