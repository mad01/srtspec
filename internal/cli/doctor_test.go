package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const validSettings = `{
  "network": {"allowedDomains": [], "deniedDomains": []},
  "filesystem": {"denyRead": ["~"], "allowRead": [], "allowWrite": [], "denyWrite": []}
}`

// doctorHome points HOME and the launch environment at a scratch machine
// that can launch label svc: stand-in srt and node shims, neither of which
// doctor may start, and one settings file.
func doctorHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "pathbin"))
	t.Setenv("SRT_RUN_RUNTIME", "")
	t.Setenv("SRT_RUN_ALLOW_DOMAINS", "")
	for _, bin := range []string{"srt", "node"} {
		path := filepath.Join(home, ".local/share/mise/shims", bin)
		write(t, path, "#!/bin/sh\ntouch \"$HOME/started\"\n")
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(home, ".config/srt/svc.json"), validSettings)
	return home
}

// tree lists every path under root, to show that doctor changed none.
func tree(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		paths = append(paths, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestDoctorHealthy(t *testing.T) {
	home := doctorHome(t)
	write(t, filepath.Join(home, ".config/srt/svc.local.json"),
		`{"filesystem": {"allowRead": ["~/notes"]}}`)
	before := tree(t, home)

	out, err := run(t, "doctor")
	if err != nil {
		t.Fatalf("doctor = %v\n%s", err, out)
	}
	want := "ok srt-found\nok runtime-found\nok settings-dir\nok settings-launchable\n" +
		"ok merged-dir\nok allow-domains\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("doctor printed:\n%s\nwant it to start with:\n%s", out, want)
	}
	if after := tree(t, home); !slices.Equal(before, after) {
		t.Errorf("doctor changed the home dir:\nbefore %v\nafter  %v", before, after)
	}
}

func TestDoctorFindings(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, home string)
		want  []string
	}{
		{
			name: "srt missing",
			setup: func(t *testing.T, home string) {
				remove(t, filepath.Join(home, ".local/share/mise/shims/srt"))
			},
			want: []string{"FAIL srt-found: srt not found on PATH", "ok runtime-found (skipped"},
		},
		{
			name: "no runtime",
			setup: func(t *testing.T, home string) {
				remove(t, filepath.Join(home, ".local/share/mise/shims/node"))
			},
			want: []string{"FAIL runtime-found: srt would run under node"},
		},
		{
			name:  "bun asked for but missing",
			setup: func(t *testing.T, _ string) { t.Setenv("SRT_RUN_RUNTIME", "bun") },
			want:  []string{"FAIL runtime-found: SRT_RUN_RUNTIME=bun but no bun"},
		},
		{
			name: "no settings dir",
			setup: func(t *testing.T, home string) {
				remove(t, filepath.Join(home, ".config/srt/svc.json"))
				remove(t, filepath.Join(home, ".config/srt"))
			},
			want: []string{
				"FAIL settings-dir: ", "ok settings-launchable (skipped", "ok merged-dir (skipped",
			},
		},
		{
			name: "several bad labels",
			setup: func(t *testing.T, home string) {
				dir := filepath.Join(home, ".config/srt")
				write(t, filepath.Join(dir, "svc.local.json"), `{"allowPty": true}`)
				write(t, filepath.Join(dir, "broken.json"), "{")
				write(t, filepath.Join(dir, "bad label.json"), validSettings)
				write(t, filepath.Join(dir, "elsewhere.local.json"),
					`{"network": {"allowedDomains": ["*"]}}`)
				if err := os.Symlink("nowhere", filepath.Join(dir, "gone.json")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{
				"FAIL settings-launchable: 5 of 5 labels",
				"key allowPty is not allowed",
				"broken.json is not a JSON object",
				`label "bad label" must match`,
				"elsewhere.local.json: network.allowedDomains",
				"gone.json does not exist",
			},
		},
		{
			name: "merged is a file",
			setup: func(t *testing.T, home string) {
				write(t, filepath.Join(home, ".config/srt/merged"), "")
			},
			want: []string{"FAIL merged-dir: ", "is not a directory"},
		},
		{
			name: "bare star host",
			setup: func(t *testing.T, _ string) {
				t.Setenv("SRT_RUN_ALLOW_DOMAINS", "ok.example.com,*:443")
			},
			want: []string{"ok settings-launchable\n", "FAIL allow-domains: "},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t, doctorHome(t))
			out, err := run(t, "doctor")
			if err == nil {
				t.Fatalf("doctor passed:\n%s", out)
			}
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("doctor output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestDoctorNoSettingsFiles(t *testing.T) {
	home := doctorHome(t)
	remove(t, filepath.Join(home, ".config/srt/svc.json"))
	out, err := run(t, "doctor")
	if err != nil ||
		!strings.Contains(out, "ok settings-launchable (no settings files installed)") {
		t.Fatalf("doctor = %v\n%s", err, out)
	}
}

func TestDoctorMergedDirNotCreatable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only directory")
	}
	home := doctorHome(t)
	dir := filepath.Join(home, ".config/srt")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	out, err := run(t, "doctor")
	if err == nil || !strings.Contains(out, "FAIL merged-dir: cannot create") {
		t.Fatalf("doctor = %v\n%s", err, out)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
