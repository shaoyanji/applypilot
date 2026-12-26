package cmd

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/config"
	"github.com/shaoyanji/applypilot/internal/ingest"
	"github.com/shaoyanji/applypilot/internal/loopcv"
	"github.com/shaoyanji/applypilot/internal/triage"
)

// openState loads the state file, honouring a --state override.
func (e *env) openState(override string) (*config.State, error) {
	if override != "" {
		e.cfg.StateFile = override
	}
	return config.LoadState(e.cfg.StatePath())
}

func cmdSeed(e *env, args []string) error {
	fs := e.newFlags("seed")
	var dry bool
	var max int
	var searchID, state string
	var minScore float64
	fs.Float64Var(&minScore, "min-score", loopcv.MinScore, "minimum LoopCV matching score (0..1)")
	fs.BoolVar(&dry, "dry-run", false, "show what would be written")
	fs.IntVar(&max, "max", 0, "write at most N leads this run (0 = pacing limit)")
	fs.StringVar(&searchID, "search-id", "", "only this LoopCV search id (comma-separated for several)")
	fs.StringVar(&state, "state", "", "state JSON path (default from config/APPLYPILOT_STATE)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if err := e.load(); err != nil {
		return err
	}
	key, err := e.cfg.LoopCVKey()
	if err != nil {
		return err
	}
	af, err := e.appflow()
	if err != nil {
		return err
	}
	st, err := e.openState(state)
	if err != nil {
		return err
	}
	var pace loopcv.Pace
	if _, err := st.Get("seed", &pace); err != nil {
		return err
	}
	o := loopcv.Options{Max: max, DryRun: dry, MinScore: minScore, Key: key, SkipTitle: loopcv.DefaultSkipTitle, Log: e.logf}
	for _, s := range strings.Split(searchID, ",") {
		if s = strings.TrimSpace(s); s != "" {
			o.SearchIDs = append(o.SearchIDs, s)
		}
	}
	sum, err := loopcv.Seed(e.ctx, loopcv.NewClient("", key), af, &pace, o)
	if !dry && sum.Written > 0 {
		// Persist the pace even when a later step failed: leads were written.
		if serr := st.Set("seed", pace); serr == nil {
			if serr = st.Save(); serr != nil {
				e.logf("warning: saving pace state: %v", serr)
			}
		}
	}
	if err != nil {
		return err
	}
	if e.json {
		return e.printJSON(sum)
	}
	fmt.Fprintf(e.out, "checked=%d written=%d skipped=%d errors=%d budget=%d dry_run=%v\n",
		sum.Checked, sum.Written, sum.Skipped, sum.Errors, sum.Budget, sum.DryRun)
	if len(sum.ErrorSamples) > 0 {
		fmt.Fprintf(e.out, "error samples (%d of %d):\n", len(sum.ErrorSamples), sum.Errors)
		for _, m := range sum.ErrorSamples {
			fmt.Fprintf(e.out, "  - %s\n", m)
		}
	}
	if sum.Errors > 0 {
		return errExit{1}
	}
	return nil
}

func cmdIngest(e *env, args []string) error {
	fs := e.newFlags("ingest")
	fs.Usage = func() {
		fmt.Fprintln(e.err, "Usage: applypilot ingest [--dry-run] [--state PATH] <results.jsonl...>")
		fs.PrintDefaults()
	}
	var dry bool
	var state string
	fs.BoolVar(&dry, "dry-run", false, "decide but do not write")
	fs.StringVar(&state, "state", "", "state JSON path (default from config/APPLYPILOT_STATE)")
	files, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("usage: applypilot ingest [--dry-run] [--state PATH] <results.jsonl...>")
	}
	if err := e.load(); err != nil {
		return err
	}
	results, err := ingest.ParseFiles(files)
	if err != nil {
		return err
	}
	af, err := e.appflow()
	if err != nil {
		return err
	}
	rows, err := af.Export(e.ctx)
	if err != nil {
		return err
	}
	st, err := e.openState(state)
	if err != nil {
		return err
	}
	seen := ingest.Seen{}
	if _, err := st.Get("ingest", &seen); err != nil {
		return err
	}
	sum := ingest.Run(e.ctx, rows, results, seen, af, ingest.Options{DryRun: dry, Now: time.Now(), Log: e.logf})
	if !dry {
		if err := st.Set("ingest", seen); err != nil {
			return err
		}
		if err := st.Save(); err != nil {
			return err
		}
	}
	if e.json {
		return e.printJSON(sum)
	}
	fmt.Fprintln(e.out, sum.String())
	if sum.Errors > 0 {
		return errExit{1}
	}
	return nil
}

func cmdTriage(e *env, args []string) error {
	fs := e.newFlags("triage")
	var days int
	var due, stage string
	fs.IntVar(&days, "due-days", 7, "follow-ups due within N days")
	fs.StringVar(&due, "due", "", "follow-ups up to and including YYYY-MM-DD (overrides --due-days)")
	fs.StringVar(&stage, "stage", "", "restrict to one stage")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	o := triage.Options{DueDays: days, Stage: stage}
	if due != "" {
		t, ok := triage.ParseDate(due)
		if !ok {
			return fmt.Errorf("--due %q is not YYYY-MM-DD", due)
		}
		o.DueBy = &t
	}
	if err := e.load(); err != nil {
		return err
	}
	af, err := e.appflow()
	if err != nil {
		return err
	}
	rows, err := af.Export(e.ctx)
	if err != nil {
		return err
	}
	rep := triage.Compute(rows, o)
	if e.json {
		return e.printJSON(rep)
	}
	fmt.Fprint(e.out, rep.Text())
	return nil
}
