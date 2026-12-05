package config

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testProfile = `proxies:
  - name: node-a
    type: ss
    server: 127.0.0.1
    port: 8388
    cipher: aes-128-gcm
    password: secret
proxy-groups:
  - name: 节点选择
    type: select
    proxies: [node-a, DIRECT]
rules:
  - MATCH,节点选择
`

func TestValidateConfigText(t *testing.T) {
	data, err := ValidateConfigText(testProfile)
	if err != nil {
		t.Fatal(err)
	}
	if len(data["proxies"].([]any)) != 1 {
		t.Fatalf("proxies = %#v", data["proxies"])
	}
	if _, err := ValidateConfigText("proxies: nope"); err == nil {
		t.Fatal("expected list validation error")
	}
	if _, err := ValidateConfigText(""); err == nil {
		t.Fatal("expected empty error")
	}
}

func TestBase64AndSubscriptionHeaders(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte(testProfile))
	if got := DecodeBase64IfNeeded(encoded); got != testProfile {
		t.Fatal("base64 profile was not decoded")
	}
	title := base64.StdEncoding.EncodeToString([]byte("测试机场"))
	if got := DecodeHeaderTitle(title); got != "测试机场" {
		t.Fatalf("title = %q", got)
	}
	sub := ParseSubscription("upload=1024; download=2048; total=4096; expire=1700000000")
	if sub.Upload != 1024 || sub.Download != 2048 || sub.Total != 4096 || sub.Expire != 1700000000 {
		t.Fatalf("subscription = %+v", sub)
	}
}

func TestProfileStoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "profiles.json")
	profilesDir := filepath.Join(dir, "profiles")
	store, err := LoadProfiles(index, profilesDir)
	if err != nil {
		t.Fatal(err)
	}
	all := store.All()
	if len(all) != 1 || store.CurrentID() != all[0].ID {
		t.Fatalf("sample profile not installed: %+v current=%q", all, store.CurrentID())
	}
	p, err := store.AddManual("手动", testProfile)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetCurrent(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Rename(p.ID, "改名"); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Get(p.ID)
	if got.Name != "改名" {
		t.Fatalf("name = %q", got.Name)
	}
	if stats := store.Stats(p.ID); stats.Proxies != 1 || stats.Groups != 1 || stats.Rules != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	content, err := store.Content(p.ID)
	if err != nil || content != testProfile {
		t.Fatalf("content mismatch: %q %v", content, err)
	}
	if err := store.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Get(p.ID); ok {
		t.Fatal("profile was not deleted")
	}
	if _, err := os.Stat(p.Path(profilesDir)); !os.IsNotExist(err) {
		t.Fatalf("profile file still exists: %v", err)
	}
}

func TestRemoteProfileDownloadAndUpdate(t *testing.T) {
	body := testProfile
	title := base64.StdEncoding.EncodeToString([]byte("测试订阅"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Profile-Title", title)
		w.Header().Set("Subscription-Userinfo", "upload=1; download=2; total=3")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	dir := t.TempDir()
	store, err := LoadProfiles(filepath.Join(dir, "profiles.json"), filepath.Join(dir, "profiles"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.AddRemote(srv.URL+"/sub", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != KindRemote || p.Name != "测试订阅" {
		t.Fatalf("profile = %+v", p)
	}
	if p.Subscription.Total != 3 {
		t.Fatalf("subscription = %+v", p.Subscription)
	}
	body = testProfile + "\n# updated\n"
	updated, err := store.Update(p.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if updated.UpdatedAt == 0 {
		t.Fatal("UpdatedAt not set")
	}
	content, _ := store.Content(p.ID)
	if content != body {
		t.Fatalf("updated content mismatch")
	}
}

func TestProfileMoveOrder(t *testing.T) {
	dir := t.TempDir()
	idxPath := filepath.Join(dir, "profiles.json")
	profDir := filepath.Join(dir, "profiles")
	store, err := LoadProfiles(idxPath, profDir)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := store.AddManual("配置A", testProfile)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := store.AddManual("配置B", testProfile)
	if err != nil {
		t.Fatal(err)
	}
	p3, err := store.AddManual("配置C", testProfile)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Move(p3.ID, -2); err != nil {
		t.Fatal(err)
	}
	all := store.All()
	// Store initially has 1 sample profile + p1 + p2 + p3.
	if len(all) != 4 || all[1].ID != p3.ID || all[2].ID != p1.ID || all[3].ID != p2.ID {
		t.Fatalf("unexpected order after move up: %+v", all)
	}
	reloaded, err := LoadProfiles(idxPath, profDir)
	if err != nil {
		t.Fatal(err)
	}
	all2 := reloaded.All()
	if all2[1].ID != p3.ID {
		t.Fatalf("order not persisted across reload: %+v", all2)
	}
}

func TestProfileStoreStatsCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	store, err := LoadProfiles(filepath.Join(dir, "profiles.json"), filepath.Join(dir, "profiles"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.AddManual("统计", testProfile)
	if err != nil {
		t.Fatal(err)
	}
	s1 := store.Stats(p.ID)
	if s1.Proxies != 1 || s1.Groups != 1 || s1.Rules != 1 {
		t.Fatalf("initial stats = %+v", s1)
	}
	if s2 := store.Stats(p.ID); s2 != s1 {
		t.Fatalf("cached stats = %+v, want %+v", s2, s1)
	}
	updated := testProfile + "  - DOMAIN-SUFFIX,example.com,DIRECT\n"
	if err := store.SaveContent(p.ID, updated); err != nil {
		t.Fatal(err)
	}
	s3 := store.Stats(p.ID)
	if s3.Rules != 2 {
		t.Fatalf("stats after SaveContent = %+v, want Rules=2", s3)
	}
}

func TestLoadProfilesRecoversCorruptJSON(t *testing.T) {
	dir := t.TempDir()
	idx := filepath.Join(dir, "profiles.json")
	if err := os.WriteFile(idx, []byte("{bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadProfiles(idx, filepath.Join(dir, "profiles"))
	if err != nil {
		t.Fatalf("expected corrupt index recovery, got %v", err)
	}
	if len(store.All()) == 0 {
		t.Fatal("expected sample profile after recovery")
	}
	backups, err := filepath.Glob(idx + ".corrupt-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected corrupt index backup, got %v %v", backups, err)
	}
}

func TestProfileStoreNormalizesBase64AndProtectsRenameOnUpdate(t *testing.T) {
	dir := t.TempDir()
	store, err := LoadProfiles(filepath.Join(dir, "profiles.json"), filepath.Join(dir, "profiles"))
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(testProfile))
	p, err := store.AddManual("b64-manual", encoded)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Content(p.ID)
	if err != nil || got != testProfile {
		t.Fatalf("AddManual should store decoded YAML, got %q err=%v", got, err)
	}

	localFile := filepath.Join(dir, "sub.txt")
	if err := os.WriteFile(localFile, []byte(encoded), 0o600); err != nil {
		t.Fatal(err)
	}
	p2, err := store.AddLocalFile(localFile, "b64-local")
	if err != nil {
		t.Fatal(err)
	}
	got2, err := store.Content(p2.ID)
	if err != nil || got2 != testProfile {
		t.Fatalf("AddLocalFile should store decoded YAML, got %q err=%v", got2, err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Profile-Title", "Airport")
		_, _ = w.Write([]byte(testProfile))
	}))
	defer srv.Close()

	remote, err := store.AddRemote(srv.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Rename(remote.ID, "我的机场"); err != nil {
		t.Fatal(err)
	}
	updated, err := store.Update(remote.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "我的机场" || !updated.CustomName {
		t.Fatalf("Update overwrote user custom name: %+v", updated)
	}
	if err := store.SaveContent(remote.ID, encoded); err != nil {
		t.Fatal(err)
	}
	saved, _ := store.Content(remote.ID)
	if strings.TrimSpace(saved) != strings.TrimSpace(testProfile) {
		t.Fatalf("SaveContent did not decode base64: %q", saved)
	}
}

func TestLoadProfilesMigratesLegacyCustomName(t *testing.T) {
	dir := t.TempDir()
	profDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Profile-Title", "UpstreamTitle")
		_, _ = w.Write([]byte(testProfile))
	}))
	defer srv.Close()

	id := "legacy123"
	if err := os.WriteFile(filepath.Join(profDir, id+".yaml"), []byte(testProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	idxPath := filepath.Join(dir, "profiles.json")
	legacyIdx := `{"version":1,"current":"legacy123","items":[{"id":"legacy123","name":"旧手动命名","kind":"remote","url":"` + srv.URL + `","created_at":1,"updated_at":1,"order":0}]}`
	if err := os.WriteFile(idxPath, []byte(legacyIdx), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := LoadProfiles(idxPath, profDir)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := store.Update(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "旧手动命名" || !updated.CustomName {
		t.Fatalf("legacy user rename was overwritten on Update: %+v", updated)
	}
}

func TestLoadProfilesQuarantinesOrphansOnCorruptIndex(t *testing.T) {
	dir := t.TempDir()
	profDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profDir, "orphan.yaml"), []byte(testProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(dir, "profiles.json")
	if err := os.WriteFile(idx, []byte("{bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadProfiles(idx, profDir)
	if err != nil {
		t.Fatalf("expected recovery, got %v", err)
	}
	if len(store.All()) != 1 {
		t.Fatalf("expected clean sample profile only, got %d", len(store.All()))
	}
	if _, err := os.Stat(filepath.Join(profDir, "orphan.yaml")); !os.IsNotExist(err) {
		t.Fatalf("orphan.yaml was not moved to quarantine dir, err=%v", err)
	}
	quarantines, err := filepath.Glob(filepath.Join(profDir, "corrupt-orphans-*", "orphan.yaml"))
	if err != nil || len(quarantines) != 1 {
		t.Fatalf("expected quarantined orphan.yaml, got %v %v", quarantines, err)
	}
}

func TestSaveContentRollbackDeletesNewFileWhenPreviouslyMissing(t *testing.T) {
	dir := t.TempDir()
	idx := filepath.Join(dir, "profiles.json")
	profDir := filepath.Join(dir, "profiles")
	store, err := LoadProfiles(idx, profDir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.AddManual("missing-yaml", testProfile)
	if err != nil {
		t.Fatal(err)
	}
	yamlPath, err := store.Path(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(yamlPath); err != nil {
		t.Fatal(err)
	}
	// Make parent directory read-only so atomicfile.WriteFile for index fails.
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o755) }()

	if err := store.SaveContent(p.ID, testProfile); err == nil {
		t.Skip("current user bypassed directory write permissions")
	}
	if _, err := os.Stat(yamlPath); !os.IsNotExist(err) {
		t.Fatalf("expected missing YAML rollback to remove newly created file, stat err=%v", err)
	}
}

func TestLoadProfilesLegacyMigrationSucceedsWhenReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only test skipped as root")
	}
	dir := t.TempDir()
	profDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "legacy1"
	if err := os.WriteFile(filepath.Join(profDir, id+".yaml"), []byte(testProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	idxPath := filepath.Join(dir, "profiles.json")
	legacyIdx := `{"version":1,"current":"legacy1","items":[{"id":"legacy1","name":"只读命名","kind":"remote","url":"http://127.0.0.1:1/sub","created_at":1,"updated_at":1,"order":0}]}`
	if err := os.WriteFile(idxPath, []byte(legacyIdx), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o755) }()

	store, err := LoadProfiles(idxPath, profDir)
	if err != nil {
		t.Fatalf("legacy migration on read-only dir should not fail startup, got %v", err)
	}
	p, ok := store.Get(id)
	if !ok || !p.CustomName || p.Name != "只读命名" {
		t.Fatalf("expected in-memory legacy CustomName migration, got (%+v, %v)", p, ok)
	}
}

func TestLoadProfilesSameSecondCorruptionDoesNotOverwriteQuarantine(t *testing.T) {
	dir := t.TempDir()
	profDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(dir, "profiles.json")

	for _, name := range []string{"first.yaml", "second.yaml"} {
		if err := os.WriteFile(filepath.Join(profDir, name), []byte(testProfile), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(idx, []byte("{bad"), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := LoadProfiles(idx, profDir)
		if err != nil {
			t.Fatal(err)
		}
		if notice := st.TakeRecoveryNotice(); notice == "" {
			t.Fatalf("expected recovery notice for %s", name)
		}
	}
	qdirs, err := filepath.Glob(filepath.Join(profDir, "corrupt-orphans-*"))
	if err != nil || len(qdirs) != 2 {
		t.Fatalf("expected two distinct quarantine directories in same-second recovery, got %v %v", qdirs, err)
	}
	firstSaved, err := filepath.Glob(filepath.Join(qdirs[0], "*.yaml"))
	if err != nil || len(firstSaved) == 0 {
		t.Fatalf("expected first quarantine to keep moved yaml, got %v %v", firstSaved, err)
	}
	secondSaved, err := filepath.Glob(filepath.Join(qdirs[1], "*.yaml"))
	if err != nil || len(secondSaved) == 0 {
		t.Fatalf("expected second quarantine to keep moved yaml, got %v %v", secondSaved, err)
	}
}

func TestLoadProfilesReportsQuarantineFailureWithoutBlankPath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only test skipped as root")
	}
	dir := t.TempDir()
	profDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profDir, "orphan.yaml"), []byte(testProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	// Make profiles directory read-only so quarantineOrphanProfiles cannot move orphan.yaml.
	if err := os.Chmod(profDir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(profDir, 0o755) }()

	qdir, failed := quarantineOrphanProfiles(profDir, "20261205-210000")
	if qdir != "" || failed != 1 {
		t.Fatalf("expected empty quarantine dir and failed=1, got (%q, %d)", qdir, failed)
	}
	if notice := formatRecoveryNotice("订阅索引损坏并已重建", ""); strings.Contains(notice, "  ") || strings.Contains(notice, "至 ") {
		t.Fatalf("empty backup path leaked into recovery notice: %q", notice)
	}
}
