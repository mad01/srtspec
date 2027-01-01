package launch

import (
	"bytes"
	_ "embed" // the observe helper
	"os"
	"path/filepath"
)

// observeHelper is the JavaScript an observed launch ends in. It asks srt for
// the profile run would confine the command with, turns it report-only, and
// stays up as the command's parent to log what the kernel and srt's proxy
// report.
//
//go:embed observe.mjs
var observeHelper []byte

const (
	// observeDir holds the observe logs, relative to home. Like the settings
	// dir it is fixed: no XDG variable moves it, so audit finds the log a
	// service with another environment wrote.
	observeDir = ".local/state/srtspec/observe"
	// helperName is the helper's file name in the merged dir, which no
	// expansion layer can open for writing.
	helperName = "observe.mjs"
	// logBinary streams the kernel's reports. The helper gets it as an
	// argument so a test can stand in for it; nothing in the environment can.
	logBinary = "/usr/bin/log"
)

// srtLibrary lists what the helper imports, relative to srt's package dir.
var srtLibrary = []string{
	"dist/index.js",
	"dist/utils/config-loader.js",
	"dist/sandbox/domain-pattern.js",
	"dist/sandbox/parent-proxy.js",
	"dist/sandbox/resolved-address-guard.js",
}

// ObserveLog is the file an observed launch of label appends to.
func ObserveLog(home, label string) string {
	return filepath.Join(home, observeDir, label+".jsonl")
}

// observer is what an observed launch needs beside the runtime.
type observer struct {
	pkg     string // srt's package directory
	program string // the bun or node binary that runs the helper
}

// findObserver finds srt's library and the binary the helper runs on. Under
// node that is node itself, which run leaves to srt's npm wrapper.
func findObserver(rt runtime, srt, label string, env map[string]string) (observer, error) {
	cli := rt.cli
	if cli == "" {
		cli = findSrtCLI(srt, env)
	}
	pkg, err := srtPackage(cli, srt)
	if err != nil {
		return observer{}, err
	}
	if rt.name == "bun" {
		return observer{pkg: pkg, program: rt.bun}, nil
	}
	node, ok := lookPath("node", env["PATH"])
	if !ok {
		return observer{}, missing(
			"cannot observe %s under node: there is no node on PATH; install bun or node with mise",
			label,
		)
	}
	return observer{pkg: pkg, program: node}, nil
}

// srtPackage returns the package directory behind srt's dist/cli.js, once
// the modules the helper imports are there.
func srtPackage(cli, srt string) (string, error) {
	if cli == "" {
		return "", missing(
			"cannot find the srt package behind %s (tried mise which srt); observe needs its library",
			srt,
		)
	}
	pkg := filepath.Dir(filepath.Dir(cli))
	for _, name := range srtLibrary {
		path := filepath.Join(pkg, name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return "", missing("srt has no %s, which observe needs; this srt version moved it", path)
		}
	}
	return pkg, nil
}

// writeHelper puts the helper in the merged dir and returns its path. A copy
// that already holds these bytes stays; one from another srtspec version is
// replaced.
func writeHelper(home string) (string, error) {
	dir := mergedDir(home)
	out := filepath.Join(dir, helperName)
	cur, err := os.ReadFile(out)
	if err == nil && bytes.Equal(cur, observeHelper) {
		return out, nil
	}
	if err := writeMerged(dir, out, helperName, observeHelper); err != nil {
		return "", refuse("cannot write the observe helper %s: %v", out, err)
	}
	return out, nil
}
