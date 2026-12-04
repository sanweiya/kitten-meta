package controller

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/core"
)

// AddRemoteProfile downloads and stores a subscription.
func (c *Controller) AddRemoteProfile(url, name string) (config.Profile, error) {
	proxyPort := 0
	c.mu.RLock()
	if c.state == StateRunning {
		proxyPort = c.settings.Snapshot().MixedPort
	}
	c.mu.RUnlock()
	p, err := c.profiles.AddRemote(url, name, proxyPort)
	if err != nil {
		return config.Profile{}, err
	}
	c.emit(EventProfiles, c.Profiles())
	c.toast("success", "已导入订阅："+p.Name)
	return p, nil
}

// AddLocalProfile imports a local YAML file.
func (c *Controller) AddLocalProfile(path, name string) (config.Profile, error) {
	p, err := c.profiles.AddLocalFile(path, name)
	if err != nil {
		return config.Profile{}, err
	}
	c.emit(EventProfiles, c.Profiles())
	c.toast("success", "已导入本地配置："+p.Name)
	return p, nil
}

// AddManualProfile creates a profile from YAML text.
func (c *Controller) AddManualProfile(name, text string) (config.Profile, error) {
	p, err := c.profiles.AddManual(name, text)
	if err != nil {
		return config.Profile{}, err
	}
	c.emit(EventProfiles, c.Profiles())
	c.toast("success", "已创建配置："+p.Name)
	return p, nil
}

// UpdateProfile re-downloads a subscription and restarts the core if it is the
// current profile.
func (c *Controller) UpdateProfile(id string) (config.Profile, error) {
	proxyPort := 0
	c.mu.RLock()
	if c.state == StateRunning {
		proxyPort = c.settings.Snapshot().MixedPort
	}
	c.mu.RUnlock()
	p, err := c.profiles.Update(id, proxyPort)
	if err != nil {
		return config.Profile{}, err
	}
	c.emit(EventProfiles, c.Profiles())
	c.toast("success", "订阅已更新："+p.Name)
	if id == c.profiles.CurrentID() {
		c.mu.RLock()
		running := c.state == StateRunning
		c.mu.RUnlock()
		if running {
			if err := c.Restart(context.Background()); err != nil {
				return p, err
			}
		}
	}
	return p, nil
}

// UpdateAllProfiles updates every remote subscription.
func (c *Controller) UpdateAllProfiles() (int, error) {
	proxyPort := 0
	c.mu.RLock()
	if c.state == StateRunning {
		proxyPort = c.settings.Snapshot().MixedPort
	}
	c.mu.RUnlock()
	current := c.profiles.CurrentID()
	updated := 0
	updatedCurrent := false
	var firstErr error
	for _, p := range c.profiles.All() {
		if p.Kind != config.KindRemote {
			continue
		}
		if _, err := c.profiles.Update(p.ID, proxyPort); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		updated++
		if p.ID == current {
			updatedCurrent = true
		}
	}
	c.emit(EventProfiles, c.Profiles())
	if updated > 0 {
		c.toast("success", fmt.Sprintf("已更新 %d 个订阅", updated))
	}
	if updatedCurrent {
		c.mu.RLock()
		running := c.state == StateRunning
		c.mu.RUnlock()
		if running {
			if err := c.Restart(context.Background()); err != nil {
				return updated, err
			}
		}
	}
	if firstErr != nil {
		return updated, firstErr
	}
	return updated, nil
}

// DeleteProfile removes a profile.
func (c *Controller) DeleteProfile(id string) error {
	wasCurrent := id == c.profiles.CurrentID()
	if err := c.profiles.Delete(id); err != nil {
		return err
	}
	c.emit(EventProfiles, c.Profiles())
	c.toast("info", "配置已删除")
	if wasCurrent {
		c.mu.RLock()
		running := c.state == StateRunning
		c.mu.RUnlock()
		if running {
			if _, ok := c.profiles.Current(); ok {
				return c.Restart(context.Background())
			}
			c.Stop(context.Background())
		}
	}
	return nil
}

// SelectProfile switches the active profile.
func (c *Controller) SelectProfile(id string) error {
	if err := c.profiles.SetCurrent(id); err != nil {
		return err
	}
	p, _ := c.profiles.Get(id)
	c.emit(EventProfiles, c.Profiles())
	c.emit(EventSettings, c.Settings())
	c.emit(EventState, c.Snapshot())
	c.toast("success", "已切换到配置："+p.Name)
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if running {
		return c.Restart(context.Background())
	}
	return nil
}

// SaveProfileContent replaces a profile's YAML.
func (c *Controller) SaveProfileContent(id, text string) error {
	if err := c.profiles.SaveContent(id, text); err != nil {
		return err
	}
	c.emit(EventProfiles, c.Profiles())
	c.toast("success", "配置已保存")
	if id == c.profiles.CurrentID() {
		c.mu.RLock()
		running := c.state == StateRunning
		c.mu.RUnlock()
		if running {
			return c.Restart(context.Background())
		}
	}
	return nil
}

// RenameProfile changes the display name.
func (c *Controller) RenameProfile(id, name string) error {
	if err := c.profiles.Rename(id, name); err != nil {
		return err
	}
	c.emit(EventProfiles, c.Profiles())
	c.emit(EventState, c.Snapshot())
	return nil
}

// SetProfileAutoUpdate toggles a subscription's auto update flag.
func (c *Controller) SetProfileAutoUpdate(id string, enabled bool) error {
	if err := c.profiles.SetAutoUpdate(id, enabled); err != nil {
		return err
	}
	c.emit(EventProfiles, c.Profiles())
	return nil
}

// ProfileContent returns raw YAML.
func (c *Controller) ProfileContent(id string) (string, error) { return c.profiles.Content(id) }

// ExportProfile writes a profile to a destination path.
func (c *Controller) ExportProfile(id, destination string) error {
	if err := c.profiles.Export(id, destination); err != nil {
		return err
	}
	c.toast("success", "已导出到 "+destination)
	return nil
}

// CheckCoreUpdate queries GitHub for the latest mihomo release.
func (c *Controller) CheckCoreUpdate(ctx context.Context) (core.Release, error) {
	rel, err := c.core.CheckUpdate(ctx)
	if err != nil {
		return core.Release{}, err
	}
	c.toast("info", fmt.Sprintf("本地 %s，最新 %s", emptyDash(rel.Current), rel.Tag))
	return rel, nil
}

// InstallCore downloads and installs a release, reporting progress as events.
func (c *Controller) InstallCore(ctx context.Context, rel core.Release) (string, error) {
	path, err := c.core.Install(ctx, rel, func(percent int, message string) {
		c.emit(EventCoreProgress, CoreProgress{Percent: percent, Message: message})
	})
	if err != nil {
		return "", err
	}
	c.refreshCoreInfo(context.Background())
	c.toast("success", "mihomo 已安装，重启内核后生效")
	return path, nil
}

// ResolveCoreRelease resolves the latest release without installing.
func (c *Controller) ResolveCoreRelease(ctx context.Context) (core.Release, error) {
	return c.core.ResolveRelease(ctx)
}

// GrantTUN asks polkit for TUN capabilities.
func (c *Controller) GrantTUN(ctx context.Context) error {
	if err := c.core.GrantTUN(ctx); err != nil {
		return err
	}
	c.refreshCoreInfo(context.Background())
	c.toast("success", "已授予 TUN 权限")
	return nil
}

// OpenDataDir opens the data directory.
func (c *Controller) OpenDataDir() error {
	if err := c.core.OpenDataDir(); err != nil {
		return actionErr("无法打开目录：%s", err)
	}
	return nil
}

// SetCorePath stores a custom mihomo path.
func (c *Controller) SetCorePath(path string) error {
	if path != "" {
		path = config.ExpandPath(path)
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			return actionErr("找不到可执行文件：%s", path)
		}
	}
	defer c.refreshCoreInfo(context.Background())
	return c.applyRestartSetting(func(s *config.Settings) { s.CorePath = path })
}

// SetTestURL updates the latency test URL.
func (c *Controller) SetTestURL(url string) error {
	_, err := c.ApplySettings(func(s *config.Settings) { s.TestURL = url })
	return err
}

// SetLogLevel updates the core log level.
func (c *Controller) SetLogLevel(level string) error {
	return c.applyRestartSetting(func(s *config.Settings) { s.LogLevel = level })
}

// SetPorts updates the mixed and controller ports.
func (c *Controller) SetPorts(mixed, api int) error {
	return c.applyRestartSetting(func(s *config.Settings) {
		s.MixedPort = mixed
		s.APIPort = api
	})
}

// SetUpdateInterval sets the subscription update interval.
func (c *Controller) SetUpdateInterval(hours int) error {
	_, err := c.ApplySettings(func(s *config.Settings) { s.UpdateIntervalHours = hours })
	return err
}

// SetAutoUpdateProfiles toggles automatic subscription updates.
func (c *Controller) SetAutoUpdateProfiles(enabled bool) error {
	_, err := c.ApplySettings(func(s *config.Settings) { s.AutoUpdateProfiles = enabled })
	return err
}

// SetAutoStartCore toggles starting the core with the app.
func (c *Controller) SetAutoStartCore(enabled bool) error {
	_, err := c.ApplySettings(func(s *config.Settings) { s.AutoStartCore = enabled })
	return err
}

// SetStopCoreOnQuit toggles stopping the core on exit.
func (c *Controller) SetStopCoreOnQuit(enabled bool) error {
	_, err := c.ApplySettings(func(s *config.Settings) { s.StopCoreOnQuit = enabled })
	return err
}

// SetShowTray toggles the separate tray process.
func (c *Controller) SetShowTray(enabled bool) error {
	_, err := c.ApplySettings(func(s *config.Settings) { s.ShowTray = enabled })
	return err
}

// SetSilentStart controls what a desktop shortcut does: only start the
// daemon/tray, or also open the TUI in a terminal.
func (c *Controller) SetSilentStart(enabled bool) error {
	return c.settings.Set(func(s *config.Settings) { s.SilentStart = enabled })
}

// SaveUIPreference persists a UI-only preference.
func (c *Controller) SaveUIPreference(fn func(*config.Settings)) error {
	return c.settings.Set(fn)
}

// LastProfileUpdate returns a humanized timestamp.
func (c *Controller) LastProfileUpdate() time.Time {
	s := c.settings.Snapshot()
	if s.LastProfileUpdateAt == 0 {
		return time.Time{}
	}
	return time.Unix(s.LastProfileUpdateAt, 0)
}

func emptyDash(s string) string {
	if s == "" {
		return "未安装"
	}
	return s
}

// SetLastPage persists the last visible page.
func (c *Controller) SetLastPage(page string) error {
	return c.settings.Set(func(s *config.Settings) { s.LastPage = page })
}

// SetCompact persists the compact-navigation preference.
func (c *Controller) SetCompact(enabled bool) error {
	if err := c.settings.Set(func(s *config.Settings) { s.Compact = enabled }); err != nil {
		return err
	}
	c.emit(EventSettings, c.Settings())
	return nil
}
