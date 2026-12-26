package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

var releaseTargets = [][2]string{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

func cmdRelease(e *env, args []string) error {
	fs := e.newFlags("release")
	var version, out, pkg string
	fs.StringVar(&version, "version", "", "version string (default: this binary's version)")
	fs.StringVar(&out, "out", "dist", "output directory")
	fs.StringVar(&pkg, "pkg", ".", "main package to build (run from the module root)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if version == "" {
		version = e.ver
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var sums []string
	for _, t := range releaseTargets {
		name := fmt.Sprintf("applypilot_%s_%s_%s", version, t[0], t[1])
		if t[0] == "windows" {
			name += ".exe"
		}
		path := filepath.Join(out, name)
		cmd := exec.CommandContext(e.ctx, "go", "build", "-trimpath", "-ldflags", "-s -w -X main.version="+version, "-o", path, pkg)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t[0], "GOARCH="+t[1])
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("build %s/%s: %v: %s", t[0], t[1], err, strings.TrimSpace(stderr.String()))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		sums = append(sums, hex.EncodeToString(sum[:])+"  "+name)
		e.logf("built %s", path)
	}
	sort.Strings(sums)
	if err := os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(strings.Join(sums, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "wrote %d binaries and SHA256SUMS to %s\n", len(sums), out)
	return nil
}
