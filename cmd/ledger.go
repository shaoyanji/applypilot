package cmd

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/ledger"
)

func cmdLedger(e *env, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(e.out, "Usage:\n  applypilot ledger post <subject> <action> [--outcome done|in_progress|blocked|failed]\n"+
			"                       [--claims a,b] [--queue FILE] [--dry-run]\n  applypilot ledger flush <queue>")
		return nil
	}
	sub, rest := args[0], args[1:]
	fs := e.newFlags("ledger " + sub)
	var outcome, claims, queue string
	var dry bool
	switch sub {
	case "post":
		fs.StringVar(&outcome, "outcome", "done", "done|in_progress|blocked|failed")
		fs.StringVar(&claims, "claims", "", "comma-separated claims")
		fs.StringVar(&queue, "queue", "", "queue file used when delivery fails")
		fs.BoolVar(&dry, "dry-run", false, "print the record, do not send")
	case "flush":
	default:
		return fmt.Errorf("unknown ledger subcommand %q", sub)
	}
	pos, err := parse(fs, rest)
	if err != nil {
		return err
	}
	if err := e.load(); err != nil {
		return err
	}
	sender := ledger.SSH{Host: e.cfg.LedgerSSH, Token: e.cfg.LedgerToken()}
	if sub == "flush" {
		if len(pos) != 1 {
			return errors.New("usage: applypilot ledger flush <queue>")
		}
		res, err := ledger.Flush(e.ctx, sender, pos[0])
		if err != nil {
			return err
		}
		if e.json {
			return e.printJSON(res)
		}
		fmt.Fprintf(e.out, "sent=%d kept=%d\n", res.Sent, res.Kept)
		if res.Kept > 0 {
			return errExit{1}
		}
		return nil
	}
	if len(pos) != 2 {
		return errors.New("usage: applypilot ledger post <subject> <action> [flags]")
	}
	var cl []string
	if claims != "" {
		cl = strings.Split(claims, ",")
	}
	if dry {
		rec, err := ledger.Build(pos[0], pos[1], outcome, "turn", cl, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(e.out, "%s\n", rec.JSON())
		return nil
	}
	res, err := e.poster(queue)(e.ctx, pos[0], pos[1], outcome, cl)
	if err != nil {
		return err
	}
	pr := res.(ledger.PostResult)
	if e.json {
		return e.printJSON(pr)
	}
	switch {
	case pr.Sent:
		fmt.Fprintf(e.out, "sent %s\n", pr.Record.ID)
	case pr.Queued:
		fmt.Fprintf(e.out, "delivery failed (%s); queued %s in %s (%d pending)\n", pr.Error, pr.Record.ID, pr.Queue, pr.Pending)
		return errExit{1}
	}
	return nil
}
