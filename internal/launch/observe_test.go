package launch

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// observeHome is miseHome with the library files observe imports beside
// srt's cli.js. It returns the home and the srt package dir.
func observeHome(t *testing.T) (home, pkg string) {
	t.Helper()
	home, cli := miseHome(t)
	pkg = filepath.Dir(filepath.Dir(cli))
	for _, name := range srtLibrary {
		writeExec(t, filepath.Join(pkg, name), "// srt\n")
	}
	return home, pkg
}

func observeInput(home string, vars ...string) Input {
	in := input(home, vars...)
	in.Observe = true
	return in
}

func TestPlanObserve(t *testing.T) {
	tests := []struct {
		runtime string
		flags   []string
	}{
		{"bun", []string{"--no-env-file", "--config=/dev/null", "--no-install"}},
		{"node", nil},
	}
	for _, tt := range tests {
		t.Run(tt.runtime, func(t *testing.T) {
			home, pkg := observeHome(t)
			program := filepath.Join(home, "pathbin", tt.runtime)
			writeExec(t, program, "#!/bin/sh\nexit 99\n")
			// The host's own node can sit in the system dirs, which come first.
			if found, _ := lookPath(tt.runtime, systemPath); found != "" {
				program = found
			}
			c, err := Plan(observeInput(home, "SRT_RUN_RUNTIME="+tt.runtime))
			if err != nil {
				t.Fatal(err)
			}
			helper := filepath.Join(home, ".config/srt/merged/observe.mjs")
			log := filepath.Join(home, ".local/state/srtspec/observe/svc.jsonl")
			i := 1 + len(tt.flags)
			if len(c.Argv) != i+9 {
				t.Fatalf("argv %v has %d entries, want %d", c.Argv, len(c.Argv), i+9)
			}
			if !sameFile(c.Argv[i+1], pkg) {
				t.Errorf("srt package %s, want %s", c.Argv[i+1], pkg)
			}
			want := append([]string{program}, tt.flags...)
			want = append(want, helper, c.Argv[i+1], filepath.Join(home, ".config/srt/svc.json"),
				log, "svc", "/usr/bin/log", "env", "SRT_RUN=svc", "true")
			if c.Path != program || !slices.Equal(c.Argv, want) {
				t.Errorf("exec %s %v\nwant %v", c.Path, c.Argv, want)
			}
			if c.Runtime != tt.runtime || c.Report != log {
				t.Errorf("runtime %q, report %q; want %q, %q", c.Runtime, c.Report, tt.runtime, log)
			}
			if got := hasEnv(c, "BUN_RUNTIME_TRANSPILER_CACHE_PATH=0"); got != (tt.runtime == "bun") {
				t.Errorf("transpiler cache off = %v under %s", got, tt.runtime)
			}
		})
	}
}

// An observed launch reads the policy run would: the same merged copy, and
// the same environment for the command.
func TestPlanObserveSharesThePolicy(t *testing.T) {
	home, _ := observeHome(t)
	fakeBun(t, filepath.Join(home, ".local/share/mise/installs/bun/1.0.0/bin/bun"))
	copyFile(t, filepath.Join(fixtures, "ok-widen.local.json"),
		filepath.Join(home, ".config/srt/svc.local.json"))
	vars := []string{"SRT_RUN_RUNTIME=bun", "SRT_RUN_ALLOW_DOMAINS=share.example.net"}

	confined, err := Plan(input(home, vars...))
	if err != nil {
		t.Fatal(err)
	}
	merged := settingsOf(t, confined)
	before, err := os.ReadFile(merged)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := Plan(observeInput(home, vars...))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(observed.Argv, merged) {
		t.Errorf("observe was not handed %s: %v", merged, observed.Argv)
	}
	after, _ := os.ReadFile(merged)
	if !bytes.Equal(before, after) {
		t.Errorf("observe merged another policy:\n%s\nwant\n%s", after, before)
	}
	if !slices.Equal(confined.Env, observed.Env) {
		t.Errorf("observe env %v\nwant %v", observed.Env, confined.Env)
	}
	if confined.Report != "" {
		t.Errorf("a confined launch names a report log %s", confined.Report)
	}
}

func TestPlanObserveWritesHelper(t *testing.T) {
	home, _ := observeHome(t)
	writeExec(t, filepath.Join(home, "pathbin/node"), "#!/bin/sh\nexit 99\n")
	helper := filepath.Join(home, ".config/srt/merged/observe.mjs")
	plan := func() os.FileInfo {
		t.Helper()
		if _, err := Plan(observeInput(home)); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(helper)
		if err != nil || !bytes.Equal(got, observeHelper) {
			t.Fatalf("helper does not hold the embedded script: %v", err)
		}
		info, err := os.Stat(helper)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("helper mode %v, %v; want 600", info.Mode(), err)
		}
		return info
	}
	first := plan()
	if !os.SameFile(first, plan()) {
		t.Error("a current helper was replaced")
	}
	if err := os.WriteFile(helper, []byte("// older\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan()
}

func TestPlanObserveRefusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, home, pkg string, in *Input)
		code  int
		want  string
	}{
		{
			"no command",
			func(_ *testing.T, _, _ string, in *Input) { in.Argv = nil },
			2, "usage: srtspec observe",
		},
		{
			"path as a label",
			func(_ *testing.T, _, _ string, in *Input) { in.Env["SRT_RUN_LABEL"] = "../svc" },
			2, "must match",
		},
		{
			"bare star host",
			func(_ *testing.T, _, _ string, in *Input) { in.Env["SRT_RUN_ALLOW_DOMAINS"] = "*" },
			1, "bare *",
		},
		{
			"narrowing layer",
			func(t *testing.T, home, _ string, _ *Input) {
				copyFile(t, filepath.Join(fixtures, "refuse-deny-key.local.json"),
					filepath.Join(home, ".config/srt/svc.local.json"))
			},
			1, "filesystem.denyRead is not allowed",
		},
		{
			"srt missing",
			func(t *testing.T, home, _ string, _ *Input) {
				removeFile(t, filepath.Join(home, ".local/share/mise/shims/srt"))
			},
			127, "srt not found",
		},
		{
			"bun missing",
			func(_ *testing.T, _, _ string, in *Input) { in.Env["SRT_RUN_RUNTIME"] = "bun" },
			127, "no bun under",
		},
		{
			"package missing",
			func(t *testing.T, _, pkg string, _ *Input) {
				removeFile(t, filepath.Join(pkg, "dist/cli.js"))
			},
			127, "cannot find the srt package",
		},
		{
			"library moved",
			func(t *testing.T, _, pkg string, _ *Input) {
				removeFile(t, filepath.Join(pkg, "dist/utils/config-loader.js"))
			},
			127, "config-loader.js, which observe needs",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, pkg := observeHome(t)
			writeExec(t, filepath.Join(home, "pathbin/node"), "#!/bin/sh\nexit 99\n")
			in := observeInput(home)
			tt.setup(t, home, pkg, &in)
			_, err := Plan(in)
			if err == nil || exitCode(t, err) != tt.code || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Plan() = %v, want exit %d containing %q", err, tt.code, tt.want)
			}
			if _, err := os.Stat(filepath.Join(home, ".config/srt/merged")); err == nil {
				t.Error("a refused launch wrote to the merged dir")
			}
		})
	}
}

func TestPlanObserveNodeMissing(t *testing.T) {
	if found, ok := lookPath("node", systemPath); ok {
		t.Skipf("the host has %s in a system dir, which every launch searches", found)
	}
	home, _ := observeHome(t)
	_, err := Plan(observeInput(home))
	if err == nil || exitCode(t, err) != 127 || !strings.Contains(err.Error(), "no node on PATH") {
		t.Fatalf("Plan() = %v, want exit 127", err)
	}
}

func removeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// runtimes lists the JavaScript runtimes on PATH; the helper has to work on
// each. Without one the test is skipped, except in CI, where a skip would hide
// that the helper is not tested at all.
func runtimes(t *testing.T) []string {
	t.Helper()
	var found []string
	for _, name := range []string{"node", "bun"} {
		if path, err := exec.LookPath(name); err == nil {
			found = append(found, path)
		}
	}
	if len(found) == 0 {
		if os.Getenv("CI") != "" {
			t.Fatal("neither node nor bun on PATH; CI has to install one")
		}
		t.Skip("neither node nor bun on PATH; the helper is not tested")
	}
	return found
}

// rewriteProfile runs the helper's --rewrite mode over profile.
func rewriteProfile(t *testing.T, js, profile string) (string, error) {
	t.Helper()
	cmd := exec.Command(js, "observe.mjs", "--rewrite")
	cmd.Stdin = strings.NewReader(profile)
	out, err := cmd.Output()
	return string(out), err
}

var denyRule = regexp.MustCompile(`(?m)^\(deny `)

// topLevelRules splits a profile into its rules, each from a line that
// starts with ( up to the next one.
func topLevelRules(profile string) []string {
	var rules []string
	for line := range strings.Lines(profile) {
		if strings.HasPrefix(line, "(") || len(rules) == 0 {
			rules = append(rules, line)
			continue
		}
		rules[len(rules)-1] += line
	}
	return rules
}

// The fixture is a profile srt 0.0.83 rendered from a settings file that
// denies and allows paths under /tmp/srtspec-fixture.
func TestRewriteProfile(t *testing.T) {
	data, err := os.ReadFile("testdata/profile-srt-0.0.83.sb")
	if err != nil {
		t.Fatal(err)
	}
	profile := string(data)
	before := topLevelRules(profile)
	for _, js := range runtimes(t) {
		t.Run(filepath.Base(js), func(t *testing.T) {
			got, err := rewriteProfile(t, js, profile)
			if err != nil {
				t.Fatal(err)
			}
			if denyRule.MatchString(got) {
				t.Error("a deny rule is left")
			}
			if reports, denies := strings.Count(got, "(with report)"),
				len(denyRule.FindAllString(profile, -1)); reports != denies || denies < 2 {
				t.Errorf("%d rules report, want one for each of the %d deny rules", reports, denies)
			}
			after := topLevelRules(got)
			if len(after) != len(before) {
				t.Fatalf("%d rules became %d", len(before), len(after))
			}
			if !strings.HasPrefix(after[1], "(allow default (with report) (with message ") {
				t.Errorf("first rule after the version is %q", after[1])
			}
			for i, rule := range before {
				if !strings.HasPrefix(rule, "(deny ") && after[i] != rule {
					t.Errorf("a rule that denies nothing changed:\n%s\nto\n%s", rule, after[i])
				}
			}
		})
	}
}

func TestRewriteRefusesUnknownProfile(t *testing.T) {
	const tagged = "(version 1)\n(deny default (with message \"T\"))\n; LogTag: T\n"
	tests := []struct{ name, profile string }{
		{"no deny default", "(version 1)\n; LogTag: T\n(allow file-read*)\n"},
		{"no tag", "(version 1)\n(deny default (with message \"T\"))\n"},
		{"deny with no message", tagged + "(deny file-read*\n  (subpath \"/x\"))\n(allow file-write*)\n"},
		{"last deny with no message", tagged + "(deny file-read*\n  (subpath \"/x\"))\n"},
		{"empty", ""},
	}
	for _, js := range runtimes(t) {
		for _, tt := range tests {
			t.Run(filepath.Base(js)+" "+tt.name, func(t *testing.T) {
				if out, err := rewriteProfile(t, js, tt.profile); err == nil || out != "" {
					t.Errorf("rewrite = %q, %v; want a failure and no profile", out, err)
				}
			})
		}
	}
}
