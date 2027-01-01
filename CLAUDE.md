# srtspec, access manifests to srt settings (CLI)

Go CLI that renders sandbox access manifests to the srt
(anthropics/sandbox-runtime) settings JSON the kernel enforces. It also checks
a committed settings file for drift and explains the effective policy a
label launches under. `verify` runs every render and expansion layer in a
repo through the same checks without writing; it is the gate a repo that
commits settings runs in CI. `run`
is the launcher: `~/code/bin/srt-run` (srtspec recipe) is a shim that execs
it, so every sandboxed service and MCP server starts through this binary.
`observe` takes the same arguments but runs the command unconfined and logs what
the policy would deny; `audit` sums that log up, and with `--suggest` prints what
to add to the manifest. The
manifest schema lives in the `access` package of the `github.com/mad01/moon-kit`
module, which `go.mod` pins, so a schema change lands there first and reaches
this repo as a version bump. Why it exists: `why.md`. Flow and invariants:
`architecture.md`. The full authoring guide is
[`docs/declaring-access.md`](docs/declaring-access.md); a change to a field, a
default, a merge rule or a command's output updates it too. The decision
is [thismoon ADR-0027](https://github.com/mad01/thismoon/blob/main/docs/adr/0027-access-manifest-source-of-truth.md);
its amendment of 2027-01-01 covers `observe`.

## Module layout

```
srtspec/
  cmd/srtspec/      entrypoint
  internal/
    cli/            cobra commands
    discover/       manifest discovery and the recipe-dir mapping
    drift/          canonical JSON and the drift diff
    layers/         the base + local + env merge run and explain share
    verify/         the repo-wide check: renders, orphans, launches and layers
    launch/         what run and observe do: settings, label, merged copy, runtime,
                    the exec; observe.go and observe.mjs (the embedded helper) are
                    observe's part, check.go holds the read-only checks doctor runs
    audit/          reads the observe log and groups it for audit; answer.go maps a row
                    to a manifest field with the checks in paths.go and srtrules.go,
                    suggest.go sorts and fragment.go prints
  recipes/srtspec/  the ralph recipe, the srt-run shim, the layer fixtures
  docs/declaring-access.md
                    the manifest, the defaults, the layers and the commands
  docs/releasing.md how a release is cut and verified
  Makefile          build, install and test; buildinfo.mk holds the ldflags
```

## Build / install / test

```bash
make check    # build, test, lint and llms: the gate
make build    # ./srtspec (build metadata via ldflags, from buildinfo.mk)
make install  # build + cp to ~/code/bin/srtspec + codesign
make test     # make test-recipes, then go test ./...
make lint     # golangci-lint run ./...
make llms     # check the links in llms.txt
```

A change is done when `make check` passes after the last edit. Report its last lines and its exit code.

This repo ships no manifest or settings file of its own, so `srtspec verify .`
here exits 1 because it finds nothing to check, and `make test-recipes` prints SKIP. The
repos that do ship them, such as thismoon, run `generate` and `verify` over
their own tree, `verify` as a CI gate.

## Commands

```
srtspec render <manifest> [-o out.json]
srtspec check <manifest> <settings.json>   # exit 1 + diff on drift
srtspec generate [root]                    # every manifest -> recipes/<dir>/<label>.srt.json
srtspec verify [root]                      # exit 1 + one FAIL line per stale render, orphan, undeclared launch or narrowing layer
srtspec run <settings> [--] <cmd> [args]   # merge ~/.config/srt/<label>.local.json + SRT_RUN_ALLOW_DOMAINS, exec srt
srtspec observe <settings> [--] <cmd> [args]  # same merge, NOT confined; would-be denials go to ~/.local/state/srtspec/observe/<label>.jsonl
srtspec audit <label> [-o text|json]       # group that log; exit 1 when there is none, 2 for another format
srtspec audit <label> --suggest [-o text|json]  # the same log as manifest entries to add
srtspec explain <label>                    # ~/.config/srt/<label>{,.local}.json + SRT_RUN_ALLOW_DOMAINS
srtspec doctor                             # exit 1 + one FAIL line per thing that would stop run on this machine; a missing observe library is a skip
srtspec docs
srtspec version [-o json]
```

## Gotchas

- `generate` and `verify` map a component manifest to
  `recipes/<component dir name>/`. A component whose recipe directory has
  another name can't render there; give the recipe directory the
  component's directory name. Both skip anything under a `testdata`
  directory, so the refuse-case layers in `recipes/srtspec/testdata/srt-local`
  never count as repo layers.
- `verify` checks a `<label>.local.json` against the `<label>.srt.json`
  beside it. When the repo ships only the layer (the base renders in another
  repo), it checks against an
  empty base. Every rule holds except the one that catches an allow carving
  back a deny, and the ok line says so.
- The undeclared-launch check reads shell, never prose. In recipe.toml
  that is every string under a key ralph runs as shell (`commands`,
  `restart`, `body`, the hook lists and the rest in `commandKeys`), never a
  description or comment. A build's `script` counts when it resolves to a
  file in the recipe directory, against a `working_dir` in the sources
  cache or the directory itself. Every `*.sh` and `*.bash` file at any
  depth counts line by line, except test scripts (`*-test.sh`,
  `*_test.sh`). The marker is t-man, any root flags such as `--daemon`,
  then `add`, after an unquoted `#` comment is stripped from the line. It
  fails a service-info.yaml with no spec.access. A new ralph key that runs
  shell needs adding to `commandKeys`. The check only prints FAIL lines,
  like orphans.
- A registration in a Makefile that a `source = "make"` package runs, or
  behind a path built from `{{vars.*}}`, is out of the check's reach.
- `srt-run` isn't a marker. A repo renders settings only from its own
  manifests, so a wrapper whose settings it renders is backed already. An
  MCP wrapper whose manifest another repo owns (humanizer's, present's) is
  outside what verify can see there.
- `run` and `explain` share `internal/layers`, so a rule change is one
  edit plus a case in `recipes/srtspec/testdata/srt-local`, which the launch
  and layers tests both run.
- `run` replaces the process (`syscall.Exec`), so nothing after it runs and
  the srt-run shim stays a one-line exec. Tests go through `launch.Plan`,
  which returns the exec (path, argv, env) without performing it; only
  `mise which srt` runs as a subprocess, against a stand-in in the tests.
- `launch.Plan` plans both modes; `Input.Observe` only changes the exec it
  returns. Keep the label, the layers and the environment on the shared path,
  or observe starts reporting on a policy `run` doesn't use.
- `observe.mjs` is embedded in the binary. An observed launch writes it to
  `~/.config/srt/merged/observe.mjs` whenever the copy there differs, so edit
  the source and rebuild; an edit to the copy is lost. It runs under bun and
  node, so it may only use what both have. It never writes to stdout, which can
  belong to an MCP server.
- The helper rewrites the text of srt's seatbelt profile, and refuses to start
  when a deny rule, the deny default or the LogTag line isn't in the shape it
  knows. `internal/launch/testdata/profile-srt-0.0.83.sb` pins that shape. The
  tests read only the fixture and a stub of srt, so they still pass after an srt
  upgrade that changes the profile or moves a function. Only the helper's refusal
  at launch catches that. When you upgrade srt, capture a profile from the new
  version: `SandboxManager.wrapWithSandbox` returns it inside a shell string.
  Add it as a fixture named for that version and point `TestRewriteProfile` at
  it. Fix `rewrite` if the test fails. Then observe one real command that
  connects to a host off its allow list, and check that audit shows kernel rows
  and that host.
- The helper picks the hosts to log with srt's own matcher, imported from
  `dist/sandbox/domain-pattern.js` and `parent-proxy.js`. Don't write a second
  matcher. The address check comes from `resolved-address-guard.js` the same way.
  A new import also goes in `srtLibrary` (`observe.go`), so launch and doctor look
  for the file, and in `internal/launch/testdata/srt-stub`.
- Under observe a name that resolves to a refused address (loopback, for one) has
  to get through. The helper puts that address and port on srt's allow list once
  and leaves them there until it exits. Don't take them off sooner, or a later
  request on a kept-alive tunnel gets a 403: where srt terminates TLS, it asks the
  callback once but checks the address for every request. The cost is that a later
  dial of the address itself loses its `network-host` row; `operating.md` lists it
  as a blind spot. `network-address` is what run would refuse, and `network-blocked` is
  what observe failed to let through.
- `helper_test.go` runs the helper end to end, on bun and on node when they are
  on PATH, against that stub and a shell script in place of `/usr/bin/log`. The
  helper takes the log binary as an argument for these tests. Don't make it an
  environment variable: the caller of a launch could then set it. CI installs
  node only, so run the tests on a machine with bun when you change the helper.
- A person pastes what `audit --suggest` prints, so an entry that is too wide is its
  worst fault. When in doubt, give the row a reason and no entry. An entry that
  opens far more than its row (`allowAppleEvents`, `tls`, `allowPty`, a control
  socket, a directory on disk, one that holds other logged paths or one in
  `broadDirs`) gets `broad`, and prints as a comment.
- Compare paths in `internal/audit` through `fold` or `cutDir`, never as plain
  text. The macOS sandbox ignores case with Unicode's full folding: an entry for
  `.config/SRT` opens `.config/srt`. Print the path in its observed case.
- `audit --suggest` renders each entry through `access.Parse` and `access.Render`,
  and an entry they reject goes to the refused list with their message. Put a new
  fleet rule in moon-kit, not here. The refusals made here (`refusedBy`) are a
  write to a directory above home and one to a policy directory in another case.
  access compares `~` paths as text and doesn't know where home is. A new kind of row goes in `mapper.answer`
  (`answer.go`), with a case in `suggest_test.go`.
- `internal/audit` copies these facts from srt. No test notices when srt changes
  them, so check them when you upgrade it. In `answer.go`: the config paths it
  never lets a command write (`srtProtected`), the words of its address refusals,
  the services behind `tls` and `allowAppleEvents`, and what the broad keys open.
  In `srtrules.go`: the hosts and service names its settings schema accepts.
- The launch runs bash, env and the program in one process, one after the other.
  `launchTracker` uses that order, because the program can be a shell too. Only
  the rows in `inLaunch` count as the launch's; anything else ends it. If srt
  wraps the command in another way, change `launchChain` and `inLaunch`.
- `internal/audit/testdata/observed.jsonl` is a real log of two observed runs,
  captured with HOME set to a directory under `/private/tmp`. Check a new capture
  for real home paths before you keep it.
- `doctor` only reads, and it reuses the launch code: `launch.CheckSrt`,
  `launch.CheckRuntime` and `launch.CheckLibrary` call the lookups `Plan` calls,
  and each label goes through `layers.Resolve`. Only observe needs
  `CheckLibrary` (the `srt-library` line), so a missing library is a skip and
  doctor still exits 0. It checks that srt's files are there, not that the
  profile still has its shape.
  A new way for `run` to refuse belongs in those packages, so doctor sees it
  too.
- `run` and `observe` have `DisableFlagParsing`, so the command's own flags pass
  through untouched; `--` after the settings file is accepted and dropped.
  Exit codes follow the srt-run contract: 2 usage, 127 a missing srt or
  runtime, 1 a refused layer; `cli.ExitCode` maps them for main.
- `check` compares by meaning, so a committed file that only differs in key
  or list order passes. `verify` is the byte-level gate;
  `generate` re-renders.
- The item keys `packages.srtspec` and `builds.srtspec_chmod_srt_run` in the
  recipe are an interface: service recipes in other repos name both in
  `depends_on`. Renaming one breaks their `ralph up`.

## Decision records

The decisions behind srtspec govern several thismoon tools, so their records
stay in thismoon. A code comment names one `thismoon ADR-NNNN`, and a doc links
that text to the record on GitHub. A record about srtspec alone goes in
`docs/adr/NNNN-slug.md` here.

## See also

- Authoring a manifest: `docs/declaring-access.md`
- Files and environment variables a launch reads: `config.md`
- Recipe: `recipes/srtspec/CLAUDE.md`
- Releases: `docs/releasing.md`
