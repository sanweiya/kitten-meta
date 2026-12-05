package config

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sanweiya/kitten-meta/internal/atomicfile"
	"github.com/sanweiya/kitten-meta/internal/netutil"
	"gopkg.in/yaml.v3"
)

// Profile kinds.
const (
	KindRemote = "remote"
	KindLocal  = "local"
	KindManual = "manual"
)

// SampleProfile is installed on first run. It is deliberately geodata-free so
// the core can start even in an offline environment.
const SampleProfile = `# Kitten Meta 示例配置
# 在「订阅」页按 n 导入机场订阅或本地 YAML 后即可使用。
mixed-port: 7890
allow-lan: false
mode: rule
log-level: info
ipv6: false

proxies: []

proxy-groups:
  - name: 节点选择
    type: select
    proxies:
      - DIRECT

rules:
  - DOMAIN-SUFFIX,local,DIRECT
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - IP-CIDR,100.64.0.0/10,DIRECT,no-resolve
  - DOMAIN-SUFFIX,cn,DIRECT
  - MATCH,节点选择
`

// Subscription is the quota information advertised by a subscription server.
type Subscription struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"`
}

// Profile is one stored configuration.
type Profile struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Kind         string       `json:"kind"`
	URL          string       `json:"url,omitempty"`
	CreatedAt    int64        `json:"created_at"`
	UpdatedAt    int64        `json:"updated_at"`
	Subscription Subscription `json:"subscription,omitempty"`
	Order        int          `json:"order"`
	AutoUpdate   bool         `json:"auto_update"`
	CustomName   bool         `json:"custom_name,omitempty"`
}

// KindLabel is the Chinese display name.
func (p Profile) KindLabel() string {
	switch p.Kind {
	case KindRemote:
		return "订阅"
	case KindLocal:
		return "本地"
	default:
		return "手动"
	}
}

// Path returns the YAML file for the profile.
func (p Profile) Path(dir string) string { return filepath.Join(dir, p.ID+".yaml") }

// Stats summarizes a profile without starting the core.
type Stats struct {
	Proxies   int `json:"proxies"`
	Groups    int `json:"groups"`
	Rules     int `json:"rules"`
	Providers int `json:"providers"`
}

// ProfileError is a user-facing profile problem.
type ProfileError struct{ Message string }

func (e *ProfileError) Error() string { return e.Message }

func profileErr(format string, args ...any) error {
	return &ProfileError{Message: fmt.Sprintf(format, args...)}
}

type profileIndex struct {
	Version int       `json:"version"`
	Current string    `json:"current"`
	Items   []Profile `json:"items"`
}

type cachedStats struct {
	modTime int64
	size    int64
	stats   Stats
}

// Store manages profiles and their current selection.
type ProfileStore struct {
	mu             sync.RWMutex
	index          string
	dir            string
	profiles       []Profile
	current        string
	statsCache     map[string]cachedStats
	recoveryNotice string
}

// LoadProfiles opens the profile index, installing a sample on first run.
func LoadProfiles(indexPath, dir string) (*ProfileStore, error) {
	s := &ProfileStore{index: indexPath, dir: dir, statsCache: map[string]cachedStats{}}
	existed := false
	migrated := false
	if data, err := os.ReadFile(indexPath); err == nil {
		var idx profileIndex
		if err := json.Unmarshal(data, &idx); err != nil {
			ts := time.Now().Format("20060102-150405")
			backup := uniqueCorruptPath(indexPath + ".corrupt-" + ts)
			if rerr := os.Rename(indexPath, backup); rerr == nil {
				log.Printf("订阅索引文件损坏，已备份至 %s 并重建：%v", backup, err)
			} else {
				log.Printf("订阅索引文件损坏（备份失败：%v），将重建：%v", rerr, err)
				backup = ""
			}
			quarantine, failed := quarantineOrphanProfiles(dir, ts)
			switch {
			case quarantine != "" && failed > 0:
				if backup != "" {
					log.Printf("部分原配置 YAML 已隔离至 %s（另有 %d 个文件保留在原目录），可结合 %s 手动恢复", quarantine, failed, backup)
				} else {
					log.Printf("部分原配置 YAML 已隔离至 %s（另有 %d 个文件保留在原目录）", quarantine, failed)
				}
				s.recoveryNotice = fmt.Sprintf("订阅索引损坏并已重建；部分原配置 YAML 已隔离至 %s（另有 %d 个文件未能移动）", quarantine, failed)
			case quarantine != "":
				if backup != "" {
					log.Printf("原配置 YAML 已隔离至 %s，可结合 %s 手动恢复", quarantine, backup)
				} else {
					log.Printf("原配置 YAML 已隔离至 %s，可据此手动恢复", quarantine)
				}
				s.recoveryNotice = fmt.Sprintf("订阅索引损坏并已重建；原配置 YAML 已隔离至 %s", quarantine)
			case failed > 0:
				s.recoveryNotice = formatRecoveryNotice(fmt.Sprintf("订阅索引损坏并已重建（%d 个原配置 YAML 未能隔离）", failed), backup)
			default:
				s.recoveryNotice = formatRecoveryNotice("订阅索引损坏并已重建", backup)
			}
		} else {
			existed = true
			s.profiles = idx.Items
			for i := range s.profiles {
				s.profiles[i].Name = cleanName(s.profiles[i].Name, "未命名配置")
				if idx.Version < 2 && s.profiles[i].Kind == KindRemote {
					// Legacy index format did not track CustomName; preserve existing
					// remote names so server Profile-Title headers will not overwrite renames.
					s.profiles[i].CustomName = true
				}
			}
			if idx.Version < 2 {
				migrated = true
			}
			s.current = idx.Current
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取订阅索引：%w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if len(s.profiles) == 0 && !existed {
		p, err := s.addManualLocked("本地直连", SampleProfile)
		if err != nil {
			return nil, err
		}
		s.current = p.ID
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
		migrated = false
	}
	if len(s.profiles) > 0 && s.findLocked(s.current) == nil {
		s.current = s.profiles[0].ID
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
		migrated = false
	}
	if migrated {
		if err := s.saveLocked(); err != nil {
			log.Printf("订阅索引格式迁移写入失败（将在下次可写时完成迁移）：%v", err)
		}
	}
	return s, nil
}

// TakeRecoveryNotice returns and clears any startup profile recovery warning.
func (s *ProfileStore) TakeRecoveryNotice() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	msg := s.recoveryNotice
	s.recoveryNotice = ""
	return msg
}

func quarantineOrphanProfiles(dir, ts string) (string, int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0
	}
	var yamlFiles []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".yaml") {
			continue
		}
		yamlFiles = append(yamlFiles, ent.Name())
	}
	if len(yamlFiles) == 0 {
		return "", 0
	}
	qdir := uniqueCorruptPath(filepath.Join(dir, "corrupt-orphans-"+ts))
	if err := os.MkdirAll(qdir, 0o700); err != nil {
		return "", len(yamlFiles)
	}
	moved := 0
	failed := 0
	for _, name := range yamlFiles {
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(qdir, name)); err == nil {
			moved++
		} else {
			failed++
		}
	}
	if moved == 0 {
		_ = os.Remove(qdir)
		return "", failed
	}
	return qdir, failed
}

// All returns profiles sorted by order.
func (s *ProfileStore) All() []Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := append([]Profile(nil), s.profiles...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order == out[j].Order {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].Order < out[j].Order
	})
	return out
}

// Get returns one profile.
func (s *ProfileStore) Get(id string) (Profile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// Current returns the selected profile.
func (s *ProfileStore) Current() (Profile, bool) {
	s.mu.RLock()
	id := s.current
	s.mu.RUnlock()
	return s.Get(id)
}

// CurrentID returns the selected profile id.
func (s *ProfileStore) CurrentID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// SetCurrent selects a profile.
func (s *ProfileStore) SetCurrent(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findLocked(id) == nil {
		return profileErr("配置不存在")
	}
	prev := s.current
	s.current = id
	if err := s.saveLocked(); err != nil {
		s.current = prev
		return err
	}
	return nil
}

func (s *ProfileStore) findLocked(id string) *Profile {
	for i := range s.profiles {
		if s.profiles[i].ID == id {
			return &s.profiles[i]
		}
	}
	return nil
}

func (s *ProfileStore) nextOrderLocked() int {
	max := -1
	for _, p := range s.profiles {
		if p.Order > max {
			max = p.Order
		}
	}
	return max + 1
}

func (s *ProfileStore) uniqueNameLocked(name string) string {
	return s.uniqueNameExcludingLocked(name, "")
}

func (s *ProfileStore) uniqueNameExcludingLocked(name, excludeID string) string {
	existing := map[string]bool{}
	for _, p := range s.profiles {
		if p.ID == excludeID {
			continue
		}
		existing[p.Name] = true
	}
	if !existing[name] {
		return name
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s (%d)", name, i)
		if !existing[candidate] {
			return candidate
		}
	}
}

func (s *ProfileStore) addManualLocked(name, text string) (Profile, error) {
	text = DecodeBase64IfNeeded(text)
	data, err := ValidateConfigText(text)
	if err != nil {
		return Profile{}, err
	}
	_ = data
	p := Profile{
		ID:         newID(),
		Name:       s.uniqueNameLocked(cleanName(name, "手动配置")),
		Kind:       KindManual,
		CreatedAt:  time.Now().Unix(),
		UpdatedAt:  time.Now().Unix(),
		Order:      s.nextOrderLocked(),
		AutoUpdate: true,
	}
	if err := atomicfile.WriteFile(p.Path(s.dir), []byte(text), 0o600); err != nil {
		return Profile{}, err
	}
	s.profiles = append(s.profiles, p)
	if s.current == "" {
		s.current = p.ID
	}
	return p, nil
}

// AddManual creates a profile from YAML text.
func (s *ProfileStore) AddManual(name, text string) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prevProfiles := append([]Profile(nil), s.profiles...)
	prevCurrent := s.current
	p, err := s.addManualLocked(name, text)
	if err != nil {
		return Profile{}, err
	}
	if err := s.saveLocked(); err != nil {
		s.profiles = prevProfiles
		s.current = prevCurrent
		_ = os.Remove(p.Path(s.dir))
		return Profile{}, err
	}
	return p, nil
}

// AddRemote downloads a subscription and stores the decoded YAML.
func (s *ProfileStore) AddRemote(rawURL, name string, proxyPort int) (Profile, error) {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Profile{}, profileErr("请输入有效的订阅链接（http/https）")
	}
	text, headers, err := netutil.FetchText(context.Background(), rawURL, map[string]string{
		"Accept":     "text/yaml, application/yaml, text/plain, */*",
		"User-Agent": "clash.meta/1.19.0 KittenMeta",
	}, proxyPort, 24<<20)
	if err != nil {
		return Profile{}, profileErr("下载订阅失败：%s", err)
	}
	text = DecodeBase64IfNeeded(text)
	if _, err := ValidateConfigText(text); err != nil {
		return Profile{}, err
	}
	title := DecodeHeaderTitle(headers.Get("Profile-Title"))
	customName := false
	if title == "" && strings.TrimSpace(name) != "" {
		title = strings.TrimSpace(name)
		customName = true
	}
	if title == "" {
		title = u.Hostname()
		if stem := path.Base(u.Path); stem != "" && stem != "." && stem != "/" && stem != "download" && stem != "sub" {
			title = title + " · " + strings.TrimSuffix(stem, path.Ext(stem))
		}
	}
	p := Profile{
		ID:           newID(),
		Name:         cleanName(title, "远程订阅"),
		Kind:         KindRemote,
		URL:          rawURL,
		CreatedAt:    time.Now().Unix(),
		UpdatedAt:    time.Now().Unix(),
		Subscription: ParseSubscription(headers.Get("Subscription-Userinfo")),
		AutoUpdate:   true,
		CustomName:   customName,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prevProfiles := append([]Profile(nil), s.profiles...)
	prevCurrent := s.current
	p.Name = s.uniqueNameLocked(p.Name)
	p.Order = s.nextOrderLocked()
	if err := atomicfile.WriteFile(p.Path(s.dir), []byte(text), 0o600); err != nil {
		return Profile{}, err
	}
	s.profiles = append(s.profiles, p)
	if s.current == "" {
		s.current = p.ID
	}
	if err := s.saveLocked(); err != nil {
		s.profiles = prevProfiles
		s.current = prevCurrent
		_ = os.Remove(p.Path(s.dir))
		return Profile{}, err
	}
	return p, nil
}

// AddLocalFile imports a YAML file.
func (s *ProfileStore) AddLocalFile(source, name string) (Profile, error) {
	source = ExpandPath(source)
	data, err := os.ReadFile(source)
	if err != nil {
		return Profile{}, profileErr("无法读取文件：%s", err)
	}
	text := DecodeBase64IfNeeded(string(data))
	if _, err := ValidateConfigText(text); err != nil {
		return Profile{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prevProfiles := append([]Profile(nil), s.profiles...)
	prevCurrent := s.current
	base := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	if strings.TrimSpace(name) != "" {
		base = name
	}
	p := Profile{
		ID:         newID(),
		Name:       s.uniqueNameLocked(cleanName(base, "本地配置")),
		Kind:       KindLocal,
		CreatedAt:  time.Now().Unix(),
		UpdatedAt:  time.Now().Unix(),
		Order:      s.nextOrderLocked(),
		AutoUpdate: true,
	}
	if err := atomicfile.WriteFile(p.Path(s.dir), []byte(text), 0o600); err != nil {
		return Profile{}, err
	}
	s.profiles = append(s.profiles, p)
	if s.current == "" {
		s.current = p.ID
	}
	if err := s.saveLocked(); err != nil {
		s.profiles = prevProfiles
		s.current = prevCurrent
		_ = os.Remove(p.Path(s.dir))
		return Profile{}, err
	}
	return p, nil
}

// Update re-downloads a remote profile.
func (s *ProfileStore) Update(id string, proxyPort int) (Profile, error) {
	p, ok := s.Get(id)
	if !ok {
		return Profile{}, profileErr("配置不存在")
	}
	if p.Kind != KindRemote || p.URL == "" {
		return Profile{}, profileErr("本地配置无需从网络更新")
	}
	text, headers, err := netutil.FetchText(context.Background(), p.URL, map[string]string{
		"Accept":     "text/yaml, application/yaml, text/plain, */*",
		"User-Agent": "clash.meta/1.19.0 KittenMeta",
	}, proxyPort, 24<<20)
	if err != nil {
		return Profile{}, profileErr("下载订阅失败：%s", err)
	}
	text = DecodeBase64IfNeeded(text)
	if _, err := ValidateConfigText(text); err != nil {
		return Profile{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.findLocked(id)
	if item == nil {
		return Profile{}, profileErr("配置不存在")
	}
	filePath := item.Path(s.dir)
	prevBytes, prevReadErr := os.ReadFile(filePath)
	prevItem := *item
	if err := atomicfile.WriteFile(filePath, []byte(text), 0o600); err != nil {
		return Profile{}, err
	}
	delete(s.statsCache, filePath)
	item.UpdatedAt = time.Now().Unix()
	if sub := ParseSubscription(headers.Get("Subscription-Userinfo")); sub != (Subscription{}) {
		item.Subscription = sub
	}
	if !item.CustomName {
		if title := DecodeHeaderTitle(headers.Get("Profile-Title")); title != "" {
			item.Name = s.uniqueNameExcludingLocked(cleanName(title, item.Name), id)
		}
	}
	if err := s.saveLocked(); err != nil {
		*item = prevItem
		if prevReadErr == nil {
			_ = atomicfile.WriteFile(filePath, prevBytes, 0o600)
		} else if errors.Is(prevReadErr, os.ErrNotExist) {
			_ = os.Remove(filePath)
		}
		return Profile{}, err
	}
	return *item, nil
}

// SaveContent replaces a profile's YAML.
func (s *ProfileStore) SaveContent(id, text string) error {
	text = DecodeBase64IfNeeded(text)
	if _, err := ValidateConfigText(text); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.findLocked(id)
	if item == nil {
		return profileErr("配置不存在")
	}
	filePath := item.Path(s.dir)
	prevBytes, prevReadErr := os.ReadFile(filePath)
	prevUpdatedAt := item.UpdatedAt
	if err := atomicfile.WriteFile(filePath, []byte(text), 0o600); err != nil {
		return err
	}
	delete(s.statsCache, filePath)
	item.UpdatedAt = time.Now().Unix()
	if err := s.saveLocked(); err != nil {
		item.UpdatedAt = prevUpdatedAt
		if prevReadErr == nil {
			_ = atomicfile.WriteFile(filePath, prevBytes, 0o600)
		} else if errors.Is(prevReadErr, os.ErrNotExist) {
			_ = os.Remove(filePath)
		}
		return err
	}
	return nil
}

// SetAutoUpdate toggles automatic updates for one profile.
func (s *ProfileStore) SetAutoUpdate(id string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.findLocked(id)
	if p == nil {
		return profileErr("配置不存在")
	}
	prev := p.AutoUpdate
	p.AutoUpdate = enabled
	if err := s.saveLocked(); err != nil {
		p.AutoUpdate = prev
		return err
	}
	return nil
}

// Rename changes a profile's display name.
func (s *ProfileStore) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return profileErr("名称不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.findLocked(id)
	if p == nil {
		return profileErr("配置不存在")
	}
	prevName, prevCustom := p.Name, p.CustomName
	p.Name = s.uniqueNameExcludingLocked(cleanName(name, p.Name), id)
	p.CustomName = true
	if err := s.saveLocked(); err != nil {
		p.Name = prevName
		p.CustomName = prevCustom
		return err
	}
	return nil
}

// Move shifts a profile up (delta < 0) or down (delta > 0) in the list.
func (s *ProfileStore) Move(id string, delta int) error {
	if delta == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prevProfiles := append([]Profile(nil), s.profiles...)
	ordered := make([]Profile, len(s.profiles))
	copy(ordered, s.profiles)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Order == ordered[j].Order {
			return ordered[i].CreatedAt < ordered[j].CreatedAt
		}
		return ordered[i].Order < ordered[j].Order
	})
	idx := -1
	for i := range ordered {
		if ordered[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return profileErr("配置不存在")
	}
	target := idx + delta
	if target < 0 {
		target = 0
	}
	if target >= len(ordered) {
		target = len(ordered) - 1
	}
	if target == idx {
		return nil
	}
	item := ordered[idx]
	if target < idx {
		copy(ordered[target+1:idx+1], ordered[target:idx])
	} else {
		copy(ordered[idx:target], ordered[idx+1:target+1])
	}
	ordered[target] = item
	for i := range ordered {
		ordered[i].Order = i
	}
	s.profiles = ordered
	if err := s.saveLocked(); err != nil {
		s.profiles = prevProfiles
		return err
	}
	return nil
}

// Delete removes a profile and its YAML file.
func (s *ProfileStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.findLocked(id)
	if p == nil {
		return nil
	}
	removed := *p
	prevProfiles := append([]Profile(nil), s.profiles...)
	prevCurrent := s.current
	s.profiles = slicesDelete(append([]Profile(nil), s.profiles...), id)
	if s.current == id {
		if len(s.profiles) > 0 {
			s.current = s.profiles[0].ID
		} else {
			s.current = ""
		}
	}
	if err := s.saveLocked(); err != nil {
		s.profiles = prevProfiles
		s.current = prevCurrent
		return err
	}
	delete(s.statsCache, removed.Path(s.dir))
	_ = os.Remove(removed.Path(s.dir))
	return nil
}

// Content returns the raw YAML.
func (s *ProfileStore) Content(id string) (string, error) {
	p, ok := s.Get(id)
	if !ok {
		return "", profileErr("配置不存在")
	}
	data, err := os.ReadFile(p.Path(s.dir))
	if err != nil {
		return "", profileErr("无法读取配置：%s", err)
	}
	return string(data), nil
}

// Data parses and returns the profile YAML without pinning the full AST in memory.
func (s *ProfileStore) Data(id string) (map[string]any, error) {
	p, ok := s.Get(id)
	if !ok {
		return nil, profileErr("配置不存在")
	}
	file := p.Path(s.dir)
	st, err := os.Stat(file)
	if err != nil {
		return nil, profileErr("无法读取配置：%s", err)
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, profileErr("无法读取配置：%s", err)
	}
	data, err := ValidateConfigText(string(text))
	if err != nil {
		return nil, err
	}
	stats := statsFromData(data)
	s.mu.Lock()
	if s.statsCache == nil {
		s.statsCache = map[string]cachedStats{}
	}
	if len(s.statsCache) > 32 {
		s.statsCache = map[string]cachedStats{}
	}
	s.statsCache[file] = cachedStats{modTime: st.ModTime().UnixNano(), size: st.Size(), stats: stats}
	s.mu.Unlock()
	return data, nil
}

// Stats counts proxies, groups, rules and providers, caching only the 4 integer counts.
func (s *ProfileStore) Stats(id string) Stats {
	p, ok := s.Get(id)
	if !ok {
		return Stats{}
	}
	file := p.Path(s.dir)
	st, err := os.Stat(file)
	if err != nil {
		return Stats{}
	}
	s.mu.RLock()
	cached, found := s.statsCache[file]
	s.mu.RUnlock()
	if found && cached.modTime == st.ModTime().UnixNano() && cached.size == st.Size() {
		return cached.stats
	}
	data, err := s.Data(id)
	if err != nil {
		return Stats{}
	}
	return statsFromData(data)
}

func statsFromData(data map[string]any) Stats {
	return Stats{
		Proxies:   len(asSlice(data["proxies"])),
		Groups:    len(asSlice(data["proxy-groups"])),
		Rules:     len(asSlice(data["rules"])),
		Providers: len(asMap(data["proxy-providers"])),
	}
}

// DueForUpdate returns remote profiles older than the interval.
func (s *ProfileStore) DueForUpdate(intervalHours int) []Profile {
	if intervalHours < 1 {
		intervalHours = 1
	}
	cutoff := time.Now().Add(-time.Duration(intervalHours) * time.Hour).Unix()
	var out []Profile
	for _, p := range s.All() {
		if p.Kind == KindRemote && p.AutoUpdate && p.UpdatedAt < cutoff {
			out = append(out, p)
		}
	}
	return out
}

// Export copies the profile YAML to destination.
func (s *ProfileStore) Export(id, destination string) error {
	text, err := s.Content(id)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(destination, []byte(text), 0o600)
}

// Path returns a profile file path.
func (s *ProfileStore) Path(id string) (string, error) {
	p, ok := s.Get(id)
	if !ok {
		return "", profileErr("配置不存在")
	}
	return p.Path(s.dir), nil
}

func (s *ProfileStore) saveLocked() error {
	idx := profileIndex{Version: 2, Current: s.current, Items: s.profiles}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(s.index, append(data, '\n'), 0o600)
}

// ValidateConfigText decodes and validates a mihomo profile.
func ValidateConfigText(text string) (map[string]any, error) {
	if strings.TrimSpace(text) == "" {
		return nil, profileErr("配置内容为空")
	}
	if len(text) > 24<<20 {
		return nil, profileErr("配置文件超过 24 MB")
	}
	text = DecodeBase64IfNeeded(text)
	var data map[string]any
	if err := yaml.Unmarshal([]byte(text), &data); err != nil {
		msg := strings.SplitN(err.Error(), "\n", 2)[0]
		return nil, profileErr("YAML 解析失败：%s", msg)
	}
	if data == nil {
		return nil, profileErr("配置根节点必须是 YAML 映射")
	}
	if _, ok := data["proxies"]; !ok {
		if _, ok := data["proxy-groups"]; !ok {
			if _, ok := data["rules"]; !ok {
				if _, ok := data["proxy-providers"]; !ok {
					return nil, profileErr("没有找到 proxies、proxy-groups 或 rules 字段")
				}
			}
		}
	}
	for _, key := range []string{"proxies", "proxy-groups", "rules"} {
		if v, ok := data[key]; ok && v != nil {
			if _, ok := v.([]any); !ok {
				return nil, profileErr("%s 必须是列表", key)
			}
		}
	}
	return data, nil
}

// DecodeBase64IfNeeded accepts subscriptions that return base64 YAML.
func DecodeBase64IfNeeded(text string) string {
	compact := strings.Join(strings.Fields(text), "")
	if len(compact) < 32 || strings.Contains(text, "proxies:") || strings.Contains(text, "proxy-groups:") {
		return text
	}
	decoded, ok := decodeBase64(compact)
	if !ok {
		return text
	}
	s := string(decoded)
	if strings.Contains(s, "proxies:") || strings.Contains(s, "proxy-groups:") {
		return s
	}
	return text
}

// DecodeHeaderTitle decodes a base64 Profile-Title header, or returns it as-is.
func DecodeHeaderTitle(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(value), "base64:") {
		value = strings.TrimSpace(value[len("base64:"):])
	}
	if decoded, ok := decodeBase64(value); ok {
		s := strings.TrimSpace(string(decoded))
		if printable(s) {
			return s
		}
	}
	return value
}

func decodeBase64(value string) ([]byte, bool) {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, "\n", "")
	value = strings.ReplaceAll(value, "\r", "")
	encodings := []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding}
	for _, enc := range encodings {
		if decoded, err := enc.DecodeString(value + strings.Repeat("=", (4-len(value)%4)%4)); err == nil {
			return decoded, true
		}
	}
	return nil, false
}

// ParseSubscription parses the Subscription-Userinfo header.
func ParseSubscription(value string) Subscription {
	var sub Subscription
	for _, part := range strings.Split(value, ";") {
		key, raw, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil {
			continue
		}
		n := int64(f)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "upload":
			sub.Upload = n
		case "download":
			sub.Download = n
		case "total":
			sub.Total = n
		case "expire":
			sub.Expire = n
		}
	}
	return sub
}

func printable(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

func cleanName(name, fallback string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = fallback
	}
	r := []rune(name)
	if len(r) > 80 {
		name = string(r[:80])
	}
	return name
}

func newID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func slicesDelete(in []Profile, id string) []Profile {
	out := in[:0]
	for _, p := range in {
		if p.ID != id {
			out = append(out, p)
		}
	}
	return out
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func deepCopyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return deepCopyMap(t)
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = deepCopyValue(t[i])
		}
		return out
	default:
		return v
	}
}
