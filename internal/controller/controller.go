package controller

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
	"github.com/sanweiya/kitten-meta/internal/paths"
	"github.com/sanweiya/kitten-meta/internal/system"
)

const (
	historyLimit = 120
	activeLogCap = 1000
	idleLogCap   = 300
)

// Controller owns all mutable application state.
type Controller struct {
	paths       paths.Paths
	settings    *config.SettingsStore
	profiles    *config.ProfileStore
	core        *core.Manager
	systemProxy *system.SystemProxy

	opMu     sync.Mutex
	updateMu sync.Mutex
	mu       sync.RWMutex

	state        State
	lastErr      string
	startedAt    time.Time
	shuttingDown bool
	metrics      Metrics
	history      []Sample
	logs         []LogEntry
	proxies      map[string]mihomo.Proxy
	proxyOrder   map[string][]string
	groupOrder   map[string]int
	rules        []mihomo.Rule
	connections  []mihomo.Connection

	currentGroup string
	currentNode  string

	wsTraffic       *mihomo.WSClient
	wsLogs          *mihomo.WSClient
	streamCancel    context.CancelFunc
	wsTrafficActive bool
	lastTrafficAt   time.Time

	lastPoll      time.Time
	lastNodePoll  time.Time
	apiFailures   int
	lastUpTotal   int64
	lastDownTotal int64
	lastTotalAt   time.Time

	coreVersion   string
	corePath      string
	coreInstalled bool
	netAdmin      bool
	proxyActive   bool
	proxyOpGen    uint64

	events          chan Event
	loopCancel      context.CancelFunc
	loopDone        chan struct{}
	tuiConnected    atomic.Bool
	pendingWarnings []string

	lastAutoUpdate time.Time
}

// New wires the controller and starts its background ticker.
func New(p paths.Paths, settings *config.SettingsStore, profiles *config.ProfileStore, cm *core.Manager, sp *system.SystemProxy) *Controller {
	c := &Controller{
		paths:       p,
		settings:    settings,
		profiles:    profiles,
		core:        cm,
		systemProxy: sp,
		state:       StateStopped,
		proxies:     map[string]mihomo.Proxy{},
		proxyOrder:  map[string][]string{},
		groupOrder:  map[string]int{},
		events:      make(chan Event, 1024),
		loopDone:    make(chan struct{}),
	}
	cm.OnExit(c.onCoreExit)
	ctx, cancel := context.WithCancel(context.Background())
	c.loopCancel = cancel
	go c.loop(ctx)
	go c.syncInitialSystemProxy()
	go c.refreshCoreInfo(context.Background())
	go c.maybeAutoUpdate()
	return c
}

func (c *Controller) syncInitialSystemProxy() {
	c.mu.RLock()
	genBefore := c.proxyOpGen
	shutting := c.shuttingDown
	c.mu.RUnlock()
	if shutting || genBefore != 0 {
		return
	}

	s := c.settings.Snapshot()
	prevBackend := c.systemProxy.Backend()
	// Probe outside opMu so slow D-Bus/gsettings checks never block Start/Stop/SetSystemProxy.
	active := c.systemProxy.IsEnabled(s.MixedPort)

	c.opMu.Lock()
	defer c.opMu.Unlock()
	curSettings := c.settings.Snapshot()
	c.mu.Lock()
	if c.shuttingDown || c.proxyOpGen != genBefore || curSettings.MixedPort != s.MixedPort {
		c.mu.Unlock()
		return
	}
	changed := c.proxyActive != active || c.systemProxy.Backend() != prevBackend
	c.proxyActive = active
	c.mu.Unlock()

	if active && !curSettings.SystemProxyPreference {
		if err := c.settings.Set(func(st *config.Settings) { st.SystemProxyPreference = true }); err != nil {
			log.Printf("同步系统代理偏好失败：%v", err)
		} else {
			changed = true
		}
	}
	if changed {
		c.emit(EventSettings, c.Settings())
		c.emit(EventState, c.Snapshot())
	}
}

// AddWarning surfaces a startup/recovery warning immediately if a TUI is
// attached, or queues it until the next TUI attaches.
func (c *Controller) AddWarning(text string) {
	if text == "" {
		return
	}
	if c.tuiConnected.Load() {
		c.toast("warn", text)
		return
	}
	c.mu.Lock()
	c.pendingWarnings = append(c.pendingWarnings, text)
	c.mu.Unlock()
}

// Events returns the event stream. The channel is never closed.
func (c *Controller) Events() <-chan Event { return c.events }

// SetTUIConnected tells the controller whether at least one TUI front-end is
// attached. When detached, background polling slows down and TUI-only caches
// are released to save CPU and memory.
func (c *Controller) SetTUIConnected(connected bool) {
	prev := c.tuiConnected.Swap(connected)
	if connected && !prev {
		c.mu.Lock()
		warnings := c.pendingWarnings
		c.pendingWarnings = nil
		running := c.state == StateRunning
		c.mu.Unlock()
		for _, w := range warnings {
			c.toast("warn", w)
		}
		if running && c.core != nil {
			go c.pollConnections()
			go c.pollNode()
		}
		return
	}
	if !connected && prev {
		c.mu.Lock()
		c.connections = nil
		c.rules = nil
		c.logs = trimBounded(c.logs, idleLogCap)
		c.history = trimBounded(c.history, historyLimit)
		c.mu.Unlock()
		go releaseUnusedMemory()
	}
}

func (c *Controller) emit(t EventType, data any) {
	select {
	case c.events <- Event{Type: t, Data: data}:
	default:
	}
}

func (c *Controller) toast(level, text string) {
	c.emit(EventToast, Toast{Level: level, Text: text})
}

func (c *Controller) toastSessionSync(message string) {
	if strings.HasPrefix(message, system.SessionSyncWarningPrefix) {
		c.toast("warn", message)
	}
}

func (c *Controller) setState(state State, errText string) {
	c.mu.Lock()
	changed := c.state != state || c.lastErr != errText
	c.state = state
	c.lastErr = errText
	c.mu.Unlock()
	if changed {
		c.emit(EventState, c.Snapshot())
	}
}

// Snapshot returns a consistent lightweight state view.
func (c *Controller) Snapshot() Snapshot {
	s := c.settings.Snapshot()
	c.mu.RLock()
	state := c.state
	lastErr := c.lastErr
	startedAt := c.startedAt
	group, node := c.currentGroup, c.currentNode
	version, corePath, installed, netAdmin, active := c.coreVersion, c.corePath, c.coreInstalled, c.netAdmin, c.proxyActive
	c.mu.RUnlock()
	var profile config.Profile
	if p, ok := c.profiles.Current(); ok {
		profile = p
	}
	uptime := time.Duration(0)
	if !startedAt.IsZero() && state == StateRunning {
		uptime = time.Since(startedAt)
	}
	return Snapshot{
		State:              state,
		Error:              lastErr,
		ProfileID:          profile.ID,
		ProfileName:        profile.Name,
		ProfileKind:        profile.Kind,
		Subscription:       profile.Subscription,
		Mode:               s.Mode,
		StartedAt:          startedAt,
		Uptime:             uptime,
		MixedPort:          s.MixedPort,
		APIPort:            s.APIPort,
		SystemProxy:        active,
		SystemProxyPref:    s.SystemProxyPreference,
		SystemProxyBackend: string(c.systemProxy.Backend()),
		SystemProxyLabel:   c.systemProxy.BackendLabel(),
		TUN:                s.TUN,
		AllowLAN:           s.AllowLAN,
		IPv6:               s.IPv6,
		LogLevel:           s.LogLevel,
		TestURL:            s.TestURL,
		CoreVersion:        version,
		CorePath:           corePath,
		CoreInstalled:      installed,
		NetAdmin:           netAdmin,
		PID:                c.core.PID(),
		AutoStartCore:      s.AutoStartCore,
		StopCoreOnQuit:     s.StopCoreOnQuit,
		AutoUpdateProfiles: s.AutoUpdateProfiles,
		UpdateInterval:     s.UpdateIntervalHours,
		CurrentGroup:       group,
		CurrentNode:        node,
	}
}

// Settings returns the current settings.
func (c *Controller) Settings() config.Settings { return c.settings.Snapshot() }

// Metrics returns a copy of live counters.
func (c *Controller) Metrics() Metrics {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.metrics
}

// History returns up to 120 traffic samples.
func (c *Controller) History() []Sample {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]Sample(nil), c.history...)
}

// Logs returns a copy of the log ring.
func (c *Controller) Logs() []LogEntry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]LogEntry(nil), c.logs...)
}

// Connections returns a copy of the live connection list, fetching on demand
// if the idle cache was cleared while the core is running.
func (c *Controller) Connections() []mihomo.Connection {
	c.mu.RLock()
	conns := c.connections
	running := c.state == StateRunning
	c.mu.RUnlock()
	if conns == nil && running && c.core != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		data, err := c.core.API().Connections(ctx)
		cancel()
		if err == nil {
			return append([]mihomo.Connection(nil), data.Connections...)
		}
	}
	return append([]mihomo.Connection(nil), conns...)
}

// Rules returns a copy of the active rule list, fetching on demand if the idle
// cache was cleared while the core is running.
func (c *Controller) Rules() []mihomo.Rule {
	c.mu.RLock()
	rules := c.rules
	running := c.state == StateRunning
	c.mu.RUnlock()
	if rules == nil && running && c.core != nil {
		c.RefreshRules()
		c.mu.RLock()
		rules = c.rules
		c.mu.RUnlock()
	}
	return append([]mihomo.Rule(nil), rules...)
}

// Proxies returns the proxy table plus group ordering.
func (c *Controller) Proxies() ProxiesView {
	c.mu.RLock()
	defer c.mu.RUnlock()
	nodes := make(map[string]mihomo.Proxy, len(c.proxies))
	for k, v := range c.proxies {
		nodes[k] = v
	}
	order := make(map[string][]string, len(c.proxyOrder))
	for k, v := range c.proxyOrder {
		order[k] = append([]string(nil), v...)
	}
	return ProxiesView{Groups: sortedGroupsWithOrder(c.proxies, c.groupOrder), Nodes: nodes, Order: order}
}

// PrimarySelector returns the primary manual selector group, its selected node,
// and up to 64 node names for lightweight UI/tray menus.
func (c *Controller) PrimarySelector() (group, current string, nodes []string) {
	mode := c.settings.Snapshot().Mode
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.state != StateRunning || len(c.proxies) == 0 {
		return "", "", nil
	}
	pick := func(name string) (string, string, []string) {
		p, ok := c.proxies[name]
		if !ok || !p.IsGroup() {
			return "", "", nil
		}
		order := c.proxyOrder[name]
		if len(order) > 64 {
			order = order[:64]
		}
		return name, p.Now, append([]string(nil), order...)
	}
	if mode == "global" {
		if g, cur, list := pick("GLOBAL"); g != "" {
			return g, cur, list
		}
	}
	for _, name := range sortedGroupsWithOrder(c.proxies, c.groupOrder) {
		if p := c.proxies[name]; p.Type == "Selector" && name != "GLOBAL" {
			return pick(name)
		}
	}
	if g, cur, list := pick("GLOBAL"); g != "" {
		return g, cur, list
	}
	return "", "", nil
}

// ProfileLites returns lightweight profile metadata without computing YAML stats.
func (c *Controller) ProfileLites() []ipc.ProfileLite {
	all := c.profiles.All()
	current := c.profiles.CurrentID()
	out := make([]ipc.ProfileLite, 0, len(all))
	for _, p := range all {
		out = append(out, ipc.ProfileLite{ID: p.ID, Name: p.Name, Kind: p.Kind, Current: p.ID == current})
	}
	return out
}

// Profiles returns profiles with cached stats.
func (c *Controller) Profiles() []ProfileSummary {
	all := c.profiles.All()
	current := c.profiles.CurrentID()
	out := make([]ProfileSummary, 0, len(all))
	for _, p := range all {
		out = append(out, ProfileSummary{Profile: p, Stats: c.profiles.Stats(p.ID), Current: p.ID == current})
	}
	return out
}

// CurrentProfile returns the selected profile.
func (c *Controller) CurrentProfile() (config.Profile, bool) { return c.profiles.Current() }

// CoreVersion returns the cached mihomo version.
func (c *Controller) CoreVersion() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.coreVersion
}

// CoreBinary returns the resolved binary path and whether it is installed.
func (c *Controller) CoreBinary() (string, bool) {
	p, err := c.core.Binary()
	if err != nil {
		return "", false
	}
	return p, true
}

// Start launches the core.
func (c *Controller) Start(ctx context.Context) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	return c.startLocked(ctx)
}

func (c *Controller) startLocked(ctx context.Context) error {
	c.mu.Lock()
	if c.shuttingDown {
		c.mu.Unlock()
		return actionErr("应用正在退出")
	}
	if c.state == StateRunning {
		c.mu.Unlock()
		return nil
	}
	if c.state == StateStarting {
		c.mu.Unlock()
		return actionErr("内核正在启动")
	}
	c.state = StateStarting
	c.lastErr = ""
	c.mu.Unlock()
	c.emit(EventState, c.Snapshot())

	profile, ok := c.profiles.Current()
	if !ok {
		c.failStart(actionErr("还没有可用的配置，请先在订阅页导入"))
		return actionErr("还没有可用的配置")
	}
	data, err := c.profiles.Data(profile.ID)
	if err != nil {
		c.failStart(err)
		return err
	}
	progress := func(percent int, message string) {
		c.emit(EventCoreProgress, CoreProgress{Percent: percent, Message: message})
	}
	if err := c.core.Start(ctx, data, progress); err != nil {
		c.failStart(err)
		return err
	}
	groupOrder := extractGroupOrder(data)
	data = nil
	s := c.settings.Snapshot()
	api := c.core.API()
	modeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	err = api.SetMode(modeCtx, s.Mode)
	cancel()
	if err != nil {
		c.core.Stop()
		c.failStart(actionErr("控制器连接失败：%s", err))
		return err
	}
	c.startStreams(s)
	c.mu.Lock()
	c.state = StateRunning
	c.startedAt = time.Now()
	c.groupOrder = groupOrder
	c.metrics = Metrics{UpdatedAt: time.Now()}
	c.history = nil
	c.lastPoll = time.Time{}
	c.lastNodePoll = time.Time{}
	c.lastUpTotal = 0
	c.lastDownTotal = 0
	c.lastTotalAt = time.Time{}
	c.apiFailures = 0
	c.wsTrafficActive = false
	c.lastTrafficAt = time.Time{}
	c.mu.Unlock()
	c.seedCoreLogs()
	c.emit(EventState, c.Snapshot())
	c.emit(EventMetrics, c.Metrics())
	go c.refreshCoreInfo(context.Background())
	go c.pollNode()
	go c.pollConnections()
	go releaseUnusedMemory()

	if s.SystemProxyPreference {
		msg, err := c.systemProxy.Apply(s.MixedPort)
		if err != nil {
			_ = c.settings.Set(func(st *config.Settings) { st.SystemProxyPreference = false })
			c.mu.Lock()
			c.proxyOpGen++
			c.proxyActive = false
			c.mu.Unlock()
			c.toast("error", "恢复系统代理失败："+err.Error())
			c.emit(EventSettings, c.Settings())
		} else {
			c.toastSessionSync(msg)
			c.mu.Lock()
			c.proxyOpGen++
			c.proxyActive = true
			c.mu.Unlock()
			c.emit(EventSettings, c.Settings())
		}
	}
	c.toast("success", fmt.Sprintf("内核已启动 · %s", profile.Name))
	return nil
}

func (c *Controller) failStart(err error) {
	c.core.Stop()
	c.stopStreams()
	c.mu.Lock()
	c.state = StateError
	c.lastErr = err.Error()
	c.startedAt = time.Time{}
	c.proxyActive = false
	c.mu.Unlock()
	c.emit(EventState, c.Snapshot())
	c.toast("error", err.Error())
}

// Stop stops the core and disables the system proxy.
func (c *Controller) Stop(ctx context.Context) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	// Keep the system-proxy preference so resuming the core restores the
	// desktop proxy. The actual setting is always reverted to the previous
	// desktop value while the core is down.
	c.stopLocked()
}

func (c *Controller) stopLocked() {
	c.mu.Lock()
	if c.shuttingDown {
		c.mu.Unlock()
		return
	}
	state := c.state
	c.state = StateStopping
	c.mu.Unlock()
	if state == StateStopped && !c.core.Running() {
		c.mu.Lock()
		c.state = StateStopped
		c.mu.Unlock()
		return
	}
	c.emit(EventState, c.Snapshot())
	c.stopStreams()
	c.core.Stop()
	proxyActive := c.disableSystemProxy(true)
	c.mu.Lock()
	c.proxyOpGen++
	c.proxyActive = proxyActive
	c.state = StateStopped
	c.lastErr = ""
	c.startedAt = time.Time{}
	c.metrics = Metrics{}
	c.history = nil
	c.proxies = map[string]mihomo.Proxy{}
	c.proxyOrder = map[string][]string{}
	c.rules = nil
	c.connections = nil
	c.currentGroup, c.currentNode = "", ""
	c.mu.Unlock()
	c.emit(EventState, c.Snapshot())
	c.emit(EventMetrics, c.Metrics())
	c.emit(EventProxies, c.Proxies())
	c.emit(EventRules, c.Rules())
	c.emit(EventConnections, c.Connections())
	c.emit(EventSettings, c.Settings())
}

// Toggle starts or stops the core.
func (c *Controller) Toggle(ctx context.Context) error {
	c.mu.RLock()
	state := c.state
	c.mu.RUnlock()
	if state == StateRunning || state == StateStarting {
		c.Stop(ctx)
		return nil
	}
	return c.Start(ctx)
}

// Restart restarts the core without dropping the system proxy preference.
func (c *Controller) Restart(ctx context.Context) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.stopLocked()
	return c.startLocked(ctx)
}

// Shutdown tears down streams and optionally the core.
func (c *Controller) Shutdown(ctx context.Context) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	if c.shuttingDown {
		c.mu.Unlock()
		return
	}
	c.shuttingDown = true
	c.mu.Unlock()
	if c.loopCancel != nil {
		c.loopCancel()
	}
	c.stopStreams()
	proxyActive := c.disableSystemProxy(false)
	if c.settings.Snapshot().StopCoreOnQuit {
		c.core.Stop()
	}
	c.mu.Lock()
	c.proxyOpGen++
	c.state = StateStopped
	c.startedAt = time.Time{}
	c.proxyActive = proxyActive
	c.mu.Unlock()
	c.emit(EventState, c.Snapshot())
}

// SetMode changes the proxy mode.
func (c *Controller) SetMode(mode string) error {
	if mode != "rule" && mode != "global" && mode != "direct" {
		return actionErr("未知代理模式")
	}
	old := c.settings.Snapshot().Mode
	if err := c.settings.Set(func(s *config.Settings) { s.Mode = mode }); err != nil {
		return err
	}
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if running {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if err := c.core.API().SetMode(ctx, mode); err != nil {
			_ = c.settings.Set(func(s *config.Settings) { s.Mode = old })
			c.emit(EventSettings, c.Settings())
			c.emit(EventState, c.Snapshot())
			return actionErr("切换模式失败，已恢复原设置：%s", err)
		}
	}
	c.emit(EventMode, mode)
	c.emit(EventSettings, c.Settings())
	c.emit(EventState, c.Snapshot())
	return nil
}

// SetSystemProxy enables or disables the desktop proxy.
func (c *Controller) SetSystemProxy(enabled bool) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	s := c.settings.Snapshot()
	if enabled {
		c.mu.RLock()
		running := c.state == StateRunning
		c.mu.RUnlock()
		if !running {
			if err := c.startLocked(context.Background()); err != nil {
				return err
			}
		}
		msg, err := c.systemProxy.Apply(s.MixedPort)
		if err != nil {
			if serr := c.settings.Set(func(st *config.Settings) { st.SystemProxyPreference = false }); serr != nil {
				log.Printf("回滚系统代理偏好失败：%v", serr)
			}
			c.mu.Lock()
			c.proxyOpGen++
			c.proxyActive = false
			c.mu.Unlock()
			c.emit(EventSettings, c.Settings())
			c.emit(EventState, c.Snapshot())
			return actionErr("%s", err)
		}
		setErr := c.settings.Set(func(st *config.Settings) { st.SystemProxyPreference = true })
		c.mu.Lock()
		c.proxyOpGen++
		c.proxyActive = true
		c.mu.Unlock()
		c.emit(EventSettings, c.Settings())
		c.emit(EventState, c.Snapshot())
		c.toastSessionSync(msg)
		if setErr != nil {
			log.Printf("保存系统代理偏好失败：%v", setErr)
			return actionErr("系统代理已开启，但保存设置失败：%s", setErr)
		}
		return nil
	} else {
		msg, err := c.systemProxy.Disable()
		if err != nil {
			active := c.systemProxy.IsEnabled(s.MixedPort)
			c.mu.Lock()
			c.proxyOpGen++
			c.proxyActive = active
			c.mu.Unlock()
			if !active {
				if serr := c.settings.Set(func(st *config.Settings) { st.SystemProxyPreference = false }); serr != nil {
					log.Printf("保存系统代理偏好失败：%v", serr)
				}
				c.emit(EventSettings, c.Settings())
			}
			c.emit(EventState, c.Snapshot())
			return actionErr("%s", err)
		}
		setErr := c.settings.Set(func(st *config.Settings) { st.SystemProxyPreference = false })
		c.mu.Lock()
		c.proxyOpGen++
		c.proxyActive = false
		c.mu.Unlock()
		c.emit(EventSettings, c.Settings())
		c.emit(EventState, c.Snapshot())
		c.toastSessionSync(msg)
		if setErr != nil {
			log.Printf("保存系统代理偏好失败：%v", setErr)
			return actionErr("系统代理已关闭，但保存设置失败：%s", setErr)
		}
		return nil
	}
}

// SetTUN toggles TUN mode and restarts the core when necessary. Enabling TUN
// while the core is stopped also starts the core, so the tray checkbox always
// reflects a real TUN device instead of a stored preference.
func (c *Controller) SetTUN(enabled bool) error {
	if enabled {
		if _, err := c.core.Binary(); err != nil {
			return actionErr("未找到 mihomo 内核，请先在设置页按 i 安装")
		}
		if !c.core.NetAdminAvailable() {
			return actionErr("TUN 模式需要 CAP_NET_ADMIN/CAP_NET_RAW 权限，请在设置页按 y 授权，或以 root 运行")
		}
	}
	c.mu.RLock()
	wasRunning := c.state == StateRunning
	c.mu.RUnlock()
	old := c.settings.Snapshot()
	if err := c.applyRestartSetting(func(s *config.Settings) { s.TUN = enabled }); err != nil {
		return err
	}
	if enabled && !wasRunning {
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		defer cancel()
		if err := c.Start(ctx); err != nil {
			_ = c.settings.Set(func(st *config.Settings) { st.TUN = old.TUN })
			c.emit(EventSettings, c.Settings())
			c.emit(EventState, c.Snapshot())
			return actionErr("TUN 启动失败，已恢复原设置：%s", err)
		}
	}
	return nil
}

// SetTUNStack selects the TUN stack (mixed/gvisor/system).
func (c *Controller) SetTUNStack(stack string) error {
	switch stack {
	case "mixed", "gvisor", "system":
	default:
		return actionErr("未知 TUN 栈 %q", stack)
	}
	if !c.settings.Snapshot().TUN {
		if err := c.settings.Set(func(s *config.Settings) { s.TUNStack = stack }); err != nil {
			return err
		}
		c.emit(EventSettings, c.Settings())
		c.emit(EventState, c.Snapshot())
		return nil
	}
	return c.applyRestartSetting(func(s *config.Settings) { s.TUNStack = stack })
}

// SetAllowLAN toggles LAN access.
func (c *Controller) SetAllowLAN(enabled bool) error {
	return c.applyRestartSetting(func(s *config.Settings) { s.AllowLAN = enabled })
}

// SetIPv6 toggles IPv6.
func (c *Controller) SetIPv6(enabled bool) error {
	return c.applyRestartSetting(func(s *config.Settings) { s.IPv6 = enabled })
}

func (c *Controller) applyRestartSetting(fn func(*config.Settings)) error {
	old := c.settings.Snapshot()
	if err := c.settings.Set(fn); err != nil {
		return err
	}
	next := c.settings.Snapshot()
	c.emit(EventSettings, next)
	c.emit(EventState, c.Snapshot())
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if !running || !config.RestartRequired(old, next) {
		return nil
	}
	if err := c.Restart(context.Background()); err != nil {
		// The new value could not be applied (missing TUN capability, busy
		// port, invalid core path...). Roll it back and bring the previous
		// working configuration back up instead of leaving a stored setting
		// that claims something the core is not doing.
		_ = c.settings.Set(func(st *config.Settings) { *st = old })
		c.emit(EventSettings, c.Settings())
		c.emit(EventState, c.Snapshot())
		if rerr := c.Restart(context.Background()); rerr != nil {
			return actionErr("应用设置失败：%s；恢复原设置也失败：%s", err, rerr)
		}
		return actionErr("应用设置失败，已恢复原设置：%s", err)
	}
	return nil
}

// ApplySettings persists changes and reports whether a restart is required.
func (c *Controller) ApplySettings(fn func(*config.Settings)) (bool, error) {
	old := c.settings.Snapshot()
	if err := c.settings.Set(fn); err != nil {
		return false, err
	}
	next := c.settings.Snapshot()
	restart := config.RestartRequired(old, next)
	if old.Mode != next.Mode {
		c.mu.RLock()
		running := c.state == StateRunning
		c.mu.RUnlock()
		if running {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			err := c.core.API().SetMode(ctx, next.Mode)
			cancel()
			if err != nil {
				return restart, actionErr("切换模式失败：%s", err)
			}
		}
	}
	c.emit(EventSettings, next)
	c.emit(EventState, c.Snapshot())
	return restart, nil
}

// SetAutostart enables or disables the desktop autostart entry.
func (c *Controller) SetAutostart(enabled bool, execPath string) error {
	if err := system.SetAutostart(enabled, execPath); err != nil {
		return actionErr("设置开机启动失败：%s", err)
	}
	if err := c.settings.Set(func(s *config.Settings) { s.AutoStart = enabled }); err != nil {
		return err
	}
	c.emit(EventSettings, c.Settings())
	return nil
}

// RefreshCoreInfo updates the cached version and capability flags.
func (c *Controller) refreshCoreInfo(ctx context.Context) {
	binary, err := c.core.Binary()
	installed := err == nil
	version := ""
	if installed {
		version = c.core.Version(ctx, false)
	}
	netAdmin := false
	if installed {
		netAdmin = c.core.NetAdminAvailable()
	}
	c.mu.Lock()
	c.coreVersion = version
	c.corePath = binary
	c.coreInstalled = installed
	c.netAdmin = netAdmin
	c.mu.Unlock()
	c.emit(EventSettings, c.Settings())
	c.emit(EventState, c.Snapshot())
}

// RefreshCoreInfo forces a version refresh.
func (c *Controller) RefreshCoreInfo() {
	c.refreshCoreInfo(context.Background())
}

func (c *Controller) disableSystemProxy(notify bool) bool {
	port := c.settings.Snapshot().MixedPort
	if !c.systemProxy.IsEnabled(port) && !c.systemProxy.NeedsCleanup() {
		return false
	}
	msg, err := c.systemProxy.Disable()
	if err != nil {
		log.Printf("关闭系统代理失败：%v", err)
		if notify {
			c.toast("error", "关闭系统代理失败："+err.Error())
		}
		return c.systemProxy.IsEnabled(port)
	}
	if notify {
		c.toastSessionSync(msg)
	}
	return false
}

func (c *Controller) onCoreExit(code int, err error) {
	c.opMu.Lock()
	c.mu.Lock()
	if c.shuttingDown || c.state != StateRunning {
		c.mu.Unlock()
		c.opMu.Unlock()
		return
	}
	c.mu.Unlock()
	if c.core.Running() {
		c.opMu.Unlock()
		return
	}
	c.stopStreams()
	proxyActive := c.disableSystemProxy(true)
	tail := c.core.LogTail(6)
	msg := fmt.Sprintf("mihomo 内核意外退出（代码 %d）", code)
	if err != nil {
		msg += "：" + err.Error()
	}
	if tail != "" {
		msg += "\n" + tail
	}
	c.mu.Lock()
	c.proxyOpGen++
	c.state = StateError
	c.lastErr = msg
	c.startedAt = time.Time{}
	c.proxyActive = proxyActive
	c.mu.Unlock()
	c.emit(EventState, c.Snapshot())
	c.emit(EventSettings, c.Settings())
	c.toast("error", msg)
	c.opMu.Unlock()
	system.Notify("Kitten Meta 内核已退出", "请检查日志或重新启动")
}

func (c *Controller) startStreams(s config.Settings) {
	c.stopStreams()
	ctx, cancel := context.WithCancel(context.Background())
	c.streamCancel = cancel
	c.wsTraffic = mihomo.NewWSClient(s.APIPort, s.APISecret, "/traffic", c.onTraffic)
	c.wsLogs = mihomo.NewWSClient(s.APIPort, s.APISecret, "/logs?level="+s.LogLevel, c.onLog)
	c.wsTraffic.Start(ctx)
	c.wsLogs.Start(ctx)
}

func (c *Controller) stopStreams() {
	if c.streamCancel != nil {
		c.streamCancel()
		c.streamCancel = nil
	}
	if c.wsTraffic != nil {
		c.wsTraffic.Stop()
		c.wsTraffic = nil
	}
	if c.wsLogs != nil {
		c.wsLogs.Stop()
		c.wsLogs = nil
	}
}

func (c *Controller) onTraffic(data []byte) {
	t, ok := mihomo.ParseTraffic(data)
	if !ok {
		return
	}
	now := time.Now()
	c.mu.Lock()
	c.metrics.Up = max64(0, t.Up)
	c.metrics.Down = max64(0, t.Down)
	if t.UpTotal > 0 {
		c.metrics.UpTotal = t.UpTotal
	}
	if t.DownTotal > 0 {
		c.metrics.DownTotal = t.DownTotal
	}
	c.metrics.UpdatedAt = now
	c.wsTrafficActive = true
	c.lastTrafficAt = now
	c.history = appendBounded(c.history, Sample{At: now, Up: c.metrics.Up, Down: c.metrics.Down}, historyLimit)
	m := c.metrics
	c.mu.Unlock()
	if c.tuiConnected.Load() {
		c.emit(EventTraffic, m)
	}
}

func (c *Controller) seedCoreLogs() {
	tail := c.core.LogTail(24)
	if tail == "" {
		return
	}
	now := time.Now()
	var entries []LogEntry
	for _, line := range strings.Split(tail, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "=====") {
			continue
		}
		level := "info"
		for _, candidate := range []string{"error", "warning", "debug"} {
			if strings.Contains(strings.ToLower(line), "level="+candidate) {
				level = candidate
				break
			}
		}
		payload := line
		if i := strings.Index(line, "msg="); i >= 0 {
			raw := line[i+4:]
			if end := strings.LastIndex(raw, "\""); end > 0 {
				raw = raw[:end+1]
			}
			if decoded, err := strconv.Unquote(raw); err == nil {
				payload = decoded
			}
		}
		entries = append(entries, LogEntry{At: now, Level: level, Payload: payload})
	}
	if len(entries) == 0 {
		return
	}
	limit := c.logLimit()
	c.mu.Lock()
	for _, e := range entries {
		c.logs = appendBounded(c.logs, e, limit)
	}
	c.mu.Unlock()
	if c.tuiConnected.Load() {
		for _, e := range entries {
			c.emit(EventLog, e)
		}
	}
}

func (c *Controller) onLog(data []byte) {
	l, ok := mihomo.ParseLog(data)
	if !ok {
		return
	}
	entry := LogEntry{At: time.Now(), Level: strings.ToLower(l.Type), Payload: l.Payload}
	limit := c.logLimit()
	c.mu.Lock()
	c.logs = appendBounded(c.logs, entry, limit)
	c.mu.Unlock()
	if c.tuiConnected.Load() {
		c.emit(EventLog, entry)
	}
}

func (c *Controller) logLimit() int {
	if c.tuiConnected.Load() {
		return activeLogCap
	}
	return idleLogCap
}

func appendBounded[T any](s []T, item T, limit int) []T {
	if limit <= 0 {
		return nil
	}
	if len(s) < limit {
		return append(s, item)
	}
	drop := len(s) - limit + 1
	copy(s, s[drop:])
	n := len(s) - drop
	clear(s[n:])
	return append(s[:n], item)
}

func trimBounded[T any](s []T, limit int) []T {
	if len(s) <= limit {
		return s
	}
	if limit <= 0 {
		return nil
	}
	out := make([]T, limit)
	copy(out, s[len(s)-limit:])
	return out
}

func releaseUnusedMemory() {
	runtime.GC()
	debug.FreeOSMemory()
}

// ClearLogs empties the log ring.
func (c *Controller) ClearLogs() {
	c.mu.Lock()
	c.logs = nil
	c.mu.Unlock()
	c.emit(EventLogsCleared, nil)
}

// ExportLogs writes the log ring to path.
func (c *Controller) ExportLogs(path string) error {
	logs := c.Logs()
	var b strings.Builder
	for _, e := range logs {
		fmt.Fprintf(&b, "%s [%s] %s\n", e.At.Format("15:04:05"), e.Level, e.Payload)
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func extractGroupOrder(data map[string]any) map[string]int {
	order := map[string]int{}
	raw, _ := data["proxy-groups"].([]any)
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name == "" {
			continue
		}
		if _, exists := order[name]; !exists {
			order[name] = len(order)
		}
	}
	return order
}

func sortedGroups(proxies map[string]mihomo.Proxy) []string {
	return sortedGroupsWithOrder(proxies, nil)
}

func sortedGroupsWithOrder(proxies map[string]mihomo.Proxy, configOrder map[string]int) []string {
	var groups []string
	for name, p := range proxies {
		if p.IsGroup() {
			groups = append(groups, name)
		}
	}
	globalPos := map[string]int{}
	if g, ok := proxies["GLOBAL"]; ok {
		for i, name := range g.All {
			if _, exists := globalPos[name]; !exists {
				globalPos[name] = i
			}
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		if a == "GLOBAL" || b == "GLOBAL" {
			return a != "GLOBAL"
		}
		if len(configOrder) > 0 {
			ai, aInCfg := configOrder[a]
			bi, bInCfg := configOrder[b]
			if aInCfg != bInCfg {
				return aInCfg
			}
			if aInCfg && ai != bi {
				return ai < bi
			}
		}
		ra, rb := groupRank(a, proxies[a]), groupRank(b, proxies[b])
		if ra != rb {
			return ra < rb
		}
		ag, aInGlobal := globalPos[a]
		bg, bInGlobal := globalPos[b]
		if aInGlobal != bInGlobal {
			return aInGlobal
		}
		if aInGlobal && ag != bg {
			return ag < bg
		}
		return a < b
	})
	return groups
}

func groupRank(name string, p mihomo.Proxy) int {
	if name == "GLOBAL" {
		return 100
	}
	// Prefer the main manual selector, then any other selector. A group whose
	// *name* contains "选择" is not necessarily manual (e.g. "自动选择" is a
	// URLTest group), so never rank by name before type.
	if p.Type == "Selector" {
		if strings.Contains(name, "节点选择") || strings.Contains(name, "选择节点") {
			return 0
		}
		return 1
	}
	switch p.Type {
	case "URLTest":
		return 2
	case "Fallback":
		return 3
	case "LoadBalance":
		return 4
	default:
		return 5
	}
}

// pickCurrentProxy chooses the most useful group for status display.
func pickCurrentProxy(proxies map[string]mihomo.Proxy) (string, string) {
	type candidate struct {
		rank  int
		group string
		node  string
	}
	var list []candidate
	for name, p := range proxies {
		if name == "GLOBAL" || !p.IsGroup() || p.Now == "" {
			continue
		}
		list = append(list, candidate{rank: groupRank(name, p), group: name, node: p.Now})
	}
	if len(list) > 0 {
		sort.Slice(list, func(i, j int) bool {
			if list[i].rank != list[j].rank {
				return list[i].rank < list[j].rank
			}
			return list[i].group < list[j].group
		})
		return list[0].group, list[0].node
	}
	if g, ok := proxies["GLOBAL"]; ok && g.Now != "" {
		return "GLOBAL", g.Now
	}
	return "", ""
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// IsRunning reports whether the core is running.
func (c *Controller) IsRunning() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state == StateRunning
}

// LastError returns the last user-facing error.
func (c *Controller) LastError() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastErr
}

// Backend exposes the system proxy backend for tests and the settings page.
func (c *Controller) Backend() system.ProxyBackend { return c.systemProxy.Backend() }

// ErrNotRunning is returned by actions that require a live core.
var ErrNotRunning = errors.New("内核未运行")
