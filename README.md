# srtspec

![srtspec: sandbox settings from one access manifest. A hand-drawn style bucket sits in a sandbox and holds the plan of its sandcastle.](docs/banner.png)

Render sandbox access manifests to srt (anthropics/sandbox-runtime) settings
JSON and check committed settings for drift. Verify a whole repo's renders
and expansion layers the way CI does, launch a process under srt with the
machine's layers merged in (the work behind `~/code/bin/srt-run`), and
explain the effective policy such a launch gets.

## Install

```bash
make install   # builds ~/code/bin/srtspec and codesigns it
```

Building needs Go at the version in `go.mod`. `srtspec run` also needs srt
itself (`npm:@anthropic-ai/sandbox-runtime`, installed with
[mise](https://mise.jdx.dev)) and bun or node.

On a machine managed by [ralph](https://github.com/mad01/ralph), the recipe in
`recipes/srtspec/` builds and installs srtspec and links `~/code/bin/srt-run`.
Load this repo as a remote recipe source named `srtspec`;
[the recipe's `CLAUDE.md`](recipes/srtspec/CLAUDE.md) shows the stanza.

Each [release](https://github.com/mad01/srtspec/releases) also carries a signed
darwin/arm64 binary; [`docs/releasing.md`](docs/releasing.md) shows how to
verify a download.

### With mise

[mise](https://mise.jdx.dev) installs the released binary, macOS arm64 only:

```bash
mise use -g github:mad01/srtspec
```

mise installs the binary and nothing else. `srtspec run` still needs srt and
bun or node, as above, and the `srt-run` link comes from the recipe.

## Usage

The paths below are from a repo that keeps its manifests in `services/` and
`recipes/`, such as [thismoon](https://github.com/mad01/thismoon).

```bash
srtspec render services/events/service-info.yaml        # JSON to stdout
srtspec render recipes/claude-mcp/access.yaml -o out.json
srtspec check services/events/service-info.yaml recipes/events/events.srt.json
srtspec generate .                                      # every manifest in the repo
srtspec verify .                                        # CI gate: renders current, no orphans, launches declared, layers only widen
srtspec run ~/.config/srt/events.json -- events serve   # what srt-run execs: merge the layers, exec srt
srtspec observe ~/.config/srt/events.json -- events serve   # NOT confined: log what the policy would deny
srtspec audit events                                    # sum up that log
srtspec audit events --suggest                          # the manifest entries that log asks for
srtspec explain events                                  # base + local + env, with layers
srtspec doctor                                          # can this machine launch: srt, runtime, settings, layers
srtspec docs                                            # the operating doc
```

## The manifest

```yaml
spec:
  access:
    sandbox: srt                     # srt | seatbelt | none (none and seatbelt need a reason)
    workdir: ~/.local/state/moondb   # the value of the workdir symbol
    listen: 7433                     # turns on allowLocalBinding
    local: [events]                  # loopback peers; also turns on allowLocalBinding
    egress: [via SRT_RUN_ALLOW_DOMAINS]   # or host / *.domain / host:port
    reads: [~/code, workdir]
    writes: [workdir, temp]          # temp is /private/tmp and /private/var/folders
    tls: true                        # enableWeakerNetworkIsolation, for Go TLS
    deny: [~/code/**/.env]           # extra read denies under the reads roots
    extra: {allowAppleEvents: true}  # raw srt settings, merged last
```

Every render starts from a fixed default: the home directory is closed to
reads, only the temp directories are writable, and no external host is
reachable. The manifest opens what the process needs. When one machine needs
more, add it to `~/.config/srt/<label>.local.json` on that machine; the file
may only widen the policy.

[`docs/declaring-access.md`](docs/declaring-access.md) is the full reference:
an example to follow by hand, every field, the defaults, each command with its
output, and the machine-local layer.

srtspec has no config file of its own. [`config.md`](config.md) lists the files
it uses under `~/.config/srt` and `~/.local/state/srtspec`, and the environment
variables that change a launch.

The wider pattern of running services under srt (why srt, sandboxing a launchd
service, triaging denials, limits) is a separate guide in thismoon:
[`docs/SANDBOXING.md`](https://github.com/mad01/thismoon/blob/main/docs/SANDBOXING.md).
