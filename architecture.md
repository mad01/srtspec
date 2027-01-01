# architecture srtspec

## Overview

srtspec is one Go binary with two jobs. In a repo it renders access manifests
to the settings JSON srt (anthropics/sandbox-runtime) enforces, and checks
that the committed files still match. On a machine it launches a process under
srt with that machine's own layers merged in, and shows or checks what such a
launch gets.

There is no server and no background process. Every command reads files and
exits, except run, which replaces itself with srt, and observe, which replaces
itself with a helper that stays up beside an unconfined command. The boundary is
srt: srtspec decides what the policy says, and srt enforces it.

## Structure

```
srtspec/
  cmd/srtspec/          entrypoint
  internal/
    cli/                cobra commands: render, check, generate, verify, run, observe,
                        audit, explain, doctor, docs, version
    discover/           finds the manifests in a repo tree and the settings file each renders to
    drift/              compares a settings file to a render by meaning (canonical JSON + diff)
    layers/             the base + local + env merge run and explain share, with its refusal rules
    verify/             the repo-wide check behind verify: renders, orphans, launches, layers
    launch/             what run and observe do: settings path, label, merged copy, runtime,
                        the exec; the embedded observe helper; and the read-only checks
                        doctor runs
    audit/              groups the observe log for audit, and turns its rows into
                        manifest entries for --suggest
  recipes/srtspec/      the ralph recipe, the srt-run shim and the shared layer fixtures
```

The manifest model, strict parsing, validation and `Render` come from
`access` in the `github.com/mad01/moon-kit` module, a pinned dependency.

## Data flow

render and check: `access.Load` reads a service-info.yaml (the one Component
with spec.access) or a standalone access.yaml, decodes the block strictly,
and validates it. `access.Render` builds the settings tree from the fleet
default, the declared fields and `extra`, checks the fleet invariants on the
result, and encodes it with sorted keys and 2-space indent. check
canonicalizes both sides (sorted keys, sorted string lists) and diffs them.

generate: `discover.Find` globs `*/`, `services/*/` and `tools/*/` for
service-info.yaml and `recipes/*/` plus `recipes/*/*/` for access.yaml,
skipping testdata directories, maps each srt manifest to
`recipes/<dir>/<label>.srt.json`, and refuses duplicate outputs. The CLI
renders each, writes only on change, and fails on any recipes/*/*.srt.json no
manifest renders.

verify: the same discovery. `verify.Run` renders each target in memory and
compares bytes with the committed file; `drift.Diff` only words the failure,
as a hand-edited layout or real drift. It lists the orphans, then the
components `discover.Undeclared` finds: a service-info.yaml without
spec.access whose `recipes/<dir>/` registers a t-man service. The
registration can sit in a command value of its recipe.toml, a file a build
runs as `script`, or a `*.sh` or `*.bash` file at any depth that isn't a
test script. Then it runs
`layers.CheckLocal` on every `<label>.local.json` beside a recipe against
the `<label>.srt.json` next to it, or an empty base when the repo ships only
the layer. Nothing is written; the CLI prints one line per result.

run: `launch.Plan` expands the settings path and derives the label, prepends
the mise shims and system dirs to PATH and finds srt there, picks the
runtime (bun from mise's installs dir or PATH, else node; `mise which srt`
locates `dist/cli.js` for bun), then merges `<label>.local.json` and
`SRT_RUN_ALLOW_DOMAINS` through `layers.LocalProblems` and `layers.Merge`
into `~/.config/srt/merged/<label>.json`, written beside and renamed, mode
600. It returns the exec; the CLI prints the runtime line and
`syscall.Exec`s srt with `env SRT_RUN=<label> <argv>`. Failures are
`launch.ExitError`s with the srt-run exit codes.

observe: `launch.Plan` with `Input.Observe` set takes the same steps, and also
finds srt's package directory and the bun or node binary. It writes the embedded
`observe.mjs` to `~/.config/srt/merged/` and returns an exec of that helper with
the settings file run would hand srt. The helper then:

1. loads srt's library and its host matcher, starts its proxy, and has it build
   the seatbelt profile for the command;
2. rewrites the profile: the deny default and every deny rule become allows that
   the kernel reports, and allow rules stay as they are;
3. starts `/usr/bin/log stream`, filtered on this srt session's tag, because the
   kernel never stores these reports. It waits up to 10 seconds for the stream's
   first output, and refuses to start when the stream ends or stays silent;
4. runs the command under the rewritten profile, and appends each kernel report
   to `~/.local/state/srtspec/observe/<label>.jsonl`. srt's proxy asks the helper
   about each host. The helper lets every host through and records the ones run
   would refuse;
5. passes on SIGINT and SIGTERM, waits 2 seconds for late reports after the
   command exits (0.2 seconds once it got one of those signals), and exits with
   its status. A command that SIGINT or SIGTERM ended counts as status 0.

To make the proxy ask, the helper empties the host lists and turns
`strictAllowlist` off in its copy of the config. It then checks each host with
srt's own matcher against the real lists, the deny list first, so observe and run
agree on which host an entry covers.

srt also checks the address a name resolves to, and refuses loopback, link-local,
this machine's other addresses, denied IP addresses and a few more ranges. For
each name, the helper first asks a second copy of that check, built from the real
policy. A refusal is recorded as `network-address`. The check exempts an address
that is itself on the allow list, so the helper puts the refused address, with the
port, on the list in srt's copy through `SandboxManager.updateConfig`. It does that
once per address and port, after it has written the row.

The entry stays until the helper exits. In a tunnel whose TLS srt terminates, srt
asks the helper once but checks the address again for every request. An entry
taken off early would block the later ones. This has two costs. srt doesn't ask
about a listed address, so a later dial of the address itself on that port is not
logged. And a name that resolves to that address and a public one may be dialed
at the open address, where run would use only the public one.

A failed lookup records nothing and opens nothing. When `updateConfig` throws, the
helper warns once and the command runs on. When srt still refuses, for that reason
or because its own lookup gave another address, the helper records
`network-blocked`. Behind a parent or MITM proxy srt checks no address, so the
helper skips this.

The log stream runs in its own process group, so it survives a Ctrl-C that the
command handles. A small shell waits for the helper to be gone, SIGKILL included,
and then stops the stream. Nothing does that for the command: after a SIGKILL on
the helper it keeps running, unconfined and unlogged. When the stream ends before
the command does, the helper warns, records `stream-lost` and lets the command
run on. A failed log write is reported once and doesn't stop the command either.

audit: `audit.Read` counts the log's records by source, process, operation and
target, and leaves out the helper's own marks. The CLI prints a table or JSON, and
warns on stderr about runs with a `stream-lost` mark.

audit --suggest: `audit.Suggest` works on those rows and does no I/O itself. The
CLI passes in the home directory without symlinks, which is how the kernel logs
it, and a function that says whether a path is a directory. Suggest maps each
row to a manifest field or to the reason it has none, and joins the rows that ask
for the same entry. A host or service name that srt would reject or read as a
pattern gets a reason and no entry. It then renders a manifest with only that
entry through `access.Parse` and `access.Render`. An entry they reject is listed
as refused, with their message, and so is a write to a directory above home or to
a policy directory spelled in another case.
An entry that opens far more than its rows is marked broad. `audit.Read` marks the
launch's own rows. srt runs bash, then env, then the program in one process, so
that process's rows count as the launch's until it logs something the launch never
does. The output is a YAML fragment with everything else in comments, the broad
entries included, or JSON.

explain: `layers.Resolve` reads `~/.config/srt/<label>.json`, checks and adds
`<label>.local.json`, then adds `SRT_RUN_ALLOW_DOMAINS`, recording the layer
of every entry.

doctor: `launch.CheckSrt`, `launch.CheckRuntime` and `launch.CheckLibrary` run
the lookups `launch.Plan` runs. Each label in `~/.config/srt` goes through
`layers.Resolve`, or `layers.CheckLocal` on an empty base when only a layer is
installed. `launch.CheckMergedDir` tests that the merged copy could be written,
and `layers.Hosts` reads `SRT_RUN_ALLOW_DOMAINS`. A missing library is a skip and
not a failure, because only observe needs it. doctor writes nothing.

## Storage

srtspec keeps no store. These are the files it touches:

- `recipes/<dir>/<label>.srt.json` in a repo: written by generate, only when
  the bytes change. `render -o` writes the one file it is given.
- `~/.config/srt/<label>.json` and `<label>.local.json`: read by run, observe,
  explain and doctor, never written. Something else installs them.
- `~/.config/srt/merged/<label>.json`: written by run and observe when a layer or
  `SRT_RUN_ALLOW_DOMAINS` adds something, mode 600 in a directory of mode 700.
  Each such launch replaces it.
- `~/.config/srt/merged/observe.mjs`: the helper, written by observe when the
  copy there differs from the one in the binary. Mode 600.
- `~/.local/state/srtspec/observe/<label>.jsonl`: appended to by observe, read by
  audit, mode 600 in a directory of mode 700. Nothing trims or deletes it.

run and observe also create the `TMPDIR` they are given when that directory is
missing.

## Interfaces

The commands are `render`, `check`, `generate`, `verify`, `run`, `observe`,
`audit`, `explain`, `doctor`, `docs` and `version`. `check`,
`verify` and `doctor` exit 1 on a finding. audit exits 1 when there is no log and
2 for an unknown `-o` format. run exits 1 for a refused launch, 2 for wrong
usage and 127 for a missing srt or runtime; after that the exit code is srt's. observe uses the same codes, then
passes on the command's status.

Manifests come in as `spec.access` in a service-info.yaml, or as an
access.yaml, and srt's settings JSON goes out. The manifest schema is
`access` in moon-kit.

Services start through `~/code/bin/srt-run`, a shim that execs `srtspec run`.
The confined process gets `SRT_RUN=<label>` and `CLAUDE_CODE_TMPDIR` in its
environment.

There is no config file, web page or MCP server. [`config.md`](config.md)
covers the environment variables.

## Invariants

- The manifest is the source of truth; a settings file in a recipe directory
  is always a render ([thismoon ADR-0027](https://github.com/mad01/thismoon/blob/main/docs/adr/0027-access-manifest-source-of-truth.md)).
- Rendering is a pure function of the manifest: same input, same bytes.
- `verify` passes on a tree `generate` just wrote and fails on any byte
  `generate` would rewrite.
- run and explain share `layers`: what explain shows is what run hands
  srt, and `recipes/srtspec/testdata/srt-local` holds the cases the launch
  and layers tests both run.
- run and observe share one `launch.Plan`, and srt's own library builds the
  profile in both, so observe reports on the policy run enforces.
- An observed command is never confined, and observe says so on stderr at every
  launch. Only the `observe` command turns it on: no environment variable,
  settings key or file does
  ([thismoon ADR-0027](https://github.com/mad01/thismoon/blob/main/docs/adr/0027-access-manifest-source-of-truth.md),
  amendment of 2027-01-01).
- The helper refuses to start on a profile it doesn't recognize. A deny rule it
  missed would block the command, and one it allowed without a report would go
  unseen. It also refuses without a working log stream, because an empty log
  would look like a policy that misses nothing.
- doctor calls the code run and observe call for srt, the runtime and the
  layers, so they agree on what stops a launch.
