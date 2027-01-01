package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/mad01/moon-kit/access"
	"github.com/mad01/srtspec/internal/audit"
	"github.com/mad01/srtspec/internal/launch"
)

func auditCmd() *cobra.Command {
	var (
		output  string
		suggest bool
	)
	c := &cobra.Command{
		Use:   "audit <label>",
		Short: "Sum up what observe logged for a label",
		Long: `Sum up the log srtspec observe wrote for a label,
~/.local/state/srtspec/observe/<label>.jsonl: one row per source, process,
operation and target, with how often it was logged, highest first. Each row
is something run would deny under the settings observe used.

The source is kernel for a file, service or socket, and proxy for a host,
which has no process name. A proxy row is network-host when the host is denied
or off the allow list, and network-address when run would refuse the address
the name resolves to, with the reason after the host. network-blocked is a
connection observe itself failed to let through. Your home directory shows
as ~. With -o json, prints an array of objects with count, src, proc, op and
target. An -o value other than text or json is a usage error (exit 2).

A kernel count is a minimum: the kernel folds repeats into one "N duplicate
reports" line, which observe does not log. A warning on stderr says when a
run lost the kernel's reports before it ended; its later denials are missing.

The log holds every run since it was last deleted, so a row can be from
before a policy change. Delete the file to start over. Exits 1 when there is
no log.

With --suggest, prints what to add to the access manifest instead of the rows:
a YAML fragment with the evidence above each entry. Paths are the exact ones
observed. Add only what you can explain.

Comments after the YAML hold the rest. Broad entries come first: each opens far
more than what was observed, such as extra.allowAppleEvents, tls, extra.allowPty
a directory or the socket of a container runtime, and its note says how much. Then comes what the launch did
and not the program, the rows no manifest field answers, and the entries that
would be refused. With -o json, prints one object with the lists suggestions,
no_field and refused; a broad suggestion has broad set to true.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if output != "text" && output != "json" {
				return &launch.ExitError{
					Code: 2,
					Msg:  fmt.Sprintf("unknown output format %q; -o takes text or json", output),
				}
			}
			label := args[0]
			if !access.ValidLabel(label) {
				return fmt.Errorf("label %q must match [A-Za-z0-9._-]+", label)
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			path := launch.ObserveLog(home, label)
			sum, err := audit.Read(path, home)
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("no observe log at %s; "+
					"run srtspec observe ~/.config/srt/%s.json -- <command> first", path, label)
			}
			if err != nil {
				return err
			}
			if sum.Skipped > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "skipped %d unreadable lines in %s\n", sum.Skipped, path)
			}
			if sum.StreamLost > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: incomplete log: %d observed runs lost the "+
					"kernel log stream before they ended, so later denials are missing\n", sum.StreamLost)
			}
			if suggest {
				return writeSuggestions(cmd.OutOrStdout(), sum, output == "json")
			}
			return writeAudit(cmd.OutOrStdout(), sum, output == "json")
		},
	}
	c.Flags().StringVarP(&output, "output", "o", "text", "Output format: text or json")
	c.Flags().BoolVar(&suggest, "suggest", false,
		"Print what to add to the access manifest instead of the rows")
	return c
}

func writeAudit(w io.Writer, sum audit.Summary, asJSON bool) error {
	if asJSON {
		return audit.WriteJSON(w, sum.Rows)
	}
	return audit.WriteTable(w, sum.Rows)
}

func writeSuggestions(w io.Writer, sum audit.Summary, asJSON bool) error {
	realHome, err := filepath.EvalSymlinks(sum.Home)
	if err != nil {
		return fmt.Errorf("resolve the home directory: %w", err)
	}
	s := audit.Suggest(sum, audit.Machine{RealHome: realHome, IsDir: mayBeDir})
	if asJSON {
		return audit.WriteSuggestionsJSON(w, s)
	}
	return audit.WriteSuggestions(w, s)
}

// mayBeDir reports whether path is a directory, or a link to one. A path that
// can't be looked up counts as one; a path that no longer exists doesn't.
func mayBeDir(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
	}
	return info.IsDir()
}
