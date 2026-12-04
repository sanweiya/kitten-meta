package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Client is the tray side of the socket protocol.
type Client struct {
	path string

	mu      sync.Mutex
	writeMu sync.Mutex
	conn    net.Conn
	onState func(State)
	onGone  func()
	cancel  context.CancelFunc
	done    chan struct{}
	started bool

	pending map[int64]chan ackResult
	nextID  atomic.Int64
}

type ackResult struct {
	result json.RawMessage
	err    error
}

// NewClient creates a reconnecting client.
func NewClient(path string, onState func(State), onGone func()) *Client {
	return &Client{path: path, onState: onState, onGone: onGone, done: make(chan struct{}), pending: map[int64]chan ackResult{}}
}

// Start begins connecting and reading state.
func (c *Client) Start(parent context.Context) {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	c.started = true
	c.mu.Unlock()
	go c.loop(ctx)
}

// Stop closes the connection and waits.
func (c *Client) Stop() {
	c.mu.Lock()
	cancel := c.cancel
	conn := c.conn
	started := c.started
	c.cancel = nil
	c.started = false
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	c.failPending(fmt.Errorf("托盘连接已关闭"))
	if started {
		select {
		case <-c.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *Client) loop(ctx context.Context) {
	defer close(c.done)
	backoff := 500 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", c.path)
		if err != nil {
			c.notifyGone()
			if !sleep(ctx, backoff) {
				return
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 500 * time.Millisecond
		c.mu.Lock()
		c.conn = conn
		c.mu.Unlock()
		enc := json.NewEncoder(conn)
		_ = enc.Encode(Envelope{Type: TypeHello})
		readErr := c.read(ctx, conn)
		c.mu.Lock()
		if c.conn == conn {
			c.conn = nil
		}
		c.mu.Unlock()
		_ = conn.Close()
		c.failPending(fmt.Errorf("后台服务连接已断开"))
		if ctx.Err() != nil {
			return
		}
		if readErr != nil {
			c.notifyGone()
		}
		if !sleep(ctx, backoff) {
			return
		}
	}
}

func (c *Client) read(ctx context.Context, conn net.Conn) error {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), 32<<20)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		var env Envelope
		if err := json.Unmarshal(scanner.Bytes(), &env); err != nil {
			continue
		}
		switch env.Type {
		case TypeState:
			if env.State != nil {
				c.mu.Lock()
				fn := c.onState
				c.mu.Unlock()
				if fn != nil {
					fn(*env.State)
				}
			}
		case TypeAck:
			c.mu.Lock()
			ch := c.pending[env.ID]
			delete(c.pending, env.ID)
			c.mu.Unlock()
			if ch != nil {
				if env.Error != "" {
					ch <- ackResult{err: fmt.Errorf("%s", env.Error)}
				} else {
					ch <- ackResult{result: env.Result}
				}
			}
		}
	}
	return scanner.Err()
}

// Send transmits a fire-and-forget command if connected.
func (c *Client) Send(command string, args map[string]any) error {
	id := c.nextID.Add(1)
	return c.writeEnvelope(Envelope{Type: TypeCmd, ID: id, Command: command, Args: args})
}

// Call transmits a command and waits for its acknowledgement.
func (c *Client) Call(ctx context.Context, command string, args map[string]any, out any) error {
	id := c.nextID.Add(1)
	ch := make(chan ackResult, 1)
	c.mu.Lock()
	if c.conn == nil {
		c.mu.Unlock()
		return fmt.Errorf("尚未连接到 Kitten Meta")
	}
	if c.pending == nil {
		c.pending = map[int64]chan ackResult{}
	}
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.writeEnvelope(Envelope{Type: TypeCmd, ID: id, Command: command, Args: args}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if out != nil && len(res.result) > 0 && string(res.result) != "null" {
			if err := json.Unmarshal(res.result, out); err != nil {
				return fmt.Errorf("解析后台响应失败：%w", err)
			}
		}
		return nil
	}
}

func (c *Client) writeEnvelope(env Envelope) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("尚未连接到 Kitten Meta")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	enc := json.NewEncoder(conn)
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return enc.Encode(env)
}

func (c *Client) failPending(err error) {
	c.mu.Lock()
	pending := c.pending
	c.pending = map[int64]chan ackResult{}
	c.mu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- ackResult{err: err}:
		default:
		}
	}
}

// Connected reports whether a socket is currently established.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

func (c *Client) notifyGone() {
	c.mu.Lock()
	fn := c.onGone
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
