package cmd

import (
	"errors"
	"time"

	"github.com/shaoyanji/applypilot/internal/adapters"
	"github.com/shaoyanji/applypilot/internal/appflow"
)

func cmdApply(e *env, args []string) error {
	fs := e.newFlags("apply")
	fs.Usage = func() {
		e.logf("Usage: applypilot apply [--plan | --exec [--prep]] [--check-url] [--offline] [URL...]\n\n" +
			"Default is --plan: classify URLs (or every scouted/prep/lead row) and print a JSON dispatch\n" +
			"plan. --exec runs the configured driver with --dry (or --prep); applypilot never reports a\n" +
			"submission as confirmed and never solves captchas.")
		fs.PrintDefaults()
	}
	var plan, execute, prep, checkURL, offline bool
	fs.BoolVar(&plan, "plan", false, "print the dispatch plan (default)")
	fs.BoolVar(&execute, "exec", false, "run the external driver for dispatchable entries")
	fs.BoolVar(&prep, "prep", false, "with --exec: prepare only (driver --prep)")
	fs.BoolVar(&checkURL, "check-url", false, "check that each URL still resolves")
	fs.BoolVar(&offline, "offline", false, "skip the appflow export (no dedupe against applied rows)")
	urls, err := parse(fs, args)
	if err != nil {
		return err
	}
	if plan && execute {
		return errors.New("--plan and --exec are mutually exclusive")
	}
	if err := e.load(); err != nil {
		return err
	}
	var rows []appflow.Row
	if !offline {
		af, err := e.appflow()
		if err != nil {
			return err
		}
		if rows, err = af.Export(e.ctx); err != nil {
			return err
		}
	} else if len(urls) == 0 {
		return errors.New("--offline needs explicit URLs")
	}
	p := adapters.BuildPlan(e.ctx, rows, urls, adapters.PlanOptions{CheckURL: checkURL, Now: time.Now()})
	if !execute {
		return e.printJSON(p)
	}
	p.Mode = "exec"
	res, err := adapters.Exec(e.ctx, p, e.cfg.Driver, e.cfg.CDPURL, prep)
	if err != nil {
		return err
	}
	return e.printJSON(map[string]any{"plan": p, "results": res})
}
