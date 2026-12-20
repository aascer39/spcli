package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Scoop   ScoopConfig   `toml:"scoop"`
	Bucket  BucketConfig  `toml:"bucket"`
	Network NetworkConfig `toml:"network"`
	Github  GithubConfig  `toml:"github"`
	UI      UIConfig      `toml:"ui"`
}

type ScoopConfig struct {
	Root string `toml:"root"`
}

type BucketConfig struct {
	Name           string `toml:"name"`
	Repo           string `toml:"repo"`
	Branch         string `toml:"branch"`
	LocalPath      string `toml:"local_path"`
	PreferPersonal bool   `toml:"prefer_personal"`
}

type NetworkConfig struct {
	Proxy string `toml:"proxy"`
}

type GithubConfig struct {
	UseGH bool `toml:"use_gh"`
}

type UIConfig struct {
	Lang  string `toml:"lang"`
	Color string `toml:"color"`
}

// Default returns the built-in defaults.
func Default() *Config {
	home, _ := os.UserHomeDir()
	return &Config{
		Bucket: BucketConfig{
			Name:           "aascer",
			Repo:           "https://github.com/aascer39/aascer-bucket.git",
			Branch:         "master",
			LocalPath:      filepath.Join(home, "aascer-bucket"),
			PreferPersonal: true,
		},
		Github: GithubConfig{UseGH: true},
		UI:     UIConfig{Lang: "zh", Color: "auto"},
	}
}

func firstEnv(names ...string) string {
	for _, name := range names {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

// Path returns the config file path, honouring SCOOP_SP_CONFIG (legacy
// SPCLI_CONFIG is accepted). If the new default does not exist but the legacy
// config does, the legacy file is used so existing installations keep working.
func Path() string {
	if p := firstEnv("SCOOP_SP_CONFIG", "SPCLI_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	path := filepath.Join(dir, "scoop-sp", "config.toml")
	if _, err := os.Stat(path); err != nil {
		legacy := filepath.Join(dir, "spcli", "config.toml")
		if _, lerr := os.Stat(legacy); lerr == nil {
			return legacy
		}
	}
	return path
}

// Load reads the config file on top of defaults. A missing file is not an error.
func Load(path string) (*Config, error) {
	if path == "" {
		path = Path()
	}
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("读取配置 %s 失败: %w", path, err)
		}
		applyEnv(cfg)
		return cfg, nil
	}
	if _, err := toml.Decode(string(data), cfg); err != nil {
		return nil, fmt.Errorf("解析配置 %s 失败: %w", path, err)
	}
	applyEnv(cfg)
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := firstEnv("SCOOP_SP_BUCKET_DIR", "SPCLI_BUCKET_DIR"); v != "" {
		cfg.Bucket.LocalPath = v
	}
	if v := firstEnv("SCOOP_SP_BUCKET_NAME", "SPCLI_BUCKET_NAME"); v != "" {
		cfg.Bucket.Name = v
	}
	if v := firstEnv("SCOOP_SP_PROXY", "SPCLI_PROXY"); v != "" {
		cfg.Network.Proxy = v
	}
}

// Save writes the config file, creating parent directories as needed.
func (c *Config) Save(path string) error {
	if path == "" {
		path = Path()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var sb strings.Builder
	enc := toml.NewEncoder(&sb)
	if err := enc.Encode(c); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}

// Keys lists every supported config key.
func Keys() []string {
	return []string{
		"scoop.root",
		"bucket.name",
		"bucket.repo",
		"bucket.branch",
		"bucket.local_path",
		"bucket.prefer_personal",
		"network.proxy",
		"github.use_gh",
		"ui.lang",
		"ui.color",
	}
}

// Get returns the string form of a config value.
func (c *Config) Get(key string) (string, error) {
	switch key {
	case "scoop.root":
		return c.Scoop.Root, nil
	case "bucket.name":
		return c.Bucket.Name, nil
	case "bucket.repo":
		return c.Bucket.Repo, nil
	case "bucket.branch":
		return c.Bucket.Branch, nil
	case "bucket.local_path":
		return c.Bucket.LocalPath, nil
	case "bucket.prefer_personal":
		return strconv.FormatBool(c.Bucket.PreferPersonal), nil
	case "network.proxy":
		return c.Network.Proxy, nil
	case "github.use_gh":
		return strconv.FormatBool(c.Github.UseGH), nil
	case "ui.lang":
		return c.UI.Lang, nil
	case "ui.color":
		return c.UI.Color, nil
	}
	return "", fmt.Errorf("未知配置项: %s（可用: %s）", key, strings.Join(Keys(), ", "))
}

// Set updates a config value from its string form.
func (c *Config) Set(key, value string) error {
	switch key {
	case "scoop.root":
		c.Scoop.Root = value
	case "bucket.name":
		c.Bucket.Name = value
	case "bucket.repo":
		c.Bucket.Repo = value
	case "bucket.branch":
		c.Bucket.Branch = value
	case "bucket.local_path":
		c.Bucket.LocalPath = value
	case "bucket.prefer_personal":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("%s 需要 true/false: %w", key, err)
		}
		c.Bucket.PreferPersonal = b
	case "network.proxy":
		c.Network.Proxy = value
	case "github.use_gh":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("%s 需要 true/false: %w", key, err)
		}
		c.Github.UseGH = b
	case "ui.lang":
		c.UI.Lang = value
	case "ui.color":
		c.UI.Color = value
	default:
		return fmt.Errorf("未知配置项: %s（可用: %s）", key, strings.Join(Keys(), ", "))
	}
	return nil
}
