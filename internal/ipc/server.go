package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/sanweiya/kitten-meta/internal/paths"
)

type serverClient struct {
	conn net.Conn
	role string
	mu   sync.Mutex
}

func (c *serverClient) send(env Envelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	_, err = c.conn.Write(append(data, '\n'))
	return err
}

// Server accepts tray clients on a Unix socket.
type Server struct {
	path    string
	handler Handler

	mu               sync.RWMutex
	clients          map[*serverClient]struct{}
	state            State
	onClientsChanged func()

	listener net.Listener
	lockFile *os.File
	once     sync.Once
	done     chan struct{}
}

// NewServer creates the socket. If another live instance owns the path, it
// returns an error.
func NewServer(path string, handler Handler) (*Server, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	lockFile, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开控制 socket 锁失败：%w", err)
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lockFile.Close()
		if paths.IsLockContention(err) {
			return nil, fmt.Errorf("已有 Kitten Meta 实例在运行")
		}
		return nil, fmt.Errorf("获取控制 socket 锁失败：%w", err)
	}
	if conn, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
		_ = conn.Close()
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
		return nil, fmt.Errorf("已有 Kitten Meta 实例在运行")
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
		return nil, fmt.Errorf("监听控制 socket：%w", err)
	}
	_ = os.Chmod(path, 0o600)
	s := &Server{
		path:     path,
		handler:  handler,
		clients:  map[*serverClient]struct{}{},
		listener: ln,
		lockFile: lockFile,
		done:     make(chan struct{}),
	}
	go s.acceptLoop()
	return s, nil
}

// Path returns the socket path.
func (s *Server) Path() string { return s.path }

// SetHandler replaces the command handler.
func (s *Server) SetHandler(h Handler) {
	s.mu.Lock()
	s.handler = h
	s.mu.Unlock()
}

// SetOnClientsChanged installs a callback invoked when clients connect or leave.
func (s *Server) SetOnClientsChanged(fn func()) {
	s.mu.Lock()
	s.onClientsChanged = fn
	s.mu.Unlock()
}

func (s *Server) notifyClientsChanged() {
	s.mu.RLock()
	fn := s.onClientsChanged
	s.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (s *Server) acceptLoop() {
	defer close(s.done)
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	client := &serverClient{conn: conn}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), 32<<20)
	if !scanner.Scan() {
		_ = conn.Close()
		return
	}
	var hello Envelope
	if err := json.Unmarshal(scanner.Bytes(), &hello); err != nil || hello.Type != TypeHello {
		_ = conn.Close()
		return
	}
	client.role = hello.Role
	s.mu.Lock()
	s.clients[client] = struct{}{}
	state := s.state
	handler := s.handler
	s.mu.Unlock()
	s.notifyClientsChanged()
	defer func() {
		s.mu.Lock()
		delete(s.clients, client)
		s.mu.Unlock()
		s.notifyClientsChanged()
		_ = conn.Close()
	}()
	_ = client.send(Envelope{Type: TypeState, State: &state})
	for scanner.Scan() {
		var env Envelope
		if err := json.Unmarshal(scanner.Bytes(), &env); err != nil {
			continue
		}
		switch env.Type {
		case TypeCmd:
			if handler == nil {
				_ = client.send(Envelope{Type: TypeAck, ID: env.ID, Error: "应用尚未就绪"})
				continue
			}
			go func(env Envelope, handler Handler) {
				result, err := handler(env.Command, env.Args)
				ack := Envelope{Type: TypeAck, ID: env.ID}
				if err != nil {
					ack.Error = err.Error()
				} else if result != nil {
					data, marshalErr := json.Marshal(result)
					if marshalErr != nil {
						ack.Error = marshalErr.Error()
					} else {
						ack.Result = data
					}
				}
				_ = client.send(ack)
			}(env, handler)
		case TypePing:
			_ = client.send(Envelope{Type: TypePing})
		}
	}
}

// SetState stores and broadcasts a state snapshot.
func (s *Server) SetState(state State) {
	s.mu.Lock()
	s.state = state
	clients := make([]*serverClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	env := Envelope{Type: TypeState, State: &state}
	for _, c := range clients {
		_ = c.send(env)
	}
}

// HasRole reports whether a client with the given role is connected.
func (s *Server) HasRole(role string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for c := range s.clients {
		if c.role == role {
			return true
		}
	}
	return false
}

// HasNonTUIClients reports whether any non-TUI client (such as the tray) is connected.
func (s *Server) HasNonTUIClients() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for c := range s.clients {
		if c.role != "tui" {
			return true
		}
	}
	return false
}

// BroadcastEvent forwards a controller event to every connected client.
func (s *Server) BroadcastEvent(ev Event) {
	s.mu.RLock()
	clients := make([]*serverClient, 0, len(s.clients))
	for c := range s.clients {
		if c.role == "tui" {
			clients = append(clients, c)
		}
	}
	s.mu.RUnlock()
	env := Envelope{Type: TypeEvent, Event: &ev}
	for _, c := range clients {
		_ = c.send(env)
	}
}

// State returns the last broadcast state.
func (s *Server) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// Close shuts down the listener, clients and socket file.
func (s *Server) Close() {
	s.once.Do(func() {
		if s.listener != nil {
			_ = s.listener.Close()
		}
		s.mu.Lock()
		for c := range s.clients {
			_ = c.conn.Close()
		}
		s.clients = map[*serverClient]struct{}{}
		s.mu.Unlock()
		_ = os.Remove(s.path)
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
		if s.lockFile != nil {
			_ = syscall.Flock(int(s.lockFile.Fd()), syscall.LOCK_UN)
			_ = s.lockFile.Close()
		}
	})
}

// WaitForServer checks whether a live socket is accepting connections.
func WaitForServer(path string) bool {
	conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// SendCommand connects briefly and sends a command without waiting for state.
func SendCommand(ctx context.Context, path, command string, args map[string]any) error {
	return CallCommand(ctx, path, command, args, nil)
}

// CallCommand connects briefly without claiming a TUI role, invokes command, and
// decodes its JSON result into out if out is non-nil.
func CallCommand(ctx context.Context, path, command string, args map[string]any, out any) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return err
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	if err := enc.Encode(Envelope{Type: TypeHello}); err != nil {
		return err
	}
	if err := enc.Encode(Envelope{Type: TypeCmd, ID: 1, Command: command, Args: args}); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 8192), 4<<20)
	for scanner.Scan() {
		var env Envelope
		if json.Unmarshal(scanner.Bytes(), &env) != nil {
			continue
		}
		if env.Type == TypeAck && env.ID == 1 {
			if env.Error != "" {
				return errors.New(env.Error)
			}
			if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
				if err := json.Unmarshal(env.Result, out); err != nil {
					return fmt.Errorf("解析后台服务响应失败：%w", err)
				}
			}
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("后台服务未返回响应")
}
