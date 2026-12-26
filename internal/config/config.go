// Package config loads applypilot settings: defaults, then the JSON config file,
// then environment overrides. Command-line flags are applied by callers on top.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Defaults for the delphi appflow endpoint.
const (
	DefaultBase   = "https://delphi.cloudforest-kardashev.ts.net:8452"
	DefaultIP     = "100.123.145.53"
	DefaultSocks  = "127.0.0.1:1055"
	DefaultLedger = "root@delphi"
)

// Config is the resolved configuration. It never holds secret values, only the
// paths to files that do.
type Config struct {
	AppflowBase   string `json:"appflow_base"`
	AppflowIP     string `json:"appflow_ip"`
	AppflowSocks  string `json:"appflow_socks"`
	LoopCVKeyFile string `json:"loopcv_key_file"`
	ProfileFile   string `json:"profile_file"`
	StateFile     string `json:"state_file"`
	CDPURL        string `json:"cdp_url"`
	LedgerSSH     string `json:"ledger_ssh"`
	Driver        string `json:"driver"`

	// Path is the config file that was read ("" when none existed).
	Path string `json:"-"`
	// Explicit is true when the path came from --config.
	Explicit bool `json:"-"`

	getenv func(string) (string, bool)
}

// DefaultPath returns $HOME/.config/applypilot/config.json.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".config", "applypilot", "config.json")
	}
	return filepath.Join(home, ".config", "applypilot", "config.json")
}

// OSEnv looks a variable up in the process environment.
func OSEnv(k string) (string, bool) { return os.LookupEnv(k) }

// Load resolves the configuration. path "" means the default location, which
// may be absent. An explicit path that does not exist is an error. getenv may be
// nil to use the process environment.
func Load(path string, getenv func(string) (string, bool)) (*Config, error) {
	if getenv == nil {
		getenv = OSEnv
	}
	c := &Config{
		AppflowBase:  DefaultBase,
		AppflowIP:    DefaultIP,
		AppflowSocks: DefaultSocks,
		LedgerSSH:    DefaultLedger,
		getenv:       getenv,
	}
	if path == "" {
		path = DefaultPath()
	} else {
		c.Explicit = true
	}
	path = expand(path)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		var raw struct {
			AppflowBase   *string `json:"appflow_base"`
			AppflowIP     *string `json:"appflow_ip"`
			AppflowSocks  *string `json:"appflow_socks"`
			LoopCVKeyFile *string `json:"loopcv_key_file"`
			ProfileFile   *string `json:"profile_file"`
			StateFile     *string `json:"state_file"`
			CDPURL        *string `json:"cdp_url"`
			LedgerSSH     *string `json:"ledger_ssh"`
			Driver        *string `json:"driver"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return c, fmt.Errorf("config %s: %w", path, err)
		}
		set := func(dst *string, src *string) {
			if src != nil {
				*dst = *src
			}
		}
		set(&c.AppflowBase, raw.AppflowBase)
		set(&c.AppflowIP, raw.AppflowIP)
		set(&c.AppflowSocks, raw.AppflowSocks)
		set(&c.LoopCVKeyFile, raw.LoopCVKeyFile)
		set(&c.ProfileFile, raw.ProfileFile)
		set(&c.StateFile, raw.StateFile)
		set(&c.CDPURL, raw.CDPURL)
		set(&c.LedgerSSH, raw.LedgerSSH)
		set(&c.Driver, raw.Driver)
		c.Path = path
	case errors.Is(err, os.ErrNotExist):
		if c.Explicit {
			return c, fmt.Errorf("config %s: %w", path, err)
		}
	default:
		return c, fmt.Errorf("config %s: %w", path, err)
	}

	// Environment overrides. APPFLOW_SOCKS may be set to "" to force direct.
	if v, ok := getenv("APPFLOW_BASE"); ok && v != "" {
		c.AppflowBase = v
	}
	if v, ok := getenv("APPFLOW_IP"); ok {
		c.AppflowIP = v
	}
	if v, ok := getenv("APPFLOW_SOCKS"); ok {
		c.AppflowSocks = v
	}
	if v, ok := getenv("APPLYPILOT_PROFILE"); ok && v != "" {
		c.ProfileFile = v
	}
	if v, ok := getenv("APPLYPILOT_STATE"); ok && v != "" {
		c.StateFile = v
	}
	c.AppflowBase = strings.TrimRight(c.AppflowBase, "/")
	for _, p := range []*string{&c.LoopCVKeyFile, &c.ProfileFile, &c.StateFile, &c.Driver} {
		*p = expand(*p)
	}
	return c, nil
}

func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// LoopCVKey returns the LoopCV API key from LOOPCV_API_KEY or loopcv_key_file.
// The value must never be printed.
func (c *Config) LoopCVKey() (string, error) {
	if v, ok := c.env("LOOPCV_API_KEY"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), nil
	}
	if c.LoopCVKeyFile == "" {
		return "", errors.New("LOOPCV_API_KEY is not set and loopcv_key_file is not configured")
	}
	data, err := os.ReadFile(c.LoopCVKeyFile)
	if err != nil {
		return "", fmt.Errorf("read loopcv_key_file: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "LOOPCV_API_KEY=")
		if line != "" && !strings.HasPrefix(line, "#") {
			return strings.Trim(line, `"'`), nil
		}
	}
	return "", errors.New("loopcv_key_file is empty")
}

// LedgerToken returns APPLYPILOT_LEDGER_TOKEN, or "" when the remote host's
// /run/secrets/agent-turns-token should be used instead.
func (c *Config) LedgerToken() string {
	v, _ := c.env("APPLYPILOT_LEDGER_TOKEN")
	return strings.TrimSpace(v)
}

func (c *Config) env(k string) (string, bool) {
	if c.getenv == nil {
		return OSEnv(k)
	}
	return c.getenv(k)
}

// StatePath is the shared state JSON file. A state setting that is an existing
// directory or ends in a path separator names the directory that holds state.json.
func (c *Config) StatePath() string {
	p := c.StateFile
	if p == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "state.json"
		}
		return filepath.Join(home, ".local", "state", "applypilot", "state.json")
	}
	if strings.HasSuffix(p, "/") || strings.HasSuffix(p, string(filepath.Separator)) {
		return filepath.Join(p, "state.json")
	}
	if fi, err := os.Stat(p); err == nil && fi.IsDir() {
		return filepath.Join(p, "state.json")
	}
	return p
}

// StateDir is the directory that holds state files (queue, pace counters).
func (c *Config) StateDir() string { return filepath.Dir(c.StatePath()) }
