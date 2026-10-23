package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	APIKey          string `yaml:"api_key"`
	BaseURL         string `yaml:"base_url"`
	Model           string `yaml:"model"`
	JevEndpoint     string `yaml:"jev_endpoint"`
	JevAPIKey       string `yaml:"jev_api_key"`
	MAALibPath      string `yaml:"maa_lib_path"`
	MAAResourcePath string `yaml:"maa_resource_path"`
	ADBPath         string `yaml:"adb_path"`
	RuntimeDir      string `yaml:"runtime_dir"`
	TimeoutSeconds  int    `yaml:"timeout_seconds"`
}

func HomeDir() string {
	h, e := os.UserHomeDir()
	if e != nil {
		return ".aliceloop"
	}
	return filepath.Join(h, ".aliceloop")
}
func Load() (Config, error) {
	c := Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini", ADBPath: "adb", RuntimeDir: filepath.Join(HomeDir(), "runtime"), TimeoutSeconds: 30}
	b, e := os.ReadFile(filepath.Join(HomeDir(), "config.yaml"))
	if e == nil {
		if e = yaml.Unmarshal(b, &c); e != nil {
			return c, e
		}
	} else if !os.IsNotExist(e) {
		return c, e
	}
	for name, p := range map[string]*string{"API_KEY": &c.APIKey, "BASE_URL": &c.BaseURL, "MODEL": &c.Model, "JEV_ENDPOINT": &c.JevEndpoint, "JEV_API_KEY": &c.JevAPIKey, "MAA_LIB_PATH": &c.MAALibPath, "MAA_RESOURCE_PATH": &c.MAAResourcePath, "ADB_PATH": &c.ADBPath, "RUNTIME_DIR": &c.RuntimeDir} {
		if v, ok := os.LookupEnv("ALICELOOP_" + name); ok {
			*p = v
		}
	}
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 600 {
		return c, fmt.Errorf("timeout_seconds must be 1–600")
	}
	for _, s := range []string{c.BaseURL, c.JevEndpoint} {
		if s == "" {
			continue
		}
		u, e := url.Parse(s)
		if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return c, fmt.Errorf("invalid API URL")
		}
	}
	return c, nil
}
func (c Config) Timeout() time.Duration { return time.Duration(c.TimeoutSeconds) * time.Second }
