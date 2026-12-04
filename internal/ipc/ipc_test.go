package ipc

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestServerClientRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.sock")
	commands := make(chan string, 4)
	server, err := NewServer(path, func(cmd string, args map[string]any) (any, error) {
		commands <- cmd
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	states := make(chan State, 8)
	client := NewClient(path, func(s State) { states <- s }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Start(ctx)
	defer client.Stop()

	select {
	case <-states:
	case <-time.After(3 * time.Second):
		t.Fatal("did not receive initial state")
	}
	server.SetState(State{CoreState: "running", Mode: "global"})
	select {
	case s := <-states:
		if s.CoreState != "running" || s.Mode != "global" {
			t.Fatalf("state = %+v", s)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not receive updated state")
	}
	if err := client.Send(CmdToggleCore, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case cmd := <-commands:
		if cmd != CmdToggleCore {
			t.Fatalf("command = %q", cmd)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler was not called")
	}
}

func TestSendCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.sock")
	got := make(chan string, 1)
	server, err := NewServer(path, func(cmd string, args map[string]any) (any, error) {
		got <- cmd
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := SendCommand(ctx, path, CmdRefresh, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case cmd := <-got:
		if cmd != CmdRefresh {
			t.Fatalf("cmd = %q", cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("handler not called")
	}
}

func TestRPCAndEventStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.sock")
	server, err := NewServer(path, func(cmd string, args map[string]any) (any, error) {
		if cmd != "echo" {
			return nil, nil
		}
		return map[string]any{"value": args["value"]}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	events := make(chan Event, 4)
	client, err := DialRPC(path, func(ev Event) { events <- ev }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var result map[string]any
	if err := client.Call(ctx, "echo", map[string]any{"value": "hello"}, &result); err != nil {
		t.Fatal(err)
	}
	if result["value"] != "hello" {
		t.Fatalf("result = %#v", result)
	}
	data, _ := json.Marshal(map[string]any{"ok": true})
	server.BroadcastEvent(Event{Type: "test", Data: data})
	select {
	case ev := <-events:
		if ev.Type != "test" {
			t.Fatalf("event = %#v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event not received")
	}
}
