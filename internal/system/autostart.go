package system

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// AutostartPath returns ~/.config/autostart/kitten-meta.desktop.
func AutostartPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "autostart", "kitten-meta.desktop")
}

// AutostartEnabled reports whether the desktop entry exists.
func AutostartEnabled() bool {
	_, err := os.Stat(AutostartPath())
	return err == nil
}

// SetAutostart creates or removes the autostart entry.
func SetAutostart(enabled bool, execPath string) error {
	path := AutostartPath()
	if !enabled {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if execPath == "" {
		return fmt.Errorf("无法确定可执行文件路径")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=Kitten Meta
Name[zh_CN]=Kitten Meta 代理后台服务
Comment=mihomo proxy daemon and system tray
Comment[zh_CN]=mihomo 代理后台服务与系统托盘
Exec=%s
Icon=kitten-meta
Terminal=false
Categories=Network;
Keywords=proxy;clash;mihomo;vpn;订阅;代理;
StartupNotify=false
X-GNOME-Autostart-enabled=true
X-GNOME-Autostart-Delay=3
`, desktopExecQuote(execPath))
	return os.WriteFile(path, []byte(content), 0o755)
}

func desktopExecQuote(path string) string {
	if !strings.ContainsAny(path, " \t\"'\\") {
		return path
	}
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", "\\$")
	return `"` + replacer.Replace(path) + `"`
}
