# Declaring access

An access manifest is a short YAML block that says what one process may read,
write and connect to. srtspec renders it to the settings JSON that srt
([anthropics/sandbox-runtime](https://github.com/anthropics/sandbox-runtime))
enforces. You edit the YAML and never the JSON.

A process gets its policy from up to three layers:

| Layer | Where it lives | Who writes it |
|---|---|---|
| `base` | `~/.config/srt/<label>.json` | srtspec, rendered from the manifest |
| `local` | `~/.config/srt/<label>.local.json` | you, for one machine; optional |
| `env` | the `SRT_RUN_ALLOW_DOMAINS` variable | whoever starts the process; optional |

The label is the process's name in all three.

- [Try it](#try-it): one example from manifest to running process
- [The manifest](#the-manifest): where it goes and every field
- [The fleet default](#the-fleet-default): what every render holds
- [The commands](#the-commands): render, check, generate, verify, run, explain, doctor
- [The machine-local expansion layer](#the-machine-local-expansion-layer)
- [srt keys](#srt-keys): how to read a render
- [When something is refused](#when-something-is-refused)

## Try it

The steps build a small repo in `/tmp/srtspec-demo` and one label,
`notes-demo`. Run them in order, in one shell. The `run` steps need srt and
bun or node, as the [README](../README.md#install) says.

1. Write a manifest for a component, and give it a recipe directory to render
   into:

   ```sh
   mkdir -p /tmp/srtspec-demo/services/notes-demo /tmp/srtspec-demo/recipes/notes-demo
   cd /tmp/srtspec-demo
   cat > services/notes-demo/service-info.yaml <<'EOF'
   kind: Component
   metadata:
     name: notes-demo
   spec:
     access:
       sandbox: srt
       workdir: ~/.local/share/notes-demo
       listen: 8080
       reads: [~/code, workdir]
       writes: [workdir, temp]
       deny: ["~/code/**/.env"]
   EOF
   ```

2. Render it, and link the result to where a launch looks for it:

   ```sh
   srtspec generate .
   mkdir -p ~/.config/srt
   ln -s "$PWD/recipes/notes-demo/notes-demo.srt.json" ~/.config/srt/notes-demo.json
   ```

   ```text
   wrote   recipes/notes-demo/notes-demo.srt.json (from services/notes-demo/service-info.yaml)
   ```

3. Read a file the manifest does not name:

   ```sh
   mkdir -p ~/notes-demo
   echo "buy milk" > ~/notes-demo/today.md
   srtspec run ~/.config/srt/notes-demo.json -- cat ~/notes-demo/today.md
   ```

   ```text
   srt-run: notes-demo runtime bun
   cat: /Users/you/notes-demo/today.md: Operation not permitted
   ```

4. Open that directory on this machine only, and read the file again:

   ```sh
   cat > ~/.config/srt/notes-demo.local.json <<'EOF'
   {
     "_comment": "this machine keeps its notes in ~/notes-demo",
     "filesystem": { "allowRead": ["~/notes-demo"] }
   }
   EOF
   srtspec run ~/.config/srt/notes-demo.json -- cat ~/notes-demo/today.md
   ```

   ```text
   srt-run: notes-demo runtime bun
   buy milk
   ```

The sections below keep using these files. When you are done, delete
`/tmp/srtspec-demo`, `~/notes-demo`, and in `~/.config/srt` the files
`notes-demo.json`, `notes-demo.local.json` and `merged/notes-demo.json`.

## The manifest

A manifest lives in one of two places:

- **`spec.access` in a `service-info.yaml`**, for a component with its own
  directory. The file may hold several YAML documents, but only one may
  declare `spec.access`, and that one must have `kind: Component`.
- **A standalone `access.yaml`**, for a recipe directory with no component.
  It holds the same fields at the top level.

Add a standalone one to the demo repo:

```sh
mkdir -p recipes/fetcher
cat > recipes/fetcher/access.yaml <<'EOF'
sandbox: srt
egress: [api.example.com, "*.example.org:443", via SRT_RUN_ALLOW_DOMAINS]
reads: [~/bin]
writes: [temp]
tls: true
EOF
```

### Fields

Only `sandbox` is required.

| Field | Meaning | Renders to |
|---|---|---|
| `sandbox` | `srt`, `seatbelt` (a hand-written macOS sandbox profile) or `none`. | Only `srt` renders a file. |
| `reason` | Why the process is not under srt. Required for `seatbelt` and `none`. | Nothing. |
| `label` | The process's name: letters, digits, `.`, `_` and `-`. Defaults to the component's `metadata.name`, or to the directory name for an `access.yaml`. | The file name, `<label>.srt.json`. |
| `workdir` | The process's own state directory. No globs. | The value of the `workdir` symbol. |
| `listen` | The loopback port it serves on, up to 65535. | `network.allowLocalBinding: true`. The port number itself is not enforced. |
| `local` | Loopback services it calls, by lowercase name, such as `events`. Not an address. | `network.allowLocalBinding: true`. The names are not enforced. |
| `egress` | External hosts: `host`, `*.domain`, or either with `:port`. | `network.allowedDomains` |
| `reads` | Paths it may read under the home directory. | `filesystem.allowRead` |
| `writes` | Paths it may write. | `filesystem.allowWrite` |
| `tls` | `true` when it checks TLS certificates in-process, as Go binaries do. | `enableWeakerNetworkIsolation: true` |
| `deny` | Paths it may not read inside a `reads` directory, such as `.env` files. | `filesystem.denyRead`, after `~` |
| `extra` | Raw srt settings for anything the other fields can't say. | Merged last; see below. |

An unknown field is an error, so a misspelled `deny` can't get lost.

### Paths

- A path starts with `/` or `~/`. Globs work: `~/code/**/.env`.
- `reads` and `writes` take two symbols. `workdir` is the `workdir` field's
  value. `temp` is `/private/tmp` plus `/private/var/folders`.
- Write `temp` when the process uses temp files, even though every render
  allows both directories anyway. The manifest is there to be read.
- `reads` and `writes` refuse `~`, `~/` and `/`. Name the directories the
  process needs, and keep each entry as narrow as you can.
- A `deny` that starts with `~/` must sit under a `reads` entry. Anywhere else
  `~` is denied already, so the entry is taken for a typo.

srt matches the real path of a file. When a path in `reads` is a symlink, the
link's target must be readable too. If only one machine has that link, put the
target in that machine's [expansion layer](#the-machine-local-expansion-layer).

### Hosts that differ per machine

Write the literal `via SRT_RUN_ALLOW_DOMAINS` in `egress`. It renders to
nothing. It tells the reader that the real host arrives at launch, in the
`SRT_RUN_ALLOW_DOMAINS` variable, so the host name stays out of the repo.

### extra

`extra` holds srt settings in srt's own shape:

```yaml
extra:
  allowPty: true
  network:
    allowMachLookup: ["com.example.*"]
```

It merges over what the other fields rendered: objects merge key by key, lists
add their new entries at the end, and any other value replaces the rendered
one. A key whose type clashes, such as a string where a list belongs, is an
error. [srt keys](#srt-keys) lists the useful ones.

## The fleet default

Every render starts from the same settings, whatever the manifest says. This
default is built into the `kit/access` package of
[`github.com/mad01/thismoon`](https://github.com/mad01/thismoon/tree/main/kit/access),
at the version `go.mod` pins. No config file changes it.

| Setting | Default |
|---|---|
| `filesystem.denyRead` | `["~"]`: the whole home directory |
| `filesystem.allowRead` | empty |
| `filesystem.allowWrite` | `/private/tmp` and `/private/var/folders` |
| `filesystem.denyWrite` | empty |
| `network.allowedDomains` | empty: no external host |
| `network.deniedDomains` | empty |

Reads outside the home directory are open, because srt allows every read that
`denyRead` doesn't cover. The temp directories are writable because
`srtspec run` points the child's `TMPDIR` at the caller's, or at
`/private/tmp` when the caller has none.

After `extra` is merged, the renderer checks the result. It refuses to render
when:

- one of the six lists above is missing or not a list;
- `allowedDomains` holds `*` or `*:port`;
- `denyRead` does not hold `~`;
- an `allowWrite` entry in `~/` form is, contains or sits inside
  `~/.config/srt` or `~/.config/ralph/sources`. The policies live there, and a
  process that can write them could change its own. The check compares the
  text of the entry, so write every home path with `~/`.

`extra` can widen a policy a lot within those checks, so review it with care.

## The commands

### render

`srtspec render <manifest>` prints the settings for one manifest. With
`-o <file>` it writes them to a file in an existing directory.

```sh
srtspec render recipes/fetcher/access.yaml
```

```json
{
  "enableWeakerNetworkIsolation": true,
  "filesystem": {
    "allowRead": [
      "~/bin"
    ],
    "allowWrite": [
      "/private/tmp",
      "/private/var/folders"
    ],
    "denyRead": [
      "~"
    ],
    "denyWrite": []
  },
  "network": {
    "allowedDomains": [
      "api.example.com",
      "*.example.org:443"
    ],
    "deniedDomains": []
  }
}
```

The same manifest always gives the same bytes: sorted keys, lists in manifest
order without duplicates, two-space indent.

A file named `service-info.yaml` is read for its `spec.access`. Any other file
name is read as a standalone manifest.

### generate

`srtspec generate [root]` renders every manifest in a repo. The root defaults
to the current directory.

```sh
srtspec generate .
```

```text
wrote   recipes/fetcher/fetcher.srt.json (from recipes/fetcher/access.yaml)
ok      recipes/notes-demo/notes-demo.srt.json (from services/notes-demo/service-info.yaml)
```

| Manifest | Renders to |
|---|---|
| `<name>/service-info.yaml` | `recipes/<name>/<label>.srt.json` |
| `services/<name>/service-info.yaml` | `recipes/<name>/<label>.srt.json` |
| `tools/<name>/service-info.yaml` | `recipes/<name>/<label>.srt.json` |
| `recipes/<name>/access.yaml` | the same directory, `<label>.srt.json` |
| `recipes/<group>/<name>/access.yaml` | the same directory, `<label>.srt.json` |

`<name>` is the directory's name, not the component's. The recipe directory
must exist already. Files under a `testdata` directory are skipped.

`wrote` means the file changed and `ok` means it was current. A manifest with
`sandbox: none` or `seatbelt` prints a `skip` line. A `.srt.json` file in a
recipe directory that no manifest renders makes the command exit 1.

### check

`srtspec check <manifest> <settings.json>` compares one settings file to its
manifest by meaning. Key order, layout, and the order and repeats of list
entries don't count.

```sh
srtspec check services/notes-demo/service-info.yaml recipes/notes-demo/notes-demo.srt.json
```

```text
ok: recipes/notes-demo/notes-demo.srt.json matches services/notes-demo/service-info.yaml
```

To see drift, compare the file to the other manifest. It prints a diff from
the settings file to the render, and exits 1:

```sh
srtspec check recipes/fetcher/access.yaml recipes/notes-demo/notes-demo.srt.json
```

```diff
--- recipes/notes-demo/notes-demo.srt.json
+++ recipes/fetcher/access.yaml (rendered)
@@ -1,22 +1,22 @@
 {
+  "enableWeakerNetworkIsolation": true,
   "filesystem": {
```

The rest of the diff is cut here. The last line, on stderr, names both files
and says `drifted from`.

### verify

`srtspec verify [root]` checks a whole repo and writes nothing. Run it in
continuous integration (CI) in a repo that commits settings files.

```sh
srtspec verify .
```

```text
ok      recipes/fetcher/fetcher.srt.json (renders from recipes/fetcher/access.yaml)
ok      recipes/notes-demo/notes-demo.srt.json (renders from services/notes-demo/service-info.yaml)
```

It prints one line per check and exits 1 when any line says `FAIL`:

- **Renders.** Each settings file must match its manifest's render byte for
  byte. This is stricter than `check`.
- **Orphans.** Each `.srt.json` in a recipe directory needs a manifest.
- **Undeclared launches.** A component whose recipe registers a service with
  [`t-man add`](https://github.com/mad01/t-man) must declare `spec.access`,
  even if only as `sandbox: none` with a reason.
- **Expansion layers.** Each `<label>.local.json` kept in a recipe directory
  may only widen the `<label>.srt.json` beside it. Without that file beside
  it, the check can't tell whether the layer undoes one of its denies, and the
  `ok` line says so.

A repo with nothing to check also exits 1.

### run

`srtspec run <settings-file> [--] <command> [args...]` merges the layers and
starts the command under srt. On a machine that uses this repo's
[recipe](../recipes/srtspec/CLAUDE.md), `~/code/bin/srt-run` does the same.

```sh
srtspec run ~/.config/srt/notes-demo.json -- env | grep '^SRT_RUN='
```

```text
srt-run: notes-demo runtime bun
SRT_RUN=notes-demo
```

The first line goes to stderr. srtspec then replaces itself with srt, so the
exit code you get is srt's, and srt passes on the command's.

srtspec does not install settings files. Link or copy each render to
`~/.config/srt/<label>.json` yourself, as [Try it](#try-it) does. The label
comes from the file name without `.json`. If you run a file straight from a
recipe directory, `fetcher.srt.json` gives the label `fetcher.srt`, and
`fetcher.local.json` is not used. Set `SRT_RUN_LABEL` to correct that:

```sh
SRT_RUN_LABEL=fetcher srtspec run recipes/fetcher/fetcher.srt.json -- env | grep '^SRT_RUN='
```

```text
srt-run: fetcher runtime bun
SRT_RUN=fetcher
```

These variables change a launch:

| Variable | Effect |
|---|---|
| `SRT_RUN_ALLOW_DOMAINS` | Adds hosts, separated by commas without spaces: `a.example.com,b.example.com:443`. `*` and `*:port` are refused. |
| `SRT_RUN_LABEL` | Sets the label instead of the file name. |
| `SRT_RUN_RUNTIME` | `bun` or `node`, for srt itself. Unset, bun when it is installed, else node. |
| `SRT_DEBUG` | Any value prints srt's debug output. When something is merged, it also prints the merged hosts and the layer file used. |

srtspec stops before srt starts with one of these exit codes:

| Code | Cause |
|---|---|
| 1 | A refused layer or host, or a settings file that can't be merged. |
| 2 | Wrong usage: no command, a bad label, an unknown runtime. |
| 127 | srt or its runtime is not installed. |

### explain

`srtspec explain <label>` shows the policy a launch would get, without
launching. It reads `~/.config/srt/<label>.json`, the layer beside it, and
`SRT_RUN_ALLOW_DOMAINS` from your shell. The last column is the layer each
entry came from.

```sh
SRT_RUN_ALLOW_DOMAINS=share.example.net srtspec explain notes-demo
```

```text
srt policy for notes-demo
  base   ~/.config/srt/notes-demo.json
  local  ~/.config/srt/notes-demo.local.json
  env    SRT_RUN_ALLOW_DOMAINS=share.example.net

filesystem.allowRead       ~/code                     base
filesystem.allowRead       ~/.local/share/notes-demo  base
filesystem.allowRead       ~/notes-demo               local
filesystem.allowWrite      ~/.local/share/notes-demo  base
filesystem.allowWrite      /private/tmp               base
filesystem.allowWrite      /private/var/folders       base
filesystem.denyRead        ~                          base
filesystem.denyRead        ~/code/**/.env             base
filesystem.denyWrite       (empty)                    base
network.allowLocalBinding  true                       base
network.allowedDomains     share.example.net          env
network.deniedDomains      (empty)                    base
```

When the settings file is missing or a layer would be refused, explain prints
the reason and exits 1. It does not check that srt or bun is installed;
[doctor](#doctor) does.

A service often starts with its own environment. Set `SRT_RUN_ALLOW_DOMAINS`
to the service's value to see what the service gets.

### doctor

`srtspec doctor` checks that this machine can launch, without launching or
writing anything. It looks for srt and its runtime the way `run` does, then
checks every settings file and layer in `~/.config/srt`.

```text
ok srt-found
ok runtime-found
ok settings-dir
ok settings-launchable
ok merged-dir
ok allow-domains
all checks passed; for semantics and gotchas run 'srtspec docs'
```

A check that finds a problem prints `FAIL` with the cause, and doctor exits 1.

## The machine-local expansion layer

Use this layer when one machine needs more than the manifest gives: another
code directory, a cache, a host only that machine talks to. The file is
`~/.config/srt/<label>.local.json`, and you write it by hand. It is JSON in
srt's shape, with only these keys:

| Key | Value | What merging does |
|---|---|---|
| `network.allowedDomains` | list of hosts | adds to the list |
| `network.allowMachLookup` | list of service names | adds to the list |
| `network.allowUnixSockets` | list of socket paths | adds to the list |
| `network.allowLocalBinding` | `true` | turns it on |
| `filesystem.allowRead` | list of paths | adds to the list |
| `filesystem.allowWrite` | list of paths | adds to the list |
| `enableWeakerNetworkIsolation` | `true` | turns it on |
| `_comment` | anything | nothing; it is your note |

The layer may only widen the policy. srtspec refuses the launch when the layer:

- holds any other key, `denyRead` and `allowPty` included, or a `_comment`
  below the top level;
- sets one of the two switches to anything but `true`;
- has a list that holds anything but non-empty strings;
- allows `*` or `*:port` as a host;
- allows reading or writing `~` or `/`;
- allows a path that is also written as a deny in the settings file, such as
  `~/code/**/.env` in the demo;
- allows writing to `~/.config/srt` or `~/.config/ralph/sources`, to a
  directory under your home that contains one of them, or to a path inside
  one.

A path under your home directory counts the same in full and with `~/`. Write
it with `~/`, and name the narrowest directory that works.

At launch srtspec merges the layer and the hosts from `SRT_RUN_ALLOW_DOMAINS`
into a copy, `~/.config/srt/merged/<label>.json`, and srt reads that.
`allowedDomains` and every list the layer adds to come out sorted, without
repeats. Don't edit the copy: the
next launch overwrites it. With no layer and no hosts there is nothing to
merge, so srt reads the settings file itself and an older copy stays behind
unused.

```sh
cat ~/.config/srt/merged/notes-demo.json
```

`allowRead` in it now holds `~/notes-demo` beside the two manifest entries.

srt reads settings when the process starts. After you edit a layer, restart
the process. After you edit a manifest, run `srtspec generate` and then
restart.

## srt keys

These are the keys a render or `extra` most often holds. srt has more; its own
documentation covers them.

| Key | Effect |
|---|---|
| `network.allowedDomains` | External hosts the process may reach. Empty means none. |
| `network.deniedDomains` | Hosts refused even when `allowedDomains` matches them. |
| `network.allowLocalBinding` | Lets the process listen on local ports and connect to any localhost port. |
| `network.allowMachLookup` | More macOS (Mach) services it may look up. One `*` at the end matches a prefix. |
| `network.allowUnixSockets` | Unix socket paths it may use. |
| `filesystem.denyRead` | Paths it may not read. Every other path is readable. |
| `filesystem.allowRead` | Paths opened again inside a denied directory. |
| `filesystem.allowWrite` | Paths it may write. Every other path is read-only, apart from a few srt needs itself. |
| `filesystem.denyWrite` | Paths closed again inside an `allowWrite` directory. |
| `enableWeakerNetworkIsolation` | Lets the process reach the macOS trust service, which Go needs to check TLS certificates. |
| `allowAppleEvents` | Lets the process control other apps through Apple Events. |
| `allowPty` | Lets the process open a pseudo-terminal. |

A deny inside an allowed directory still holds: with `~/code` in `allowRead`
and `~/code/**/.env` in `denyRead`, the `.env` files stay closed.

## When something is refused

Work through these in order. When nothing starts at all, run `srtspec doctor`
first.

1. **Look at the policy.** `srtspec explain <label>` either lists what the
   process may reach or says why it can't start.
2. **Try the one access by hand.** Run a small command under the same policy,
   such as `cat <file>` or `ls <directory>`:

   ```sh
   srtspec run ~/.config/srt/notes-demo.json -- ls ~/notes-demo
   ```

3. **Pick the layer to change.** Every machine needs it: edit the manifest and
   run `srtspec generate`. Only this one does: edit
   `~/.config/srt/<label>.local.json`.
4. **Restart the process**, and run `srtspec explain <label>` again.

| What you see | Cause and fix |
|---|---|
| `unknown field "write"` | A misspelled field. The [field list](#fields) has the names. |
| `sandbox none needs a reason` | Add `reason`. |
| `Operation not permitted` on a path you allowed | The path may be a symlink. Allow its target too. |
| `CONNECT tunnel failed, response 403` | The host is not in `allowedDomains`. |
| `may only widen the policy; refusing to launch` | The lines below it name each problem in the expansion layer. |
| `no recipe directory` | Create `recipes/<name>/`, named after the manifest's directory. |
| `drifted from` or `does not exist` in verify | Run `srtspec generate` and commit the result. |
| `no manifest renders` | Write a manifest for the settings file, or delete the file. |

`srtspec docs` prints more failure messages and their fixes.
