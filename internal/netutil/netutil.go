// Package netutil contains HTTP helpers that never accidentally inherit a
// stale system proxy unless explicitly asked to.
package netutil

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/sanweiya/kitten-meta/internal/version"
)

// Response is a fully buffered HTTP response.
type Response struct {
	Body       []byte
	Header     http.Header
	StatusCode int
	FinalURL   string
}

// FetchText fetches a URL and returns its body and headers. It first tries a
// direct connection, then a local mihomo mixed port when proxyPort > 0, and
// finally the environment proxy (if one is configured).
func FetchText(ctx context.Context, rawURL string, headers map[string]string, proxyPort int, maxBytes int64) (string, http.Header, error) {
	resp, err := Fetch(ctx, rawURL, headers, proxyPort, maxBytes)
	if err != nil {
		return "", nil, err
	}
	return string(resp.Body), resp.Header, nil
}

// Fetch downloads a URL with a bounded body.
func Fetch(ctx context.Context, rawURL string, headers map[string]string, proxyPort int, maxBytes int64) (*Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("仅支持有效的 http/https 链接")
	}
	if maxBytes <= 0 {
		maxBytes = 32 << 20
	}
	type attempt struct {
		name  string
		proxy string
	}
	var attempts []attempt
	for _, ep := range proxyEndpoints(proxyPort, u) {
		attempts = append(attempts, attempt{name: ep.name, proxy: ep.proxy})
	}

	var errs []string
	for _, a := range attempts {
		client := newClient(a.proxy, 45*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if req.Header.Get("User-Agent") == "" {
			req.Header.Set("User-Agent", version.UserAgent)
		}
		if req.Header.Get("Accept") == "" {
			req.Header.Set("Accept", "*/*")
		}
		resp, err := client.Do(req)
		if err != nil {
			client.CloseIdleConnections()
			errs = append(errs, fmt.Sprintf("%s: %s", a.name, friendlyErr(err)))
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		_ = resp.Body.Close()
		client.CloseIdleConnections()
		if readErr != nil {
			errs = append(errs, fmt.Sprintf("%s: %s", a.name, friendlyErr(readErr)))
			continue
		}
		if int64(len(body)) > maxBytes {
			errs = append(errs, fmt.Sprintf("%s: 响应超过 %d MB", a.name, maxBytes>>20))
			continue
		}
		if resp.StatusCode >= 400 {
			errs = append(errs, fmt.Sprintf("%s: HTTP %d", a.name, resp.StatusCode))
			continue
		}
		return &Response{
			Body:       body,
			Header:     resp.Header.Clone(),
			StatusCode: resp.StatusCode,
			FinalURL:   resp.Request.URL.String(),
		}, nil
	}
	if len(errs) == 0 {
		errs = append(errs, "没有可用的连接方式")
	}
	return nil, fmt.Errorf("网络请求失败：%s", strings.Join(unique(errs), "；"))
}

// Download streams a URL into memory with progress callbacks. It uses the same
// fallback policy as Fetch.
func Download(ctx context.Context, rawURL string, proxyPort int, maxBytes int64, progress func(done, total int64)) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("仅支持有效的 http/https 下载链接")
	}
	if maxBytes <= 0 {
		maxBytes = 256 << 20
	}
	var attempts []string
	for _, ep := range proxyEndpoints(proxyPort, u) {
		attempts = append(attempts, ep.proxy)
	}
	var last error
	for _, proxy := range attempts {
		last = nil
		client := newClient(proxy, 5*time.Minute)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", version.UserAgent)
		resp, err := client.Do(req)
		if err != nil {
			client.CloseIdleConnections()
			last = err
			continue
		}
		if resp.StatusCode >= 400 {
			_ = resp.Body.Close()
			client.CloseIdleConnections()
			last = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		total := resp.ContentLength
		var buf bytes.Buffer
		if total > 0 {
			buf.Grow(int(min64(total, min64(maxBytes, 8<<20))))
		} else {
			buf.Grow(64 * 1024)
		}
		done := int64(0)
		chunk := make([]byte, 64*1024)
		for {
			n, err := resp.Body.Read(chunk)
			if n > 0 {
				done += int64(n)
				if done > maxBytes {
					_ = resp.Body.Close()
					client.CloseIdleConnections()
					return nil, fmt.Errorf("下载内容超过 %d MB", maxBytes>>20)
				}
				buf.Write(chunk[:n])
				if progress != nil {
					progress(done, total)
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				last = err
				break
			}
		}
		_ = resp.Body.Close()
		client.CloseIdleConnections()
		if last == nil {
			return buf.Bytes(), nil
		}
	}
	if last == nil {
		last = fmt.Errorf("下载失败")
	}
	return nil, last
}

// proxyEndpoints orders connection attempts. When a local mihomo core is
// running it is the natural first choice; otherwise common local proxy ports
// (for example an existing FlClash/Mihomo installation) are tried before
// direct, because GitHub and many subscription hosts are unreachable directly
// in mainland China. Loopback URLs always go direct first.
type proxyEndpoint struct {
	name  string
	proxy string
}

func proxyEndpoints(proxyPort int, u *url.URL) []proxyEndpoint {
	seen := map[string]bool{}
	var out []proxyEndpoint
	add := func(name, proxy string) {
		key := proxy
		if key == "" {
			key = "__direct__"
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, proxyEndpoint{name: name, proxy: proxy})
	}
	loopback := isLoopbackHost(u.Hostname())
	if loopback {
		add("direct", "")
	}
	if proxyPort > 0 {
		add("mihomo", fmt.Sprintf("http://127.0.0.1:%d", proxyPort))
	}
	for _, port := range []int{7890, 7897, 7898, 7899, 1080} {
		add(fmt.Sprintf("local-%d", port), fmt.Sprintf("http://127.0.0.1:%d", port))
	}
	if !loopback {
		add("direct", "")
	}
	if env := envProxy(); env != "" {
		add("environment", env)
	}
	return out
}

func isLoopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if host == "localhost" || host == "::1" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// GitHubLatestRelease fetches the latest release JSON for a repository.
func GitHubLatestRelease(ctx context.Context, repo string, proxyPort int) (map[string]any, error) {
	text, _, err := FetchText(ctx, "https://api.github.com/repos/"+repo+"/releases/latest", map[string]string{
		"Accept": "application/vnd.github+json",
	}, proxyPort, 8<<20)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(text), &data); err != nil {
		return nil, fmt.Errorf("GitHub 返回了无效数据：%w", err)
	}
	return data, nil
}

func newClient(proxy string, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	if proxy != "" {
		if pu, err := url.Parse(proxy); err == nil {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: transport, Timeout: timeout}
}

func envProxy() string {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" && v != "none" {
			return v
		}
	}
	return ""
}

func friendlyErr(err error) string {
	if err == nil {
		return ""
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "超时"
	}
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && i+2 < len(s) {
		return s[i+2:]
	}
	return s
}

func unique(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func min64(a, b int64) int64 {
	if a < 0 {
		return b
	}
	if a < b {
		return a
	}
	return b
}
