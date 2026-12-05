// Package geodata prepares the GeoIP/GeoSite files mihomo needs for
// GEOIP/GEOSITE rules. mihomo can fetch them itself, but its default direct
// GitHub request is unreliable on some networks.
package geodata

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sanweiya/kitten-meta/internal/atomicfile"
	"github.com/sanweiya/kitten-meta/internal/netutil"
)

const (
	GeoIPName   = "geoip.metadb"
	GeoSiteName = "geosite.dat"
)

var (
	jsdelivr = "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/"
	ghProxy  = "https://gh-proxy.com/https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/"
	github   = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/"
)

// Progress reports download progress.
type Progress func(percent int, message string)

// Required inspects rules and returns "geoip" and/or "geosite".
func Required(cfg map[string]any) []string {
	seen := map[string]bool{}
	rules, _ := cfg["rules"].([]any)
	for _, raw := range rules {
		text := strings.ToUpper(strings.TrimSpace(fmt.Sprint(raw)))
		kind := strings.SplitN(text, ",", 2)[0]
		switch kind {
		case "GEOIP", "SRC-GEOIP":
			seen["geoip"] = true
		case "GEOSITE":
			seen["geosite"] = true
		}
	}
	var out []string
	if seen["geoip"] {
		out = append(out, "geoip")
	}
	if seen["geosite"] {
		out = append(out, "geosite")
	}
	return out
}

// Ready reports whether the required file exists and is plausibly complete.
func Ready(dataDir, kind string) bool {
	name, min := fileName(kind)
	st, err := os.Stat(filepath.Join(dataDir, name))
	return err == nil && st.Size() >= min
}

// Ensure downloads missing Geo files. proxyPorts are local mixed/SOCKS ports
// tried after a direct connection.
func Ensure(ctx context.Context, dataDir string, kinds []string, proxyPorts []int, progress Progress) error {
	for _, kind := range kinds {
		if Ready(dataDir, kind) {
			continue
		}
		if err := downloadOne(ctx, dataDir, kind, proxyPorts, progress); err != nil {
			return err
		}
	}
	return nil
}

func fileName(kind string) (string, int64) {
	if kind == "geoip" {
		return GeoIPName, 1_500_000
	}
	return GeoSiteName, 500_000
}

func downloadOne(ctx context.Context, dataDir, kind string, proxyPorts []int, progress Progress) error {
	name, min := fileName(kind)
	label := "GeoIP"
	if kind == "geosite" {
		label = "GeoSite"
	}
	urls := []string{
		jsdelivr + name,
		ghProxy + name,
		github + name,
	}
	ports := uniquePorts(append([]int{0}, proxyPorts...))
	var errs []string
	for _, rawURL := range urls {
		for _, port := range ports {
			if progress != nil {
				where := "直连"
				if port > 0 {
					where = fmt.Sprintf("本地代理 %d", port)
				}
				progress(4, fmt.Sprintf("准备 %s（%s）…", label, where))
			}
			data, err := netutil.Download(ctx, rawURL, port, 128<<20, func(done, total int64) {
				if progress != nil && total > 0 {
					p := 4 + int(done*12/total)
					progress(p, fmt.Sprintf("下载 %s · %s", label, shortBytes(done)))
				}
			})
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %s", hostOf(rawURL), err))
				continue
			}
			if int64(len(data)) < min {
				errs = append(errs, fmt.Sprintf("%s: 文件过小（%d B）", hostOf(rawURL), len(data)))
				continue
			}
			head := strings.TrimSpace(string(data[:minInt(len(data), 256)]))
			if strings.HasPrefix(head, "<") || strings.HasPrefix(head, "{") || strings.HasPrefix(head, "[") {
				errs = append(errs, fmt.Sprintf("%s: 返回了非数据内容", hostOf(rawURL)))
				continue
			}
			if err := os.MkdirAll(dataDir, 0o755); err != nil {
				return err
			}
			if err := atomicfile.WriteFile(filepath.Join(dataDir, name), data, 0o644); err != nil {
				return err
			}
			if progress != nil {
				progress(16, label+" 已就绪")
			}
			return nil
		}
	}
	return fmt.Errorf("缺少 %s 数据且自动下载失败：%s\n请检查网络，或在能访问 GitHub 的环境重试", label, strings.Join(lastN(errs, 4), "；"))
}

func hostOf(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		raw = raw[i+3:]
	}
	if i := strings.IndexByte(raw, '/'); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

func uniquePorts(in []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, p := range in {
		if p < 0 || p > 65535 || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func lastN(in []string, n int) []string {
	if len(in) > n {
		return in[len(in)-n:]
	}
	return in
}

func shortBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, u := range []string{"KB", "MB", "GB"} {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f TB", v/1024)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
