package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mad01/moon-kit/access"
	"github.com/mad01/moon-kit/agentdoc/agentcli"
	"github.com/mad01/moon-kit/doctor"
	"github.com/mad01/srtspec"
	"github.com/mad01/srtspec/internal/launch"
	"github.com/mad01/srtspec/internal/layers"
)

func doctorCmd() *cobra.Command {
	return agentcli.DoctorCommand(srtspec.Facts(), func(context.Context) []doctor.Check {
		home, err := os.UserHomeDir()
		if err != nil {
			return []doctor.Check{check("home-dir", func() error { return err })}
		}
		return doctorChecks(home, environ())
	})
}

// doctorChecks are what run and observe need before they can launch
// anything, in the order a launch needs them. Only observe needs
// srt-library, so without it the check is a skip that says so: run works.
// They read and never write.
func doctorChecks(home string, env map[string]string) []doctor.Check {
	return []doctor.Check{
		check("srt-found", func() error { return launch.CheckSrt(home, env) }),
		check("runtime-found", func() error {
			if launch.CheckSrt(home, env) != nil {
				return doctor.Skip("skipped: no srt to run; srt-found says why")
			}
			return launch.CheckRuntime(home, env)
		}),
		check("srt-library", func() error {
			if launch.CheckSrt(home, env) != nil {
				return doctor.Skip("skipped: no srt to look in; srt-found says why")
			}
			if err := launch.CheckLibrary(home, env); err != nil {
				return doctor.Skip("skipped: observe is unavailable, run is not affected: " + err.Error())
			}
			return nil
		}),
		check("settings-dir", func() error { return checkSettingsDir(home) }),
		check("settings-launchable", func() error { return checkSettings(home) }),
		check("merged-dir", func() error {
			if checkSettingsDir(home) != nil {
				return doctor.Skip("skipped: no settings dir; settings-dir says why")
			}
			return launch.CheckMergedDir(home)
		}),
		check("allow-domains", func() error {
			_, err := layers.Hosts(env["SRT_RUN_ALLOW_DOMAINS"])
			return err
		}),
	}
}

func check(name string, run func() error) doctor.Check {
	return doctor.Check{Name: name, Run: func(context.Context) error { return run() }}
}

func checkSettingsDir(home string) error {
	dir := layers.Dir(home)
	_, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s does not exist, so no label has settings to launch under", dir)
	}
	return err
}

// checkSettings resolves every label installed under home the way explain
// does and reports each one run would refuse. SRT_RUN_ALLOW_DOMAINS stays
// out of it: allow-domains covers it once instead of failing every label.
func checkSettings(home string) error {
	labels, err := installedLabels(home)
	if err != nil {
		return doctor.Skip("skipped: cannot read the settings dir; settings-dir says why")
	}
	if len(labels) == 0 {
		return doctor.Skip("no settings files installed")
	}
	var problems []string
	for _, label := range slices.Sorted(maps.Keys(labels)) {
		if err := checkLabel(home, label, labels[label]); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d of %d labels would not launch:\n  - %s",
			len(problems), len(labels), strings.Join(problems, "\n  - "))
	}
	return nil
}

// installedLabels lists the labels with a file in the settings dir. The
// value is false for a label that has only an expansion layer there.
func installedLabels(home string) (map[string]bool, error) {
	entries, err := os.ReadDir(layers.Dir(home))
	if err != nil {
		return nil, err
	}
	labels := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if label, ok := strings.CutSuffix(e.Name(), ".local.json"); ok {
			if _, seen := labels[label]; !seen {
				labels[label] = false
			}
		} else if label, ok := strings.CutSuffix(e.Name(), ".json"); ok {
			labels[label] = true
		}
	}
	return labels, nil
}

// checkLabel returns why run would refuse label. A layer with no settings
// file beside it still applies to a settings file launched from elsewhere,
// so it is checked against an empty base, as verify does.
func checkLabel(home, label string, hasSettings bool) error {
	if !access.ValidLabel(label) {
		return fmt.Errorf("label %q must match [A-Za-z0-9._-]+; rename its files", label)
	}
	if hasSettings {
		_, err := layers.Resolve(layers.Input{Home: home, Label: label})
		return err
	}
	_, path := layers.Paths(home, label)
	local, err := layers.ReadObject(path)
	if err != nil {
		return err
	}
	if err := layers.CheckLocal(map[string]any{}, local, home); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
