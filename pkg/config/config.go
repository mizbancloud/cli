// Package config loads and stores the CLI configuration and resolves the
// effective API token and base URL.
//
// Precedence (highest first):
//
//	API token: MIZBANCLOUD_API_TOKEN, then the token saved by `mizban login`.
//	API URL:   MIZBANCLOUD_API_URL, then base_url from the config file, then DefaultBaseURL.
//
// Environment overrides are never written back to the config file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultBaseURL is the MizbanCloud API endpoint used when nothing else is configured.
	DefaultBaseURL = "https://auth.mizbancloud.com/api"

	// EnvToken overrides the stored API token.
	EnvToken = "MIZBANCLOUD_API_TOKEN"
	// EnvAPIURL overrides the API base URL.
	EnvAPIURL = "MIZBANCLOUD_API_URL"
	// EnvConfig points to an alternative config file.
	EnvConfig = "MIZBANCLOUD_CONFIG"
)

// Source tells where an effective setting came from.
type Source string

const (
	SourceNone    Source = ""
	SourceEnv     Source = "env"
	SourceFile    Source = "config"
	SourceDefault Source = "default"
)

// Config is the content of the config file. It only holds values read from
// (or to be written to) disk; use EffectiveToken and EffectiveBaseURL to get
// the values the CLI should actually use.
type Config struct {
	Token   string `yaml:"token,omitempty"`
	BaseURL string `yaml:"base_url,omitempty"`
}

// Path returns the config file location: $MIZBANCLOUD_CONFIG if set,
// otherwise ~/.mizbancloud/config.yaml.
func Path() string {
	if p := strings.TrimSpace(os.Getenv(EnvConfig)); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".mizbancloud", "config.yaml")
}

// Load reads the config file. A missing file yields an empty config and no error.
func Load() (*Config, error) {
	c := &Config{}
	data, err := os.ReadFile(Path())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return c, nil
		}
		return c, err
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		// Do not wrap the YAML error: it may quote file content (the token).
		return &Config{}, fmt.Errorf("config file %s is not valid YAML", Path())
	}
	return c, nil
}

// GetConfig returns the config from disk. An unreadable config file is
// reported on stderr and treated as empty.
func GetConfig() *Config {
	c, err := Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: ignoring config file: %v\n", err)
	}
	return c
}

// Save writes the config file with owner-only permissions.
func (c *Config) Save() error {
	path := Path()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	// WriteFile keeps the mode of an existing file; tighten it.
	return os.Chmod(path, 0o600)
}

// EffectiveToken returns the API token to use and where it came from.
func (c *Config) EffectiveToken() (string, Source) {
	if t := strings.TrimSpace(os.Getenv(EnvToken)); t != "" {
		return t, SourceEnv
	}
	if t := strings.TrimSpace(c.Token); t != "" {
		return t, SourceFile
	}
	return "", SourceNone
}

// EffectiveBaseURL returns the API base URL to use and where it came from.
func (c *Config) EffectiveBaseURL() (string, Source) {
	if u := strings.TrimSpace(os.Getenv(EnvAPIURL)); u != "" {
		return strings.TrimRight(u, "/"), SourceEnv
	}
	if u := strings.TrimSpace(c.BaseURL); u != "" {
		return strings.TrimRight(u, "/"), SourceFile
	}
	return DefaultBaseURL, SourceDefault
}

// SetToken stores token in the config file.
func (c *Config) SetToken(token string) error {
	c.Token = token
	return c.Save()
}

// SetBaseURL stores the API base URL in the config file.
func (c *Config) SetBaseURL(url string) error {
	c.BaseURL = url
	return c.Save()
}

// IsLoggedIn reports whether an API token is available (environment or file).
func (c *Config) IsLoggedIn() bool {
	t, _ := c.EffectiveToken()
	return t != ""
}

// Logout removes the stored token from the config file. It does not touch
// MIZBANCLOUD_API_TOKEN.
func (c *Config) Logout() error {
	c.Token = ""
	return c.Save()
}
