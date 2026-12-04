package geodata

import "testing"

func TestRequired(t *testing.T) {
	cfg := map[string]any{
		"rules": []any{
			"GEOIP,CN,DIRECT",
			"GEOSITE,google,节点选择",
			"MATCH,DIRECT",
		},
	}
	got := Required(cfg)
	if len(got) != 2 || got[0] != "geoip" || got[1] != "geosite" {
		t.Fatalf("Required = %#v", got)
	}
	if len(Required(map[string]any{"rules": []any{"MATCH,DIRECT"}})) != 0 {
		t.Fatal("unexpected geodata requirement")
	}
}
