// Command applypilot is the unified job-search CLI.
package main

import (
	"os"

	"github.com/shaoyanji/applypilot/cmd"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(cmd.Execute(version, os.Args[1:], os.Stdout, os.Stderr))
}
