package mihomo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WSClient is a reconnecting mihomo WebSocket subscription.
type WSClient struct {
	url     string
	headers http.Header
	onData  func([]byte)
	name    string

	mu     sync.Mutex
	conn   *websocket.Conn
	cancel context.CancelFunc
	done   chan struct{}
}

// NewWSClient creates a client for a controller WebSocket endpoint.
func NewWSClient(port int, secret, path string, onData func([]byte)) *WSClient {
	headers := http.Header{}
	if secret != "" {
		headers.Set("Authorization", "Bearer "+secret)
	}
	return &WSClient{
		url:     fmt.Sprintf("ws://127.0.0.1:%d%s", port, path),
		headers: headers,
		onData:  onData,
		name:    path,
	}
}

// Start launches the reconnect loop.
func (w *WSClient) Start(parent context.Context) {
	w.mu.Lock()
	if w.cancel != nil {
		w.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel
	w.done = make(chan struct{})
	w.mu.Unlock()
	go w.loop(ctx)
}

// Stop closes the subscription and waits for the loop.
func (w *WSClient) Stop() {
	w.mu.Lock()
	cancel := w.cancel
	conn := w.conn
	done := w.done
	w.cancel = nil
	w.conn = nil
	w.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	if conn != nil {
		_ = conn.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (w *WSClient) loop(ctx context.Context) {
	defer close(w.done)
	backoff := 500 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		dialer := &websocket.Dialer{
			Proxy:            nil,
			HandshakeTimeout: 10 * time.Second,
		}
		conn, _, err := dialer.DialContext(ctx, w.url, w.headers)
		if err != nil {
			if !sleepCtx(ctx, backoff) {
				return
			}
			if backoff < 10*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 500 * time.Millisecond
		w.mu.Lock()
		w.conn = conn
		w.mu.Unlock()
		readErr := w.readLoop(ctx, conn)
		_ = conn.Close()
		w.mu.Lock()
		if w.conn == conn {
			w.conn = nil
		}
		w.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if readErr != nil && !sleepCtx(ctx, backoff) {
			return
		}
	}
}

func (w *WSClient) readLoop(ctx context.Context, conn *websocket.Conn) error {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second))
			}
		}
	}()
	for {
		if ctx.Err() != nil {
			return nil
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		if w.onData != nil {
			w.onData(data)
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// ParseTraffic decodes a traffic frame.
func ParseTraffic(data []byte) (Traffic, bool) {
	var t Traffic
	if err := json.Unmarshal(data, &t); err != nil {
		return Traffic{}, false
	}
	return t, true
}

// ParseLog decodes a log frame.
func ParseLog(data []byte) (Log, bool) {
	var l Log
	if err := json.Unmarshal(data, &l); err != nil {
		return Log{}, false
	}
	return l, true
}
