package mihomo

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseTrafficAndLog(t *testing.T) {
	tr, ok := ParseTraffic([]byte(`{"up":10,"down":20,"upTotal":100,"downTotal":200}`))
	if !ok || tr.Up != 10 || tr.DownTotal != 200 {
		t.Fatalf("traffic = %+v %v", tr, ok)
	}
	l, ok := ParseLog([]byte(`{"type":"warning","payload":"hello"}`))
	if !ok || l.Type != "warning" || l.Payload != "hello" {
		t.Fatalf("log = %+v %v", l, ok)
	}
	if _, ok := ParseTraffic([]byte("bad")); ok {
		t.Fatal("invalid traffic accepted")
	}
}

func TestProxyAndConnectionHelpers(t *testing.T) {
	p := Proxy{Name: "n", Type: "Selector", History: []HistoryPoint{{Delay: 20}, {Delay: 120}}}
	if p.Delay() != 120 || !p.IsGroup() {
		t.Fatalf("proxy helpers: delay=%d group=%v", p.Delay(), p.IsGroup())
	}
	timedOut := Proxy{Name: "t", History: []HistoryPoint{{Delay: 80}, {Delay: 0}}}
	if timedOut.Delay() != 0 {
		t.Fatalf("latest timeout must return 0, got %d", timedOut.Delay())
	}
	c := Connection{
		Metadata: ConnectionMetadata{Host: "example.com", DestinationPort: "443"},
		Chains:   []string{"node", "DIRECT"},
		Start:    time.Now().Format(time.RFC3339Nano),
	}
	if c.HostLabel() != "example.com" || c.ChainLabel() != "node → DIRECT" {
		t.Fatalf("connection helpers: %q %q", c.HostLabel(), c.ChainLabel())
	}
	if c.StartedAt().IsZero() {
		t.Fatal("start time not parsed")
	}
}

func TestProxyHistoryUsesStringTimestamp(t *testing.T) {
	raw := []byte(`{"name":"DIRECT","type":"Direct","history":[{"time":"2026-12-04T15:44:50.60313329+08:00","delay":54}]}`)
	var p Proxy
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("real mihomo history must decode: %v", err)
	}
	if p.Delay() != 54 {
		t.Fatalf("delay = %d", p.Delay())
	}
}
