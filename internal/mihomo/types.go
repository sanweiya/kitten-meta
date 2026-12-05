package mihomo

import (
	"time"
)

// HistoryPoint is one latency sample reported by mihomo. Mihomo encodes the
// timestamp as an RFC3339 string, so this must not be an integer.
type HistoryPoint struct {
	Time  string `json:"time"`
	Delay int    `json:"delay"`
}

// Proxy is an entry from /proxies.
type Proxy struct {
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	Now      string         `json:"now"`
	All      []string       `json:"all"`
	History  []HistoryPoint `json:"history"`
	Alive    bool           `json:"alive"`
	UDP      bool           `json:"udp"`
	XUDP     bool           `json:"xudp"`
	TFO      bool           `json:"tfo"`
	Provider string         `json:"provider"`
	Dialer   string         `json:"dialer-proxy"`
}

// Delay returns the latest measured delay, or zero if untested or timed out.
func (p Proxy) Delay() int {
	if len(p.History) == 0 {
		return 0
	}
	d := p.History[len(p.History)-1].Delay
	if d < 0 {
		return 0
	}
	return d
}

// IsGroup reports whether this entry is a policy group.
func (p Proxy) IsGroup() bool {
	switch p.Type {
	case "Selector", "URLTest", "Fallback", "LoadBalance", "Relay":
		return true
	}
	return false
}

// Connections is the /connections response.
type Connections struct {
	DownloadTotal int64        `json:"downloadTotal"`
	UploadTotal   int64        `json:"uploadTotal"`
	Memory        int64        `json:"memory"`
	Connections   []Connection `json:"connections"`
}

// Connection is one live connection.
type Connection struct {
	ID       string             `json:"id"`
	Metadata ConnectionMetadata `json:"metadata"`
	Upload   int64              `json:"upload"`
	Download int64              `json:"download"`
	Start    string             `json:"start"`
	Chains   []string           `json:"chains"`
	Rule     string             `json:"rule"`
	RulePay  string             `json:"rulePayload"`
}

// ConnectionMetadata is the connection's flow metadata.
type ConnectionMetadata struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
	DNSMode         string `json:"dnsMode"`
	ProcessPath     string `json:"processPath"`
	SpecialProxy    string `json:"specialProxy"`
}

// HostLabel returns the most useful destination label.
func (c Connection) HostLabel() string {
	if c.Metadata.Host != "" {
		return c.Metadata.Host
	}
	if c.Metadata.DestinationIP != "" {
		return c.Metadata.DestinationIP
	}
	return "—"
}

// ChainLabel joins the proxy chain.
func (c Connection) ChainLabel() string {
	if len(c.Chains) == 0 {
		return "—"
	}
	out := ""
	for i, c := range c.Chains {
		if i > 0 {
			out += " → "
		}
		out += c
	}
	return out
}

// StartedAt parses the RFC3339-ish start timestamp.
func (c Connection) StartedAt() time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999Z07:00"} {
		if t, err := time.Parse(layout, c.Start); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Rule is one entry from /rules.
type Rule struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
	Proxy   string `json:"proxy"`
	Size    int    `json:"size"`
}

// Traffic is a /traffic WebSocket message.
type Traffic struct {
	Up        int64 `json:"up"`
	Down      int64 `json:"down"`
	UpTotal   int64 `json:"upTotal"`
	DownTotal int64 `json:"downTotal"`
}

// Log is a /logs WebSocket message.
type Log struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
	Time    string `json:"time"`
}
