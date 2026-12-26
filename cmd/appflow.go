package cmd

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

func cmdAppflow(e *env, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(e.out, "Usage: applypilot appflow <stats|get|list|update|upsert|document|emails> [flags]\n\n"+
			"  stats                          stage counts from the export\n"+
			"  get <id>                       one application\n"+
			"  list [--stage S --status S --query Q --limit N]\n"+
			"  update --id ID --stage S --status S --next-action A [--fit N]   (all four required)\n"+
			"  upsert --id ID [--company --title --url --stage --status --fit --next-action --origin\n"+
			"         --document-kind K --document-text T]\n"+
			"  document --id ID --kind K --text T [--source S]\n"+
			"  emails [--q QUERY | --lim N]")
		return nil
	}
	sub, rest := args[0], args[1:]
	fs := e.newFlags("appflow " + sub)
	var (
		stage, status, query, id, company, title, url, next, origin string
		docKind, docText, source, q                                 string
		fit, limit, lim                                             int
	)
	switch sub {
	case "list":
		fs.StringVar(&stage, "stage", "", "stage filter")
		fs.StringVar(&status, "status", "", "substring of status")
		fs.StringVar(&query, "query", "", "substring of company or role")
		fs.IntVar(&limit, "limit", 25, "max rows")
	case "update", "upsert":
		fs.StringVar(&id, "id", "", "application id")
		fs.StringVar(&company, "company", "", "company")
		fs.StringVar(&title, "title", "", "role title")
		fs.StringVar(&url, "url", "", "apply URL")
		fs.StringVar(&stage, "stage", "", "stage")
		fs.StringVar(&status, "status", "", "status")
		fs.IntVar(&fit, "fit", 0, "fit 1-5")
		fs.StringVar(&next, "next-action", "", "next action")
		fs.StringVar(&origin, "origin", "", "origin")
		if sub == "upsert" {
			fs.StringVar(&docKind, "document-kind", "", "attach a document of this kind (needs --document-text)")
			fs.StringVar(&docText, "document-text", "", "document body (job description)")
		}
	case "document":
		fs.StringVar(&id, "id", "", "application id")
		fs.StringVar(&docKind, "kind", "", "document kind")
		fs.StringVar(&docText, "text", "", "document body")
		fs.StringVar(&source, "source", "", "source label")
	case "emails":
		fs.StringVar(&q, "q", "", "fuzzy query")
		fs.IntVar(&lim, "lim", 15, "rows when listing")
	case "stats", "get":
	default:
		return fmt.Errorf("unknown appflow subcommand %q", sub)
	}
	pos, err := parse(fs, rest)
	if err != nil {
		return err
	}
	if err := e.load(); err != nil {
		return err
	}
	af, err := e.appflow()
	if err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	switch sub {
	case "stats":
		rows, err := af.Export(e.ctx)
		if err != nil {
			return err
		}
		st := appflow.ComputeStats(rows)
		if e.json {
			return e.printJSON(st)
		}
		fmt.Fprintf(e.out, "total: %d\n", st.Total)
		for _, k := range sortedKeys(st.ByStage) {
			fmt.Fprintf(e.out, "%-12s %d\n", k, st.ByStage[k])
		}
		return nil
	case "get":
		if len(pos) != 1 {
			return errors.New("usage: applypilot appflow get <id>")
		}
		r, err := af.Get(e.ctx, pos[0])
		if err != nil {
			return err
		}
		return e.printJSON(r)
	case "list":
		rows, err := af.Export(e.ctx)
		if err != nil {
			return err
		}
		matched, out := appflow.List(rows, appflow.FilterOpts{Stage: stage, Status: status, Query: query, Limit: limit})
		if e.json {
			return e.printJSON(map[string]any{"matched": matched, "returned": len(out), "rows": out})
		}
		for _, r := range out {
			fmt.Fprintf(e.out, "%-24s %-10s fit=%-2s %s | %s | %s\n", r.Str("id"), r.Str("stage"), r.Str("fit"),
				r.Str("company"), r.Str("role"), r.Str("nextAction"))
		}
		fmt.Fprintf(e.out, "%d of %d\n", len(out), matched)
		return nil
	case "update", "upsert":
		f := map[string]any{"id": id}
		put := func(k, v string) {
			if v != "" {
				f[k] = v
			}
		}
		put("company", company)
		put("role", title)
		put("applyUrl", url)
		put("stage", stage)
		put("status", status)
		put("nextAction", next)
		put("origin", origin)
		if set["fit"] {
			f["fit"] = fit
		}
		var res any
		if sub == "update" {
			res, err = af.Update(e.ctx, f)
		} else {
			if (docKind == "") != (docText == "") {
				return errors.New("--document-kind and --document-text go together")
			}
			res, err = af.Upsert(e.ctx, f)
			if err == nil && docText != "" {
				var dres any
				dres, err = af.AddDocument(e.ctx, id, docKind, docText, "applypilot")
				res = map[string]any{"application": res, "document": dres}
			}
		}
		if err != nil {
			return err
		}
		return e.printJSON(res)
	case "document":
		res, err := af.AddDocument(e.ctx, id, docKind, docText, source)
		if err != nil {
			return err
		}
		return e.printJSON(res)
	case "emails":
		res, err := af.Emails(e.ctx, strings.TrimSpace(q), lim)
		if err != nil {
			return err
		}
		return e.printJSON(res)
	}
	return nil
}
