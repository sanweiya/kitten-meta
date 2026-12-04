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

type rpcResult struct {
	result json.RawMessage
	err    error
}

// RPCClient is the TUI-side request/response and event stream client.
type RPCClient struct {
	path string

	mu      sync.Mutex
	writeMu sync.Mutex
	conn    net.Conn
	pending map[int64]chan rpcResult
	nextID  atomic.Int64
	closed  bool
	onEvent func(Event)
	onGone  func()
	done    chan struct{}
}

// DialRPC connects to a daemon socket and starts the read loop.
func DialRPC(path string, onEvent func(Event), onGone func()) (*RPCClient, error) {
	conn, err := net.DialTimeout("unix", path, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("连接后台服务失败：%w", err)
	}
	c := &RPCClient{
		path:    path,
		conn:    conn,
		pending: map[int64]chan rpcResult{},
		onEvent: onEvent,
		onGone:  onGone,
		done:    make(chan struct{}),
	}
	if err := c.write(Envelope{Type: TypeHello, Role: "tui"}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	go c.readLoop()
	return c, nil
}

// Call invokes a daemon method and decodes its result into out (if non-nil).
func (c *RPCClient) Call(ctx context.Context, method string, args map[string]any, out any) error {
	id := c.nextID.Add(1)
	ch := make(chan rpcResult, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return fmt.Errorf("后台服务连接已关闭")
	}
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.write(Envelope{Type: TypeCmd, ID: id, Command: method, Args: args}); err != nil {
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
				return fmt.Errorf("解析后台服务响应失败：%w", err)
			}
		}
		return nil
	}
}

// Close closes the connection and fails pending calls.
func (c *RPCClient) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	conn := c.conn
	c.conn = nil
	pending := c.pending
	c.pending = map[int64]chan rpcResult{}
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	for _, ch := range pending {
		ch <- rpcResult{err: fmt.Errorf("后台服务连接已关闭")}
	}
}

func (c *RPCClient) write(env Envelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("后台服务连接已关闭")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err = conn.Write(append(data, '\n'))
	return err
}

func (c *RPCClient) readLoop() {
	defer close(c.done)
	scanner := bufio.NewScanner(c.conn)
	scanner.Buffer(make([]byte, 8192), 32<<20)
	for scanner.Scan() {
		var env Envelope
		if err := json.Unmarshal(scanner.Bytes(), &env); err != nil {
			continue
		}
		switch env.Type {
		case TypeEvent:
			if env.Event != nil && c.onEvent != nil {
				c.onEvent(*env.Event)
			}
		case TypeAck:
			c.mu.Lock()
			ch := c.pending[env.ID]
			delete(c.pending, env.ID)
			c.mu.Unlock()
			if ch != nil {
				if env.Error != "" {
					ch <- rpcResult{err: fmt.Errorf("%s", env.Error)}
				} else {
					ch <- rpcResult{result: env.Result}
				}
			}
		}
	}
	c.mu.Lock()
	c.closed = true
	pending := c.pending
	c.pending = map[int64]chan rpcResult{}
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	for _, ch := range pending {
		ch <- rpcResult{err: fmt.Errorf("后台服务连接已断开")}
	}
	if c.onGone != nil {
		c.onGone()
	}
}
