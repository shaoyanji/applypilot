package cmd

import (
	"os"

	"github.com/shaoyanji/applypilot/internal/mcp"
)

func cmdMCP(e *env, args []string) error {
	fs := e.newFlags("mcp")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if err := e.load(); err != nil {
		return err
	}
	af, err := e.appflow()
	if err != nil {
		return err
	}
	// Diagnostics go to stderr; stdout carries the protocol only.
	s := &mcp.Server{AF: af, Ledger: e.poster(""), Version: e.ver, Log: e.err}
	return s.Serve(e.ctx, os.Stdin, e.out)
}
