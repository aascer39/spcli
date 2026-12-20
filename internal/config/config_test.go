package config

import (
	"path/filepath"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	cfg := Default()
	cfg.Bucket.LocalPath = `D:\Projects\aascer-bucket`
	cfg.Network.Proxy = "http://127.0.0.1:7890"
	cfg.Bucket.PreferPersonal = false
	if err := cfg.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Bucket.LocalPath != cfg.Bucket.LocalPath {
		t.Errorf("local_path = %q", got.Bucket.LocalPath)
	}
	if got.Network.Proxy != cfg.Network.Proxy {
		t.Errorf("proxy = %q", got.Network.Proxy)
	}
	if got.Bucket.PreferPersonal {
		t.Errorf("prefer_personal should be false")
	}
	if got.Bucket.Branch != "master" {
		t.Errorf("branch = %q", got.Bucket.Branch)
	}
}

func TestLoadMissingFileUsesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatalf("load missing: %v", err)
	}
	if cfg.Bucket.Name != "aascer" || cfg.Bucket.Branch != "master" {
		t.Errorf("unexpected defaults: %+v", cfg.Bucket)
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("SCOOP_SP_BUCKET_DIR", `D:\override`)
	t.Setenv("SCOOP_SP_PROXY", "http://127.0.0.1:1080")
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Bucket.LocalPath != `D:\override` {
		t.Errorf("local_path = %q", cfg.Bucket.LocalPath)
	}
	if cfg.Network.Proxy != "http://127.0.0.1:1080" {
		t.Errorf("proxy = %q", cfg.Network.Proxy)
	}
}

func TestGetSet(t *testing.T) {
	cfg := Default()
	if err := cfg.Set("bucket.prefer_personal", "false"); err != nil {
		t.Fatal(err)
	}
	v, err := cfg.Get("bucket.prefer_personal")
	if err != nil || v != "false" {
		t.Fatalf("get = %q, %v", v, err)
	}
	if err := cfg.Set("bucket.prefer_personal", "notabool"); err == nil {
		t.Error("expected bool parse error")
	}
	if _, err := cfg.Get("no.such.key"); err == nil {
		t.Error("expected unknown key error")
	}
	if err := cfg.Set("no.such.key", "x"); err == nil {
		t.Error("expected unknown key error")
	}
}

func TestPathEnv(t *testing.T) {
	t.Setenv("SCOOP_SP_CONFIG", `D:\custom\config.toml`)
	if got := Path(); got != `D:\custom\config.toml` {
		t.Errorf("Path() = %q", got)
	}
}

func TestPathEnvLegacy(t *testing.T) {
	t.Setenv("SCOOP_SP_CONFIG", "")
	t.Setenv("SPCLI_CONFIG", `D:\legacy\config.toml`)
	if got := Path(); got != `D:\legacy\config.toml` {
		t.Errorf("Path() = %q", got)
	}
}
