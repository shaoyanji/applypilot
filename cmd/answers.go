package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shaoyanji/applypilot/internal/answers"
)

func cmdAnswers(e *env, args []string) error {
	fs := e.newFlags("answers")
	var label, options string
	var check bool
	fs.StringVar(&label, "label", "", "form label or question text")
	fs.StringVar(&options, "options", "", "comma-separated options the form offers")
	fs.BoolVar(&check, "check", false, "run the safety self-test battery")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if check {
		fails := answers.Check(answers.NewEvaluator(answers.DemoProfile()))
		n := len(answers.SafetyCases())
		if e.json {
			if err := e.printJSON(map[string]any{"cases": n, "failures": fails, "ok": len(fails) == 0}); err != nil {
				return err
			}
		} else if len(fails) == 0 {
			fmt.Fprintf(e.out, "answers --check: PASS (%d cases)\n", n)
		} else {
			for _, f := range fails {
				fmt.Fprintf(e.out, "FAIL %s\n", f)
			}
			fmt.Fprintf(e.out, "answers --check: FAIL (%d of %d cases)\n", len(fails), n)
		}
		if len(fails) > 0 {
			return errExit{1}
		}
		return nil
	}
	if strings.TrimSpace(label) == "" {
		return errors.New("--label is required (or use --check)")
	}
	if err := e.load(); err != nil {
		return err
	}
	if e.cfg.ProfileFile == "" {
		return errors.New("no profile: set profile_file in the config or APPLYPILOT_PROFILE")
	}
	p, err := answers.LoadProfile(e.cfg.ProfileFile)
	if err != nil {
		return err
	}
	var opts []string
	for _, o := range strings.Split(options, ",") {
		if o = strings.TrimSpace(o); o != "" {
			opts = append(opts, o)
		}
	}
	d := answers.NewEvaluator(p).Eval(label, opts)
	if e.json {
		return e.printJSON(d)
	}
	fmt.Fprintf(e.out, "%s: %q (rule %s) %s\n", d.Action, d.Answer, d.Rule, d.Reason)
	return nil
}
