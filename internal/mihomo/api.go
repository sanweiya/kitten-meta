// Package mihomo is a small typed client for the mihomo external controller.
package mihomo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// APIError is returned for non-2xx responses or transport failures.
type APIError struct {
	Message string
	Status  int
}

func (e *APIError) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
	}
	return e.Message
}

// Client talks to the mihomo REST API on loopback.
type Client struct {
	host   string
	port   int
	secret string
	http   *http.Client
}

// NewClient creates a client for 127.0.0.1:port.
func NewClient(port int, secret string) *Client {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}
	return &Client{
		host:   "127.0.0.1",
		port:   port,
		secret: secret,
		http:   &http.Client{Transport: transport, Timeout: 12 * time.Second},
	}
}

// BaseURL is the controller root URL.
func (c *Client) BaseURL() string { return fmt.Sprintf("http://%s:%d", c.host, c.port) }

func (c *Client) doRequest(ctx context.Context, method, path string, query url.Values, body any, timeout time.Duration) (*http.Response, context.CancelFunc, error) {
	u := c.BaseURL() + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, func() {}, err
		}
		reader = bytes.NewReader(data)
	}
	reqCtx := ctx
	cancel := func() {}
	if timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, u, reader)
	if err != nil {
		cancel()
		return nil, func() {}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "KittenMeta/0.1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		cancel()
		return nil, func() {}, &APIError{Message: "无法连接 mihomo 控制器：" + friendlyTransport(err)}
	}
	return resp, cancel, nil
}

func readAPIError(resp *http.Response) error {
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return &APIError{Message: "读取控制器响应失败：" + err.Error(), Status: resp.StatusCode}
	}
	msg := strings.TrimSpace(string(data))
	var payload map[string]any
	if json.Unmarshal(data, &payload) == nil {
		if s, ok := payload["message"].(string); ok && s != "" {
			msg = s
		}
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &APIError{Message: msg, Status: resp.StatusCode}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, timeout time.Duration) ([]byte, error) {
	resp, cancel, err := c.doRequest(ctx, method, path, query, body, timeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, readAPIError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, &APIError{Message: "读取控制器响应失败：" + err.Error()}
	}
	return data, nil
}

func (c *Client) doDecode(ctx context.Context, method, path string, query url.Values, body any, timeout time.Duration, out any, invalidMsg string) error {
	resp, cancel, err := c.doRequest(ctx, method, path, query, body, timeout)
	if err != nil {
		return err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readAPIError(resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out); err != nil {
		if invalidMsg != "" {
			return &APIError{Message: invalidMsg}
		}
		return &APIError{Message: "读取控制器响应失败：" + err.Error()}
	}
	return nil
}

// Version returns the controller version payload.
func (c *Client) Version(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.doDecode(ctx, http.MethodGet, "/version", nil, nil, 3*time.Second, &out, "控制器返回了无效的版本数据"); err != nil {
		return nil, err
	}
	return out, nil
}

// Configs returns the running configuration.
func (c *Client) Configs(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.doDecode(ctx, http.MethodGet, "/configs", nil, nil, 0, &out, "控制器返回了无效的配置数据"); err != nil {
		return nil, err
	}
	return out, nil
}

// PatchConfigs hot-updates controller settings.
func (c *Client) PatchConfigs(ctx context.Context, values map[string]any) error {
	_, err := c.do(ctx, http.MethodPatch, "/configs", nil, values, 0)
	return err
}

// SetMode switches rule/global/direct mode.
func (c *Client) SetMode(ctx context.Context, mode string) error {
	return c.PatchConfigs(ctx, map[string]any{"mode": mode})
}

// Proxies returns the proxy table keyed by name.
func (c *Client) Proxies(ctx context.Context) (map[string]Proxy, error) {
	var payload struct {
		Proxies map[string]Proxy `json:"proxies"`
	}
	if err := c.doDecode(ctx, http.MethodGet, "/proxies", nil, nil, 0, &payload, "控制器返回了无效的代理数据"); err != nil {
		return nil, err
	}
	if payload.Proxies == nil {
		payload.Proxies = map[string]Proxy{}
	}
	for name, p := range payload.Proxies {
		if p.Name == "" {
			p.Name = name
			payload.Proxies[name] = p
		}
	}
	return payload.Proxies, nil
}

// Select chooses a node inside a selector group.
func (c *Client) Select(ctx context.Context, group, name string) error {
	_, err := c.do(ctx, http.MethodPut, "/proxies/"+url.PathEscape(group), nil, map[string]string{"name": name}, 0)
	return err
}

// Delay measures one proxy and returns milliseconds (0 means unavailable).
func (c *Client) Delay(ctx context.Context, name, testURL string, timeoutMS int) (int, error) {
	q := url.Values{"url": {testURL}, "timeout": {strconv.Itoa(timeoutMS)}}
	data, err := c.do(ctx, http.MethodGet, "/proxies/"+url.PathEscape(name)+"/delay", q, nil, time.Duration(timeoutMS+4000)*time.Millisecond)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.Status == 408 || apiErr.Status == 504) {
			return 0, nil
		}
		return 0, err
	}
	var payload struct {
		Delay int `json:"delay"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return 0, nil
	}
	if payload.Delay < 0 {
		payload.Delay = 0
	}
	return payload.Delay, nil
}

// GroupDelay measures every node in a group.
func (c *Client) GroupDelay(ctx context.Context, group, testURL string, timeoutMS int) (map[string]int, error) {
	q := url.Values{"url": {testURL}, "timeout": {strconv.Itoa(timeoutMS)}}
	data, err := c.do(ctx, http.MethodGet, "/group/"+url.PathEscape(group)+"/delay", q, nil, time.Duration(timeoutMS+6000)*time.Millisecond)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.Status == 408 || apiErr.Status == 504) {
			return map[string]int{}, nil
		}
		return nil, err
	}
	out := map[string]int{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, &APIError{Message: "控制器返回了无效的延迟数据"}
	}
	return out, nil
}

// Healthcheck triggers a provider or group health check.
func (c *Client) Healthcheck(ctx context.Context, name string) error {
	_, err := c.do(ctx, http.MethodGet, "/proxies/"+url.PathEscape(name)+"/healthcheck", nil, nil, 0)
	return err
}

// Connections returns the live connection table and totals.
func (c *Client) Connections(ctx context.Context) (*Connections, error) {
	var out Connections
	if err := c.doDecode(ctx, http.MethodGet, "/connections", nil, nil, 0, &out, "控制器返回了无效的连接数据"); err != nil {
		return nil, err
	}
	return &out, nil
}

// CloseConnection closes one connection.
func (c *Client) CloseConnection(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, "/connections/"+url.PathEscape(id), nil, nil, 0)
	return err
}

// CloseAllConnections closes every live connection.
func (c *Client) CloseAllConnections(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodDelete, "/connections", nil, nil, 0)
	return err
}

// Rules returns the active rule list.
func (c *Client) Rules(ctx context.Context) ([]Rule, error) {
	var payload struct {
		Rules []Rule `json:"rules"`
	}
	if err := c.doDecode(ctx, http.MethodGet, "/rules", nil, nil, 0, &payload, "控制器返回了无效的规则数据"); err != nil {
		return nil, err
	}
	return payload.Rules, nil
}

// ProxyProviders returns provider state.
func (c *Client) ProxyProviders(ctx context.Context) (map[string]any, error) {
	var payload struct {
		Providers map[string]any `json:"providers"`
	}
	if err := c.doDecode(ctx, http.MethodGet, "/providers/proxies", nil, nil, 0, &payload, "控制器返回了无效的代理提供者数据"); err != nil {
		return nil, err
	}
	return payload.Providers, nil
}

// UpdateProxyProvider refreshes a provider.
func (c *Client) UpdateProxyProvider(ctx context.Context, name string) error {
	_, err := c.do(ctx, http.MethodPut, "/providers/proxies/"+url.PathEscape(name), nil, nil, 0)
	return err
}

// IsAlive performs a cheap version probe.
func (c *Client) IsAlive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := c.Version(ctx)
	return err == nil
}

func friendlyTransport(err error) string {
	if err == nil {
		return ""
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "连接超时"
	}
	s := err.Error()
	if strings.Contains(s, "connection refused") {
		return "连接被拒绝"
	}
	return s
}
