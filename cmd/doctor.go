package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/answers"
	"github.com/shaoyanji/applypilot/internal/config"
)

type check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // PASS or FAIL
	Detail string `json:"detail,omitempty"`
	Fatal  bool   `json:"fatal,omitempty"`
}

func cmdDoctor(e *env, args []string) error {
	fs := e.newFlags("doctor")
	fs.Usage = func() {
		fmt.Fprintln(e.err, "Usage: applypilot doctor [--config PATH] [--json]\n\nChecks the config file, profile, key file permissions, appflow reachability\nand (when cdp_url is set) the Chrome DevTools endpoint. Exits 1 on a fatal failure.")
		fs.PrintDefaults()
	}
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var checks []check
	add := func(name string, ok bool, fatal bool, detail string, a ...any) {
		st := "PASS"
		if !ok {
			st = "FAIL"
		}
		checks = append(checks, check{name, st, fmt.Sprintf(detail, a...), fatal && !ok})
	}

	cfg, err := config.Load(e.cfgArg, nil)
	if err != nil {
		add("config", false, true, "%v", err)
		return e.finishDoctor(checks)
	}
	e.cfg = cfg
	if cfg.Path == "" {
		add("config", true, false, "no config file at %s; using defaults and env", config.DefaultPath())
	} else {
		add("config", true, false, "%s", cfg.Path)
	}

	// Profile: optional, but if configured it must load and pass the safety self-test.
	if cfg.ProfileFile == "" {
		add("profile", false, false, "profile_file not set (needed by answers; set APPLYPILOT_PROFILE)")
	} else if _, err := answers.LoadProfile(cfg.ProfileFile); err != nil {
		add("profile", false, false, "%v", err)
	} else {
		add("profile", true, false, "%s (%s)", cfg.ProfileFile, modeNote(cfg.ProfileFile))
	}

	// Key file: only presence and mode are reported, never content.
	if _, ok := os.LookupEnv("LOOPCV_API_KEY"); ok && os.Getenv("LOOPCV_API_KEY") != "" {
		add("loopcv_key", true, false, "from LOOPCV_API_KEY")
	} else if cfg.LoopCVKeyFile == "" {
		add("loopcv_key", false, false, "LOOPCV_API_KEY unset and loopcv_key_file not configured (needed by seed)")
	} else if fi, err := os.Stat(cfg.LoopCVKeyFile); err != nil {
		add("loopcv_key", false, false, "%v", err)
	} else if fi.Mode().Perm()&0o077 != 0 {
		add("loopcv_key", false, false, "%s is mode %04o; chmod 600 it", cfg.LoopCVKeyFile, fi.Mode().Perm())
	} else {
		add("loopcv_key", true, false, "%s (mode %04o)", cfg.LoopCVKeyFile, fi.Mode().Perm())
	}

	// appflow
	socks := cfg.AppflowSocks
	if socks == "" {
		socks = "direct"
	}
	if af, err := e.appflow(); err != nil {
		add("appflow", false, true, "%v", err)
	} else {
		cctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
		rows, err := af.Export(cctx)
		cancel()
		if err != nil {
			add("appflow", false, true, "%s via %s: %v", cfg.AppflowBase, socks, err)
		} else {
			add("appflow", true, true, "%s via %s: %d rows", cfg.AppflowBase, socks, len(rows))
		}
	}

	if cfg.CDPURL != "" {
		cdpCheck(e.ctx, cfg.CDPURL, &checks)
	}
	if cfg.Driver != "" {
		if _, err := os.Stat(cfg.Driver); err != nil {
			add("driver", false, false, "%v", err)
		} else {
			add("driver", true, false, "%s", cfg.Driver)
		}
	}
	return e.finishDoctor(checks)
}

func modeNote(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return "unreadable"
	}
	return fmt.Sprintf("mode %04o", fi.Mode().Perm())
}

func cdpCheck(ctx context.Context, base string, checks *[]check) bool {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(base, "/")+"/json/version", nil)
	if err != nil {
		*checks = append(*checks, check{Name: "cdp", Status: "FAIL", Detail: err.Error()})
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		*checks = append(*checks, check{Name: "cdp", Status: "FAIL", Detail: err.Error()})
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != 200 {
		*checks = append(*checks, check{Name: "cdp", Status: "FAIL", Detail: resp.Status})
		return false
	}
	*checks = append(*checks, check{Name: "cdp", Status: "PASS", Detail: base})
	return true
}

func (e *env) finishDoctor(checks []check) error {
	fatal := false
	for _, c := range checks {
		fatal = fatal || c.Fatal
	}
	if e.json {
		if err := e.printJSON(map[string]any{"ok": !fatal, "checks": checks}); err != nil {
			return err
		}
	} else {
		for _, c := range checks {
			fmt.Fprintf(e.out, "%s: %s %s\n", c.Name, c.Status, c.Detail)
		}
	}
	if fatal {
		return errExit{1}
	}
	return nil
}
