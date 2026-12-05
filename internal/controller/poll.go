package controller

import (
	"context"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
)

func (c *Controller) loop(ctx context.Context) {
	defer close(c.loopDone)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	autoTicker := time.NewTicker(10 * time.Minute)
	defer autoTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.mu.RLock()
			running := c.state == StateRunning
			lastPoll, lastNode := c.lastPoll, c.lastNodePoll
			c.mu.RUnlock()
			if !running {
				continue
			}
			now := time.Now()
			tuiActive := c.tuiConnected.Load()
			connInterval := 30 * time.Second
			nodeInterval := 60 * time.Second
			if tuiActive {
				connInterval = 2 * time.Second
				nodeInterval = 8 * time.Second
			}
			if now.Sub(lastPoll) >= connInterval {
				c.mu.Lock()
				c.lastPoll = now
				c.mu.Unlock()
				go c.pollConnections()
			}
			if now.Sub(lastNode) >= nodeInterval {
				c.mu.Lock()
				c.lastNodePoll = now
				c.mu.Unlock()
				go c.pollNode()
			}
		case <-autoTicker.C:
			go c.maybeAutoUpdate()
		}
	}
}

func (c *Controller) pollConnections() {
	if c.core == nil {
		return
	}
	c.mu.RLock()
	if c.state != StateRunning {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	data, err := c.core.API().Connections(ctx)
	if err != nil {
		c.noteAPIFailure(err)
		return
	}
	now := time.Now()
	tuiActive := c.tuiConnected.Load()
	var conns []mihomo.Connection
	if tuiActive {
		conns = append([]mihomo.Connection(nil), data.Connections...)
	}
	c.mu.Lock()
	c.apiFailures = 0
	c.connections = conns
	c.metrics.Connections = len(data.Connections)
	c.metrics.Memory = data.Memory
	if c.metrics.Memory <= 0 {
		c.metrics.Memory = c.core.Memory()
	}
	if data.DownloadTotal > 0 {
		c.metrics.DownTotal = data.DownloadTotal
	}
	if data.UploadTotal > 0 {
		c.metrics.UpTotal = data.UploadTotal
	}
	// If the traffic WebSocket stopped delivering frames, fall back to
	// deriving rates from the connection totals instead of freezing the
	// last speed forever.
	if c.wsTrafficActive && !c.lastTrafficAt.IsZero() && now.Sub(c.lastTrafficAt) > 5*time.Second {
		c.wsTrafficActive = false
	}
	if !c.wsTrafficActive {
		if !c.lastTotalAt.IsZero() {
			elapsed := now.Sub(c.lastTotalAt).Seconds()
			if elapsed > 0.2 {
				down := data.DownloadTotal - c.lastDownTotal
				up := data.UploadTotal - c.lastUpTotal
				if down >= 0 {
					c.metrics.Down = int64(float64(down) / elapsed)
				}
				if up >= 0 {
					c.metrics.Up = int64(float64(up) / elapsed)
				}
				c.history = appendBounded(c.history, Sample{At: now, Up: c.metrics.Up, Down: c.metrics.Down}, historyLimit)
			}
		}
		c.lastDownTotal = data.DownloadTotal
		c.lastUpTotal = data.UploadTotal
		c.lastTotalAt = now
	}
	c.metrics.UpdatedAt = now
	m := c.metrics
	c.mu.Unlock()
	if tuiActive {
		c.emit(EventConnections, conns)
		c.emit(EventMetrics, m)
	}
}

func (c *Controller) noteAPIFailure(err error) {
	c.mu.Lock()
	c.apiFailures++
	failures := c.apiFailures
	c.mu.Unlock()
	if failures == 3 {
		c.toast("error", "与 mihomo 控制器的连接异常："+err.Error())
	}
}

func (c *Controller) pollNode() {
	if c.core == nil {
		return
	}
	c.mu.RLock()
	if c.state != StateRunning {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	proxies, err := c.core.API().Proxies(ctx)
	if err != nil {
		c.noteAPIFailure(err)
		return
	}
	c.storeProxies(proxies)
}

func (c *Controller) storeProxies(proxies map[string]mihomo.Proxy) {
	group, node := pickCurrentProxy(proxies)
	order := map[string][]string{}
	for name, p := range proxies {
		if p.IsGroup() {
			order[name] = append([]string(nil), p.All...)
		}
	}
	c.mu.Lock()
	c.proxies = proxies
	c.proxyOrder = order
	changed := group != c.currentGroup || node != c.currentNode
	c.currentGroup, c.currentNode = group, node
	c.mu.Unlock()
	if c.tuiConnected.Load() {
		c.emit(EventProxies, c.Proxies())
	}
	if changed {
		c.emit(EventNode, map[string]string{"group": group, "node": node})
		c.emit(EventState, c.Snapshot())
	}
}

// RefreshConnections fetches the connection table immediately.
func (c *Controller) RefreshConnections() {
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if !running {
		return
	}
	c.pollConnections()
}

// RefreshProxies fetches the proxy table immediately.
func (c *Controller) RefreshProxies() {
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if !running {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	proxies, err := c.core.API().Proxies(ctx)
	if err != nil {
		c.toast("error", "刷新代理失败："+err.Error())
		return
	}
	c.storeProxies(proxies)
}

// RefreshRules fetches rules immediately.
func (c *Controller) RefreshRules() {
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if !running {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rules, err := c.core.API().Rules(ctx)
	if err != nil {
		c.toast("error", "刷新规则失败："+err.Error())
		return
	}
	c.mu.Lock()
	c.rules = rules
	c.mu.Unlock()
	c.emit(EventRules, rules)
}

// SelectProxy switches the selected node in a group.
func (c *Controller) SelectProxy(group, name string) error {
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if !running {
		return ErrNotRunning
	}
	c.mu.RLock()
	current, known := c.proxies[group]
	c.mu.RUnlock()
	if known && current.IsGroup() && current.Type != "Selector" {
		return actionErr("「%s」是自动策略组，由内核选择节点，不能手动切换", group)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := c.core.API().Select(ctx, group, name); err != nil {
		return actionErr("切换节点失败：%s", err)
	}
	c.mu.Lock()
	if p, ok := c.proxies[group]; ok {
		p.Now = name
		c.proxies[group] = p
	}
	c.currentGroup, c.currentNode = group, name
	c.mu.Unlock()
	c.emit(EventProxies, c.Proxies())
	c.emit(EventNode, map[string]string{"group": group, "node": name})
	c.emit(EventState, c.Snapshot())
	return nil
}

// TestProxy measures one proxy and records the result.
func (c *Controller) TestProxy(name string) (int, error) {
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if !running {
		return 0, ErrNotRunning
	}
	s := c.settings.Snapshot()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(5000+6000)*time.Millisecond)
	defer cancel()
	delay, err := c.core.API().Delay(ctx, name, s.TestURL, 5000)
	if err != nil {
		return 0, actionErr("延迟测试失败：%s", err)
	}
	c.recordDelay(map[string]int{name: delay})
	return delay, nil
}

// TestGroup measures every node in a group.
func (c *Controller) TestGroup(group string) (map[string]int, error) {
	c.mu.RLock()
	running := c.state == StateRunning
	c.mu.RUnlock()
	if !running {
		return nil, ErrNotRunning
	}
	s := c.settings.Snapshot()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(5000+8000)*time.Millisecond)
	defer cancel()
	result, err := c.core.API().GroupDelay(ctx, group, s.TestURL, 5000)
	if err != nil {
		return nil, actionErr("延迟测试失败：%s", err)
	}
	// Mark group members absent from the response as timed out (0) so stale
	// positive latencies do not linger after a node becomes unreachable.
	c.mu.RLock()
	order := append([]string(nil), c.proxyOrder[group]...)
	for _, name := range order {
		if _, ok := result[name]; ok || name == "DIRECT" || name == "REJECT" {
			continue
		}
		if p, exists := c.proxies[name]; exists && !p.IsGroup() {
			result[name] = 0
		}
	}
	c.mu.RUnlock()
	c.recordDelay(result)
	return result, nil
}

func (c *Controller) recordDelay(delays map[string]int) {
	now := time.Now().Unix()
	c.mu.Lock()
	for name, delay := range delays {
		p, ok := c.proxies[name]
		if !ok {
			continue
		}
		p.History = appendBounded(p.History, mihomo.HistoryPoint{Time: time.Unix(now, 0).Format(time.RFC3339), Delay: delay}, 20)
		c.proxies[name] = p
	}
	c.mu.Unlock()
	c.emit(EventProxies, c.Proxies())
}

// CloseConnection closes one live connection.
func (c *Controller) CloseConnection(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := c.core.API().CloseConnection(ctx, id); err != nil {
		return actionErr("关闭连接失败：%s", err)
	}
	c.RefreshConnections()
	return nil
}

// CloseAllConnections closes every live connection.
func (c *Controller) CloseAllConnections() error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := c.core.API().CloseAllConnections(ctx); err != nil {
		return actionErr("断开连接失败：%s", err)
	}
	c.RefreshConnections()
	return nil
}

// UpdateProxyProvider refreshes a proxy provider.
func (c *Controller) UpdateProxyProvider(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := c.core.API().UpdateProxyProvider(ctx, name); err != nil {
		return actionErr("更新代理提供者失败：%s", err)
	}
	c.toast("success", "代理提供者已更新")
	c.RefreshProxies()
	return nil
}

// maybeAutoUpdate refreshes due subscriptions.
func (c *Controller) maybeAutoUpdate() {
	s := c.settings.Snapshot()
	if !s.AutoUpdateProfiles {
		return
	}
	if !c.updateMu.TryLock() {
		return
	}
	defer c.updateMu.Unlock()
	if time.Since(c.lastAutoUpdate) < 10*time.Minute {
		return
	}
	c.lastAutoUpdate = time.Now()
	due := c.profiles.DueForUpdate(s.UpdateIntervalHours)
	_ = c.settings.Set(func(st *config.Settings) { st.LastProfileUpdateAt = time.Now().Unix() })
	if len(due) == 0 {
		return
	}
	proxyPort := 0
	c.mu.RLock()
	if c.state == StateRunning {
		proxyPort = s.MixedPort
	}
	c.mu.RUnlock()
	current := c.profiles.CurrentID()
	updated := 0
	var errs []string
	for _, p := range due {
		if _, err := c.profiles.Update(p.ID, proxyPort); err != nil {
			errs = append(errs, p.Name+": "+err.Error())
			continue
		}
		updated++
	}
	c.emit(EventProfiles, c.Profiles())
	if updated > 0 {
		c.mu.RLock()
		running := c.state == StateRunning
		c.mu.RUnlock()
		if running {
			if _, ok := c.profiles.Get(current); ok {
				for _, p := range due {
					if p.ID == current {
						_ = c.Restart(context.Background())
						break
					}
				}
			}
		}
	}
	if len(errs) > 0 {
		c.toast("error", "部分订阅更新失败："+errs[0])
	}
}
