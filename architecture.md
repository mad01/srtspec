# architecture srtspec

## Overview

srtspec is one Go binary with two jobs. In a repo it renders access manifests
to the settings JSON srt (anthropics/sandbox-runtime) enforces, and checks
that the committed files still match. On a machine it launches a process under
srt with that machine's own layers merged in, and shows or checks what such a
launch gets.

There is no server and no background process. Every command reads files and
exits, except run, which replaces itself with srt. The boundary is srt:
srtspec decides what the policy says, and srt enforces it.

## Structure

```
srtspec/
  cmd/srtspec/          entrypoint
  internal/
    cli/                cobra commands: render, check, generate, verify, run, explain,
                        doctor, docs, version
    discover/           finds the manifests in a repo tree and the settings file each renders to
    drift/              compares a settings file to a render by meaning (canonical JSON + diff)
    layers/             the base + local + env merge run and explain share, with its refusal rules
    verify/             the repo-wide check behind verify: renders, orphans, launches, layers
    launch/             what run does: settings path, label, merged copy, runtime, the exec;
                        and the read-only checks doctor runs
  recipes/srtspec/      the ralph recipe, the srt-run shim and the shared layer fixtures
```

The manifest model, strict parsing, validation and `Render` come from
`kit/access` in the `github.com/mad01/thismoon` module, a pinned dependency.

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

explain: `layers.Resolve` reads `~/.config/srt/<label>.json`, checks and adds
`<label>.local.json`, then adds `SRT_RUN_ALLOW_DOMAINS`, recording the layer
of every entry.

doctor: `launch.CheckSrt` and `launch.CheckRuntime` run the lookups
`launch.Plan` runs. Each label in `~/.config/srt` goes through
`layers.Resolve`, or `layers.CheckLocal` on an empty base when only a layer is
installed. `launch.CheckMergedDir` tests that the merged copy could be written,
and `layers.Hosts` reads `SRT_RUN_ALLOW_DOMAINS`. It writes nothing.

## Storage

srtspec keeps no store. These are the files it touches:

- `recipes/<dir>/<label>.srt.json` in a repo: written by generate, only when
  the bytes change. `render -o` writes the one file it is given.
- `~/.config/srt/<label>.json` and `<label>.local.json`: read by run, explain
  and doctor, never written. Something else installs them.
- `~/.config/srt/merged/<label>.json`: written by run when a layer or
  `SRT_RUN_ALLOW_DOMAINS` adds something, mode 600 in a directory of mode 700.
  Each such launch replaces it.

run also creates the `TMPDIR` it was given when that directory is missing.

## Interfaces

The commands are `render`, `check`, `generate`, `verify`, `run`, `explain`,
`doctor`, `docs` and `version`. `check`, `verify` and `doctor` exit 1 on a
finding. run exits 1 for a refused launch, 2 for wrong usage and 127 for a
missing srt or runtime; after that the exit code is srt's.

Manifests come in as `spec.access` in a service-info.yaml, or as an
access.yaml, and srt's settings JSON goes out. The manifest schema is
`kit/access` in thismoon.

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
- doctor calls the code run calls for srt, the runtime and the layers, so the
  two agree on what stops a launch.
