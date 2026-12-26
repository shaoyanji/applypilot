package config

import (
	"os"
	"path/filepath"
	"testing"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaults(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none.json")+"x", env(nil))
	if err == nil {
		t.Fatal("explicit missing config must error")
	}
	_ = c
	t.Setenv("HOME", t.TempDir())
	c, err = Load("", env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.AppflowBase != DefaultBase || c.AppflowIP != DefaultIP || c.AppflowSocks != DefaultSocks || c.LedgerSSH != DefaultLedger {
		t.Fatalf("bad defaults: %+v", c)
	}
}

func TestPrecedenceFileThenEnv(t *testing.T) {
	p := write(t, `{"appflow_base":"https://file.example/","appflow_socks":"","appflow_ip":"1.2.3.4","ledger_ssh":"me@box","state_file":"/tmp/s.json"}`)
	c, err := Load(p, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.AppflowBase != "https://file.example" {
		t.Errorf("file base: %q", c.AppflowBase)
	}
	if c.AppflowSocks != "" {
		t.Errorf("empty socks in file must mean direct, got %q", c.AppflowSocks)
	}
	if c.LedgerSSH != "me@box" || c.AppflowIP != "1.2.3.4" {
		t.Errorf("file values lost: %+v", c)
	}

	c, err = Load(p, env(map[string]string{
		"APPFLOW_BASE": "https://env.example", "APPFLOW_SOCKS": "127.0.0.1:9", "APPFLOW_IP": "",
		"APPLYPILOT_STATE": "/tmp/other.json", "APPLYPILOT_PROFILE": "/tmp/p.json",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.AppflowBase != "https://env.example" || c.AppflowSocks != "127.0.0.1:9" || c.AppflowIP != "" {
		t.Errorf("env must override file: %+v", c)
	}
	if c.StateFile != "/tmp/other.json" || c.ProfileFile != "/tmp/p.json" {
		t.Errorf("state/profile env: %+v", c)
	}
}

func TestEnvEmptySocksForcesDirect(t *testing.T) {
	c, err := Load(write(t, `{}`), env(map[string]string{"APPFLOW_SOCKS": ""}))
	if err != nil {
		t.Fatal(err)
	}
	if c.AppflowSocks != "" {
		t.Fatalf("got %q", c.AppflowSocks)
	}
}

func TestBadJSON(t *testing.T) {
	if _, err := Load(write(t, `{nope`), env(nil)); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestLoopCVKeyPrecedence(t *testing.T) {
	dir := t.TempDir()
	kf := filepath.Join(dir, "k")
	if err := os.WriteFile(kf, []byte("LOOPCV_API_KEY=filekey\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := write(t, `{"loopcv_key_file":"`+kf+`"}`)
	c, _ := Load(p, env(nil))
	if k, err := c.LoopCVKey(); err != nil || k != "filekey" {
		t.Fatalf("file key: %q %v", k, err)
	}
	c, _ = Load(p, env(map[string]string{"LOOPCV_API_KEY": "envkey"}))
	if k, _ := c.LoopCVKey(); k != "envkey" {
		t.Fatalf("env key should win, got %q", k)
	}
	c, _ = Load(write(t, `{}`), env(nil))
	if _, err := c.LoopCVKey(); err == nil {
		t.Fatal("missing key must error")
	}
}

func TestStatePathAndSections(t *testing.T) {
	dir := t.TempDir()
	c := &Config{StateFile: dir}
	if got := c.StatePath(); got != filepath.Join(dir, "state.json") {
		t.Fatalf("dir state: %s", got)
	}
	s, err := LoadState(c.StatePath())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("a", map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, _ := LoadState(c.StatePath())
	_ = s2.Set("b", 2)
	_ = s2.Save()
	s3, _ := LoadState(c.StatePath())
	var a map[string]int
	if ok, _ := s3.Get("a", &a); !ok || a["n"] != 1 {
		t.Fatalf("section a lost: %v", a)
	}
	var b int
	if ok, _ := s3.Get("b", &b); !ok || b != 2 {
		t.Fatalf("section b: %d", b)
	}
}
