package system

import "testing"

func TestGVariantString(t *testing.T) {
	cases := map[string]string{
		"'manual'":    "manual",
		"manual":      "manual",
		"'127.0.0.1'": "127.0.0.1",
	}
	for in, want := range cases {
		if got := gvariantString(in); got != want {
			t.Fatalf("gvariantString(%q)=%q", in, got)
		}
	}
}

func TestEnvProxyValues(t *testing.T) {
	v := envProxyValues(7900)
	if v["http_proxy"] != "http://127.0.0.1:7900" || v["HTTPS_PROXY"] != "http://127.0.0.1:7900" {
		t.Fatalf("values = %#v", v)
	}
	if v["all_proxy"] != "socks5://127.0.0.1:7900" {
		t.Fatalf("socks = %q", v["all_proxy"])
	}
}
