// Package cmd wires the applypilot subcommands to the internal packages.
package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
	"github.com/shaoyanji/applypilot/internal/config"
	"github.com/shaoyanji/applypilot/internal/delphi"
	"github.com/shaoyanji/applypilot/internal/ledger"
)

// env bundles what every command needs.
type env struct {
	ctx    context.Context
	out    io.Writer
	err    io.Writer
	cfg    *config.Config
	json   bool
	cfgArg string
	ver    string
}

type command struct {
	name, summary string
	run           func(e *env, args []string) error
}

var commands []command

func init() {
	commands = []command{
		{"doctor", "check config, profile, key files and endpoint reachability", cmdDoctor},
		{"appflow", "delphi appflow client: stats|get|list|update|upsert|document|emails", cmdAppflow},
		{"ledger", "post turn records to the ledger: post|flush", cmdLedger},
		{"seed", "pull LoopCV matches into appflow as scouted leads", cmdSeed},
		{"ingest", "apply ATS result JSONL files to appflow rows", cmdIngest},
		{"triage", "stage counts, follow-ups due, blocked and overdue rows", cmdTriage},
		{"answers", "evaluate a form label against the profile (safety policy)", cmdAnswers},
		{"apply", "classify apply URLs and build a dispatch plan", cmdApply},
		{"mcp", "run the stdio MCP server", cmdMCP},
		{"release", "cross-compile binaries into dist/ with SHA256SUMS", cmdRelease},
	}
}

// errExit is returned when a command already printed its diagnosis and only
// the exit status is left to set.
type errExit struct{ code int }

func (e errExit) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// Execute runs applypilot with args (without the program name) and returns the exit code.
func Execute(version string, args []string, stdout, stderr io.Writer) int {
	// Leading global flags (--config, --json) are moved to the end of the subcommand arguments.
	var lead []string
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		a := args[i]
		if a == "-h" || a == "--help" || a == "-help" {
			usage(stdout)
			return 0
		}
		lead = append(lead, a)
		i++
		if (a == "--config" || a == "-config") && i < len(args) {
			lead = append(lead, args[i])
			i++
		}
	}
	rest := args[i:]
	if len(rest) == 0 {
		usage(stderr)
		return 2
	}
	name := rest[0]
	switch name {
	case "help":
		usage(stdout)
		return 0
	case "version", "--version":
		fmt.Fprintln(stdout, "applypilot", version)
		return 0
	}
	for _, c := range commands {
		if c.name != name {
			continue
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		e := &env{ctx: ctx, out: stdout, err: stderr, ver: version}
		err := c.run(e, append(append([]string{}, rest[1:]...), lead...))
		switch {
		case err == nil, errors.Is(err, flag.ErrHelp):
			return 0
		default:
			var ee errExit
			if errors.As(err, &ee) {
				return ee.code
			}
			fmt.Fprintf(stderr, "applypilot %s: %v\n", name, err)
			return 1
		}
	}
	fmt.Fprintf(stderr, "applypilot: unknown command %q\n\n", name)
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "applypilot: unified job-search CLI\n\nUsage: applypilot [--config PATH] [--json] <command> [flags]\n\nCommands:")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-9s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, "  version   print the version\n\nRun 'applypilot <command> --help' for command flags.")
}

// newFlags makes a FlagSet with the global --config and --json flags.
func (e *env) newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("applypilot "+name, flag.ContinueOnError)
	fs.SetOutput(e.err)
	fs.StringVar(&e.cfgArg, "config", "", "config file (default $HOME/.config/applypilot/config.json)")
	fs.BoolVar(&e.json, "json", false, "JSON output")
	return fs
}

// parse parses flags interleaved with positionals and returns the positionals.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// load resolves the configuration after flags are parsed.
func (e *env) load() error {
	cfg, err := config.Load(e.cfgArg, nil)
	if err != nil {
		return err
	}
	e.cfg = cfg
	return nil
}

// appflow builds the appflow client for the configured endpoint.
func (e *env) appflow() (*appflow.Client, error) {
	dc, err := delphi.New(e.cfg.AppflowBase, e.cfg.AppflowIP, e.cfg.AppflowSocks, 30*time.Second)
	if err != nil {
		return nil, err
	}
	return appflow.New(dc), nil
}

func (e *env) printJSON(v any) error {
	enc := json.NewEncoder(e.out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (e *env) logf(format string, a ...any) { fmt.Fprintf(e.err, format+"\n", a...) }

// poster returns the ledger delivery function shared by the CLI and MCP.
func (e *env) poster(queueFlag string) func(ctx context.Context, subject, action, outcome string, claims []string) (any, error) {
	return func(ctx context.Context, subject, action, outcome string, claims []string) (any, error) {
		rec, err := ledger.Build(subject, action, outcome, "turn", claims, time.Now())
		if err != nil {
			return nil, err
		}
		s := ledger.SSH{Host: e.cfg.LedgerSSH, Token: e.cfg.LedgerToken()}
		return ledger.Post(ctx, s, ledger.QueuePath(queueFlag, e.cfg.StateDir()), rec)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
