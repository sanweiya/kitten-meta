package netutil

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestProxyEndpointsIncludesDirect(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:8080/sub")
	eps := proxyEndpoints(7900, u)
	if len(eps) == 0 || eps[0].name != "direct" || eps[0].proxy != "" {
		t.Fatalf("loopback must try direct first, got %+v", eps)
	}

	u2, _ := url.Parse("https://example.com/sub")
	eps2 := proxyEndpoints(7900, u2)
	hasDirect := false
	for _, ep := range eps2 {
		if ep.name == "direct" && ep.proxy == "" {
			hasDirect = true
			break
		}
	}
	if !hasDirect {
		t.Fatalf("non-loopback must include direct fallback, got %+v", eps2)
	}
}

func TestFetchRespectsCustomUserAgent(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	text, _, err := FetchText(context.Background(), srv.URL, map[string]string{
		"User-Agent": "clash.meta/1.19.0",
	}, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if text != "ok" || gotUA != "clash.meta/1.19.0" {
		t.Fatalf("text=%q ua=%q", text, gotUA)
	}
}

func TestDownloadChunkedUnknownContentLength(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		if f, ok := w.(http.Flusher); ok {
			_, _ = w.Write([]byte("part1-"))
			f.Flush()
			_, _ = w.Write([]byte("part2"))
		}
	}))
	defer srv.Close()

	data, err := Download(context.Background(), srv.URL, 0, 1024, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "part1-part2" {
		t.Fatalf("data = %q", data)
	}
}
