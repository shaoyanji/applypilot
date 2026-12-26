package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func run(args ...string) (int, string, string) {
	var o, e bytes.Buffer
	c := Execute("test", args, &o, &e)
	return c, o.String(), e.String()
}

func TestAnswersCheck(t *testing.T) {
	c, out, _ := run("answers", "--check")
	if c != 0 || !strings.Contains(out, "PASS") {
		t.Fatalf("code=%d out=%s", c, out)
	}
}

func TestHelpAndUnknown(t *testing.T) {
	if c, _, _ := run("doctor", "--help"); c != 0 {
		t.Fatalf("doctor --help exit %d", c)
	}
	if c, _, _ := run("nope"); c != 2 {
		t.Fatalf("unknown command exit %d", c)
	}
	if c, out, _ := run("version"); c != 0 || !strings.Contains(out, "test") {
		t.Fatalf("version: %d %s", c, out)
	}
}

func TestLedgerDryRunLeadingGlobalFlags(t *testing.T) {
	long := strings.Repeat("x", 600)
	c, out, errs := run("--json", "ledger", "post", "subj", long, "--dry-run", "--outcome", "blocked")
	if c != 0 {
		t.Fatalf("code=%d err=%s", c, errs)
	}
	if !strings.Contains(out, `"source":"hermes"`) || !strings.Contains(out, `"outcome":"blocked"`) || strings.Contains(out, long) {
		t.Fatalf("record: %s", out)
	}
	if c, _, _ := run("ledger", "post", "s", "a", "--dry-run", "--outcome", "bogus"); c == 0 {
		t.Fatal("bad outcome must fail")
	}
}

func TestFitValidatedBeforeNetwork(t *testing.T) {
	// An unreachable base must not matter: bad fit is rejected locally.
	t.Setenv("APPFLOW_BASE", "http://127.0.0.1:1")
	t.Setenv("APPFLOW_SOCKS", "")
	c, _, errs := run("appflow", "upsert", "--id", "x", "--fit", "9")
	if c == 0 || !strings.Contains(errs, "fit") {
		t.Fatalf("code=%d err=%s", c, errs)
	}
}
