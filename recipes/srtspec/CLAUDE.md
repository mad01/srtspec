# `srtspec` recipe

Builds and installs the `srtspec` CLI to `~/code/bin/srtspec` and links the
`srt-run` sandbox launcher path. Source lives in this repo, at the root (see
the root `CLAUDE.md`).

This recipe is consumed remotely. A machine's ralph config declares a
`[[recipe_sources]]` stanza that points at this repo with the source name
`srtspec`, and ralph merges the recipe with the identity `srtspec/srtspec`:

```toml
[[recipe_sources]]
name = "srtspec"
url = "https://github.com/mad01/srtspec.git"
ref = "main"
update = true
```

The `working_dir` values name the source cache
(`~/.config/ralph/sources/srtspec`), not a dev checkout. The source name must
stay `srtspec`, because those paths are built from it.

## What this recipe does

- **`packages.srtspec`**: `make build` + `make install` to
  `~/code/bin/srtspec`. Public layer per [thismoon ADR-0006](https://github.com/mad01/thismoon/blob/main/docs/adr/0006-recipe-layering-and-platform-deps.md). The srt settings
  files are rendered at commit time (`srtspec generate`) in the repo that
  ships the service, and linked by the service's own recipe, so a machine
  never renders anything at apply time.
- **`dotfiles.srt_run`**: symlinks `srt-run.sh` to `~/code/bin/srt-run`, the
  launcher path every sandboxed MCP server and t-man service execs through:
  `srt-run <settings-file> <argv...>`. The script is a shim over
  `srtspec run`, which runs the command under srt (anthropics/sandbox-runtime,
  a mise tool the consuming repo declares) as `env SRT_RUN=<label>
  <argv...>`, where the label is the settings file's name
  (`~/.config/srt/present.json` gives `present`). It sets the child's
  `TMPDIR` and merges the machine-local expansion layer
  `~/.config/srt/<label>.local.json` and `SRT_RUN_ALLOW_DOMAINS` into the
  copy srt reads. A layer that does more than widen is refused (exit 1).
  srt itself runs under bun when mise has one, else node; `SRT_RUN_RUNTIME`
  overrides, and a missing runtime exits 127. Each launch prints
  `srt-run: <label> runtime <bun|node>` to stderr. `srtspec explain <label>`
  shows the merged result. Settings that are the same on every machine are
  rendered from each service's `spec.access` manifest and ship beside its
  recipe in thismoon: events, moondb, present serve, deps, status and
  speak-web. The rest come from the consuming repo. flows serve runs
  outside srt and execs `srt-run` itself, once per workflow step, with
  settings it renders from that workflow's grant into
  `~/.local/state/flows/sandbox/` at every start, so no repo ships a
  file for it (thismoon's `docs/SANDBOXING.md`, "flows: each step in its own
  sandbox"). The launcher's rules and the bun measurements: the root
  `CLAUDE.md` and thismoon's `docs/SANDBOXING.md`, "bun or node".
- **`hooks.builds.srtspec_chmod_srt_run`**: keeps `srt-run.sh` executable
  inside the sources cache. It is the step a registration hook orders
  against: ralph's `depends_on` takes only `builds.` and `packages.` keys, so
  a hook that starts a process through `srt-run` names this build and
  `packages.srtspec`.
- **`testdata/srt-local/`**: the expansion-layer cases (`ok-*` must launch,
  `refuse-*` must exit 1 before srt starts) that srtspec's launch and layers
  tests both run (`go test ./...`). Add a case there, not in
  a test.
- **`srt-settings-test.sh`**: run by `make test-recipes`, it checks every
  shipped `recipes/*/*.srt.json`. This repo ships none, so here it prints
  SKIP and exits 0. Each file needs the six lists srt
  requires, no host, and `denyRead` from `~`. No `allowWrite` may cover
  `~/.config/srt` or the sources cache. Its recipe must link it to
  `~/.config/srt/<label>.json` and launch through `srt-run`. Each t-man
  registration there needs the ledger `--extra-log` and the
  `builds.srtspec_chmod_srt_run` edge.
- Wave 0, with the service recipes in other sources. Their registration hooks
  name `packages.srtspec` and `builds.srtspec_chmod_srt_run` in `depends_on`,
  which orders them after this recipe within the wave (thismoon ADR-0006,
  2026-10-26 amendment names srtspec a platform foundation). The flows
  hook names both too, though serve runs outside srt: serve needs the
  launcher to start a sandboxed step.
- The denial side stays with thismoon's speak recipe: the `sandbox-watch`
  agent, `sandbox-audit.sh`, the fleet ignore list and the ledger under
  `~/.local/share/speak/logs/` (`recipes/speak/CLAUDE.md` there).

## What depends on it

Service recipes in thismoon name `packages.srtspec` and
`builds.srtspec_chmod_srt_run` in `depends_on`. A machine that loads those
recipes must load this source too, or ralph validation fails and names the
missing item.

The item keys (`packages.srtspec`, `dotfiles.srt_run`,
`hooks.builds.srtspec_chmod_srt_run`) are the ones the thismoon recipe used, so
ralph state carries across the move. Item keys are global in ralph, so only one
source may define them: when a machine moves to this source, the thismoon
recipe goes away in the same `ralph up`. The recipe identity does change, from
`thismoon/srtspec` to `srtspec/srtspec`: an enable or hosts override keyed by
the old identity no longer matches.

## See also

- Source + module notes: the root `CLAUDE.md`
- Authoring a manifest: thismoon's [`docs/SANDBOXING.md`](https://github.com/mad01/thismoon/blob/main/docs/SANDBOXING.md),
  "Declaring access"
