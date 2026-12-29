# srtspec configuration

## Where config lives

srtspec has no config file of its own. The policy comes from the manifests and
settings files it is pointed at, and a few environment variables change a
launch.

`run`, `explain` and `doctor` read one directory, `~/.config/srt`. The path is
fixed: `XDG_CONFIG_HOME` does not move it.

| File | Who writes it | What it is |
|---|---|---|
| `<label>.json` | `srtspec render` or `generate`, then linked or copied here | the settings for one process |
| `<label>.local.json` | you, by hand | what this machine adds; optional |
| `merged/<label>.json` | `srtspec run` | the copy srt reads when something was added |

`run` takes the settings file as an argument, so that file can live anywhere.
The layer and the merged copy always sit in `~/.config/srt`, found by label.

Three sources apply in this order, and the last two only add:

1. The settings file.
2. `<label>.local.json`. A layer that does more than widen stops the launch.
3. The hosts in `SRT_RUN_ALLOW_DOMAINS`.

[`docs/declaring-access.md`](docs/declaring-access.md) has the manifest fields
and the [keys a layer may hold](docs/declaring-access.md#the-machine-local-expansion-layer).

## Environment variables

`run` reads these from the process that starts it:

| Variable | Default | Effect |
|---|---|---|
| `SRT_RUN_ALLOW_DOMAINS` | unset | More hosts to allow, separated by commas without spaces: `a.example.com,b.example.com:443`. `*` and `*:port` are refused. The confined command does not see the variable. |
| `SRT_RUN_LABEL` | the settings file's name without `.json` | The label. Letters, digits, `.`, `_` and `-` only. |
| `SRT_RUN_RUNTIME` | bun when installed, else node | What runs srt: `bun` or `node`. |
| `SRT_DEBUG` | unset | Any value prints srt's debug output. When something is merged, it also prints the merged hosts and the layer used. |
| `TMPDIR` | `/private/tmp` | Passed on to the command as `CLAUDE_CODE_TMPDIR`, and created when missing. |
| `PATH` | | Searched for srt, bun and node after mise's shims and the system directories. |
| `HOME` | | Where `~/.config/srt` and mise's directories are. |

`explain` reads `HOME` and `SRT_RUN_ALLOW_DOMAINS`. `doctor` reads those two,
`PATH` and `SRT_RUN_RUNTIME`.

`run` also sets `BUN_RUNTIME_TRANSPILER_CACHE_PATH=0` when bun runs srt,
whatever the caller set. bun starts before the sandbox does, and a cache file
written by a sandboxed process would run outside it.

## Example

A process `notes` whose settings are installed, on a machine where it also
needs one more directory:

```text
~/.config/srt/
  notes.json          linked from the repo that renders it
  notes.local.json    written by hand on this machine
```

`notes.local.json`:

```json
{
  "_comment": "this machine keeps the notes in ~/notes",
  "filesystem": {"allowRead": ["~/notes"]}
}
```

Check the machine, look at the result, then launch with one more host:

```bash
srtspec doctor
srtspec explain notes
SRT_RUN_ALLOW_DOMAINS=share.example.net srtspec run ~/.config/srt/notes.json -- notes serve
```
