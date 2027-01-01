package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/mad01/srtspec/internal/launch"
)

func runCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run <settings-file> [--] <command> [args...]",
		Short: "Launch a command inside srt under a settings file, the fleet way",
		Long: `Launch a command inside srt (anthropics/sandbox-runtime) under a settings
file, the way every sandboxed MCP server and t-man service starts.
~/code/bin/srt-run execs this.

The settings file is ~/.config/srt/<label>.json, rendered from the process's
access manifest; a leading ~ is expanded. What this machine adds is merged
in first: ~/.config/srt/<label>.local.json, which may only widen, and the
hosts in SRT_RUN_ALLOW_DOMAINS. The merged copy goes to
~/.config/srt/merged/<label>.json (mode 600) and srt reads that. A layer that
does more than widen, or a bare * host, refuses the launch (exit 1).

The label is the file's name without .json, or SRT_RUN_LABEL. The command
runs as env SRT_RUN=<label> <command>, the marker sandbox-watch attributes
denials by. CLAUDE_CODE_TMPDIR is set to TMPDIR (else /private/tmp) so the
child has a temp dir srt allows. SRT_RUN_RUNTIME picks bun or node; unset,
bun when one is installed. Exit 127 when srt or the runtime is missing, 2 on
a usage error. One line, "srt-run: <label> runtime <bun|node>", goes to
stderr; then srt replaces this process.`,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		RunE:               launchRunE(false),
	}
}

func observeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "observe <settings-file> [--] <command> [args...]",
		Short: "Run a command unconfined and log what its settings would deny",
		Long: `Run a command under a settings file with nothing blocked, and log what srt
would have denied. Use it to find what a policy is missing before run
enforces it. The command is NOT confined: it reads, writes and connects as
you.

The launch takes the same steps as run: the label, the expansion layer,
SRT_RUN_ALLOW_DOMAINS, SRT_RUN_RUNTIME, the env SRT_RUN=<label> marker and
the exit codes. What run would refuse, observe refuses. It then asks srt for
the profile run would use, turns each deny rule into an allow the kernel
reports, and runs the command under that. Hosts that are denied or off the
allow list pass through srt's proxy and are logged by name, as network-host.
A name run would refuse because it resolves to loopback, link-local, another
address of this machine or a denied IP address passes too, and is logged as
network-address. A network-blocked row is a connection observe failed to let
through, such as a name whose address changed between two lookups. macOS only.

The address and port behind a network-address row stay open until observe
exits. A later connection to that address by number is then not logged.
Another name that resolves to it and to a public address may be connected to
it, where run would use only the public one.

The command can't start another sandbox: macOS refuses a second profile, so a
child started through srt-run or sandbox-exec exits 71 with "sandbox_apply:
Operation not permitted". The log has no row for it.

The log is ~/.local/state/srtspec/observe/<label>.jsonl (mode 600), one JSON
object per line with t, label, src, proc, pid, op and target. src is kernel,
proxy, or observe for the start and the exit of a run. Runs append; srtspec
audit <label> sums them up. observe refuses to start when the kernel's log
stream does, and logs stream-lost when it ends during a run.

The command keeps stdin, stdout and stderr, gets SIGINT and SIGTERM, and its
exit status is passed on. One line on stderr names the runtime and the log.
A launch takes about 2 seconds longer to start and to stop than run does.`,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		RunE:               launchRunE(true),
	}
}

// launchRunE is the body run and observe share: plan the launch, say what
// starts, and become it.
func launchRunE(observe bool) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
			return cmd.Help()
		}
		if len(args) >= 2 && args[1] == "--" {
			args = append([]string{args[0]}, args[2:]...)
		}
		if len(args) < 2 {
			return &launch.ExitError{Code: 2, Msg: "usage: srtspec " + cmd.Use}
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		c, err := launch.Plan(launch.Input{
			Settings: args[0],
			Argv:     args[1:],
			Home:     home,
			Env:      environ(),
			Log:      cmd.ErrOrStderr(),
			Observe:  observe,
		})
		if err != nil {
			return err
		}
		fmt.Fprintln(cmd.ErrOrStderr(), startLine(c))
		return syscall.Exec(c.Path, c.Argv, c.Env)
	}
}

// startLine is what a launch prints to stderr before the exec.
func startLine(c launch.Command) string {
	line := fmt.Sprintf("srt-run: %s runtime %s", c.Label, c.Runtime)
	if c.Report != "" {
		line += " observe: NOT confined, would-be denials go to " + c.Report
	}
	return line
}

// environ returns the process environment as a map; a later duplicate wins,
// as it does for a shell.
func environ() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	return env
}

// ExitCode is the status main should exit with for err: the launch
// contract's code when err carries one, else 1.
func ExitCode(err error) int {
	var exit *launch.ExitError
	if errors.As(err, &exit) {
		return exit.Code
	}
	return 1
}
