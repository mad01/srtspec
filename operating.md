# operating srtspec

srtspec turns a sandbox access manifest into the srt
(anthropics/sandbox-runtime) settings JSON the kernel enforces, and shows
the policy a process actually launches under once srt-run merges the
machine-local layers. The manifest is the source of truth; the JSON is
derived and never edited by hand.

## how it runs

There is no serve process, no store and no MCP server. Every command reads
files and exits, except two: run ends by replacing itself with srt, and observe
by replacing itself with a helper that stays up until its command exits:

- `{{.Bin}} render <manifest> [-o out.json]` renders one manifest. A
  manifest is the spec.access block of a component's service-info.yaml, or a
  standalone access.yaml in a recipe directory.
- `{{.Bin}} check <manifest> <settings.json>` exits 1 with a diff when the
  file drifted. Key order and list order do not count as drift.
- `{{.Bin}} generate [root]` renders every manifest in a repo to its
  recipe's `<label>.srt.json`.
- `{{.Bin}} verify [root]` checks every render, orphan and expansion layer
  under a repo without writing, one line per check, and fails a component
  whose recipe launches a process without declaring spec.access. A repo that
  commits settings files runs it in CI.
- `{{.Bin}} run <settings> [--] <command...>` is what `~/code/bin/srt-run`
  execs for every sandboxed service and MCP server. It merges
  `~/.config/srt/<label>.local.json` and SRT_RUN_ALLOW_DOMAINS into
  `~/.config/srt/merged/<label>.json`, picks bun or node, prints
  `srt-run: <label> runtime <bun|node>` to stderr, and execs srt with the
  command as `env SRT_RUN=<label> <command...>`.
- `{{.Bin}} observe <settings> [--] <command...>` merges the same layers as run
  but does NOT confine the command: it reads, writes and connects as you. What
  the policy would deny goes to `~/.local/state/srtspec/observe/<label>.jsonl`,
  one JSON object per line. observe uses srt's library and a live system log
  stream, so it works on macOS only and takes about 2 seconds longer to start
  and to stop. The command's exit status is passed on. Nothing turns observe on
  except this command.
- `{{.Bin}} audit <label> [-o text|json]` groups that log by source, process,
  operation and target, highest count first. Runs append to the log, so delete
  the file before you observe a changed policy.
- `{{.Bin}} audit <label> --suggest [-o text|json]` prints that log as entries to
  add to the access manifest, with the rows behind each one. It changes no file.
  Add only what you can explain.
- `{{.Bin}} explain <label>` reads `~/.config/srt/<label>.json`, then
  `~/.config/srt/<label>.local.json`, then SRT_RUN_ALLOW_DOMAINS, and prints
  each effective entry with the layer it came from.
- `{{.Bin}} doctor` checks what run and observe need on this machine, one
  line per check, and exits 1 when one fails. A missing observe library is a
  skip. It never writes and never starts srt.

## failure modes

"unknown field": the manifest is decoded strictly, so a typo in a field
name fails instead of silently dropping a deny. The fields are sandbox,
reason, label, workdir, listen, local, egress, reads, writes, tls, deny and
extra.

"needs a reason": a manifest with sandbox none or seatbelt must say why the
process is not under srt.

"a bare * allows every host": egress names hosts. A host that differs per
machine is written as the literal `via SRT_RUN_ALLOW_DOMAINS`, and the
wrapper passes the real host at launch.

"reaches ~/.config/srt": no sandbox may write the settings or the ralph
sources cache, or a confined process could rewrite its own policy.

"no manifest renders": generate found a recipes/*/*.srt.json without a
manifest. Declare spec.access (or an access.yaml), or delete the file.

"FAIL" lines from verify: each names a file and the fix. A settings file
that "drifted" or "does not exist" wants `generate`. One that "matches in
meaning but not in layout" was hand-edited, so generate again. A layer that
"srt-run would refuse" must only widen.

"FAIL" lines from doctor name what would stop a launch:

- srt-found, runtime-found: srt, or the bun or node that runs it, is not
  where run looks. Install it with mise.
- settings-dir: `~/.config/srt` is missing or unreadable.
- settings-launchable: one line per label run would refuse, for a file that
  is not a JSON object, a link to nothing, a label that is not a bare word,
  or a layer that does more than widen.
- merged-dir: `~/.config/srt/merged` can't be created or is not yours, so a
  label with a layer or an extra host can't launch.
- allow-domains: SRT_RUN_ALLOW_DOMAINS in this shell holds a bare `*`.

srt-library never fails. "ok srt-library (skipped: observe is unavailable, run
is not affected: ...)" means the library files observe loads are not there, and
the rest of the line says why. doctor can still exit 0; observe exits 127.

doctor sees the environment of the shell it runs in. A service that sets its
own PATH or SRT_RUN_ variables can still differ.

run says "may only widen the policy; refusing to launch": the process did
not start, and the lines under it name each problem with
`~/.config/srt/<label>.local.json`. Exit 1. "srt not found on PATH", "no bun
under" and "cannot find srt's dist/cli.js" are exit 127: install srt (and
bun) with mise, or set SRT_RUN_RUNTIME=node. Exit 2 is a usage error: a
missing command, a label that is not a bare word, or an unknown runtime.

observe refuses what run refuses, with the same messages and exit codes. It
adds these of its own:

- "cannot find the srt package behind", "which observe needs; this srt version
  moved it" and "there is no node on PATH" are exit 127. `{{.Bin}} doctor` shows
  which one; install srt, bun or node with mise.
- "cannot write the observe helper" is exit 1: `~/.config/srt/merged` can't be
  written.
- "observe: refusing to start: cannot load" is exit 1: the settings file is
  missing or srt can't read it.
- "observe: refusing to start:" with "srt changed its profile text" or "srt
  changed its tag" is exit 1: this srt builds a profile the helper can't turn
  report-only. "srt has no" with the name of a function is the same kind of
  problem: srt moved its host matcher or its address check. srtspec needs a fix
  for that srt version; run is not affected.
- "observe: refusing to start: log stream", then the reason, then "so no kernel
  denial would be recorded" is exit 1: `/usr/bin/log stream` ended, failed, or
  printed nothing for 10 seconds. The command did not run.
- "observe: cannot start the command:" is exit 1.
- "observe: cannot check the address of", then the host and the reason: the
  helper failed on that one connection. The command keeps running, but the log
  can miss a network-address row for that host.
- "observe: cannot open", then an address with its port and the reason: srt did
  not take the helper's new allow list, so it blocks the connection. The log has
  the network-address row and a network-blocked row. observe says it once, and
  the command keeps running.
- "observe: log stream ended with status 1; kernel denials are no longer
  recorded" (or another status, a signal, or "failed:"): the command keeps
  running and hosts are still logged, but the log is incomplete. Observe again.
- "observe: cannot write", then the log's path and the reason, then "the log is
  incomplete": a write failed, as on a full disk. observe says it once, and the
  command keeps running. audit can't tell that records are missing.

audit says "no observe log at": nothing was observed under that label on this
machine. Exit 1. "skipped N unreadable lines in" goes to stderr when a line is
not a record, such as one a killed run left half written; the rest still
counts. "no would-be denials logged" means the log holds no denials. "warning:
incomplete log: N observed runs lost the kernel log stream before they ended, so
later denials are missing" goes to stderr too: delete the log and observe again.
"unknown output format" is exit 2: -o takes text or json.

A proxy row says why run would refuse a connection:

- network-host: the host is denied or off the allow list.
- network-address: run refuses the address the name resolves to. The reason
  follows the host, as in
  `localtest.me:80 (resolved to a loopback address)`. This covers loopback,
  link-local, multicast, broadcast, unspecified and cloud metadata addresses,
  this machine's own addresses, and the ones the policy denies. observe lets all
  of them through. A host that is also off the list has a network-host row too.
- network-blocked: observe itself blocked the connection. What the command would
  have done over it is not in the log, so observe again.

To observe a keep-alive service that launchd runs, change its registration. By
hand it doesn't work: launchd restarts the service within a second of
`t-man stop`, and the observed copy can't bind its port.

1. Run the service's own `t-man add` line with `{{.Bin}} observe` in place of
   `srt-run`. When the line names a wrapper script instead, copy the script,
   change `srt-run` to `{{.Bin}} observe` on the copy's exec line, and run the
   `t-man add` line with the copy's path. t-man add is idempotent: a changed
   definition rewrites the job and restarts the service.
2. Use the service, then read `{{.Bin}} audit <label>`. Don't run `ralph up`
   meanwhile when a recipe registers the service: its hook adds the original
   registration again, which ends the observation.
3. Run the original `t-man add` line again, or `ralph up` when a recipe registers
   the service. Then delete the copied script.

The service is NOT confined between steps 1 and 3. `t-man status <name>` shows
which launcher or script the job has, on its Command line.

audit --suggest puts each row in one of these places:

- The YAML at the top: entries the renderer accepts, with the exact paths that
  were observed. When several are in one directory, a comment names it as the
  wider alternative, unless it is home, above home or a well-known broad one.
- "Broad, so not turned on": entries that open far more than what was observed,
  as comments. They are extra.allowAppleEvents, tls and extra.allowPty, the
  sockets of container runtimes and of SSH and GPG agents, and a directory. A path
  counts as a directory when it is one on disk now, holds other logged paths or is
  well known, such as `~/.config`. One that was deleted since can still be live.
  A listing of a directory logs like a read of a file. The note says what each
  one opens.
- "From the launch, not the program": srt's own shell and env logged it before
  the program started. A launch works without it.
- "No manifest field": nothing to add, with the reason. Examples are sysctl-read,
  a connection that skipped srt's proxy, and a write to `~/.zshrc`, which srt
  refuses even when the manifest allows it. A name that srt would read as a
  pattern is here too, and so is a host it rejects, such as `intranet:8080`.
- "Refused by the fleet rules": the renderer would reject the entry. The line is
  its own message, such as a write that "reaches ~/.config/srt". A write to a
  directory that holds your home directory is refused as well.

With -o json the lists are suggestions, no_field and refused. A suggestion or a
row from the launch has launch set to true. A broad suggestion is in suggestions
with broad set to true and its note, so check broad before you apply the list.

--suggest reads the log and looks up on disk which paths are directories. It
doesn't read the policy. It can't tell a path that nothing
allows yet from one that the manifest's deny closes on purpose, such as an .env
file. Adding that path would undo the deny for it.

The observe log has blind spots:

- observe looks a name up before srt does and opens the address it finds. srt
  still blocks the name when its own lookup gives another refused address, or
  when observe's lookup failed or took over 5 seconds. That is a network-blocked
  row. Where the settings have srt terminate TLS, srt looks the name up again for
  each request in a tunnel, so a later request can be blocked too.
- The address and port that observe opens for a name stay open until observe
  exits. From then on a connection to the bare address on that port gets no
  network-host row, because srt doesn't ask observe about it. If you allow the
  address and port to fix the network-address row, that covers the bare address
  too.
- While an address is open, another name that resolves to it and to a public
  address may be connected to the open one. run would use only the public
  address. No row shows the difference.
- A connection that doesn't use srt's proxy shows as a kernel network-outbound
  row, without the host's name.
- The operation can understate the need: a read can show as file-read-metadata.
- A kernel count is a minimum. The system log folds repeats, and the helper
  skips those lines.
- SIGKILL on observe stops the log stream but not the command, which keeps
  running unconfined with nothing logged. Stop observe with SIGTERM or Ctrl-C.
- An observed command can't start another sandbox. macOS doesn't let a sandboxed
  process apply a second profile, and observe runs the command under one too,
  though it blocks nothing. A child started through `srt-run` or `sandbox-exec`
  fails with "sandbox_apply: Operation not permitted" and exit 71. No row says so.
  The child's program never runs, so what it needs is not in the log. The rows of
  the inner launcher are, and they are not the program's needs. The same child
  fails under run. Seen on macOS 26 with srt 0.0.83.
- A service that starts other tools logs their rows too, under each tool's own
  process name. Filter the audit by the PROC column.

explain says "srt-run refuses to launch": the process will not start. The
local layer may only add to allowedDomains, allowRead, allowWrite,
allowMachLookup and allowUnixSockets, and set allowLocalBinding or
enableWeakerNetworkIsolation to true. Fix or delete
`~/.config/srt/<label>.local.json`.

## version skew

Nothing runs between commands, so the only skew is a stale binary:
`{{.Bin}} version -o json` reports the installed build. Settings files are
read at spawn time; after changing one, restart the process it confines.

## first moves

1. `{{.Bin}} doctor` to see whether this machine can launch at all
2. `{{.Bin}} explain <label>` to see what a sandboxed process may reach
3. `{{.Bin}} run ~/.config/srt/<label>.json <command>` to probe a process by hand
4. `{{.Bin}} observe ~/.config/srt/<label>.json <command>`, then
   `{{.Bin}} audit <label>`, to list what a policy is missing. The command is
   not confined. Add --suggest to audit to get the manifest entries
5. `{{.Bin}} check <manifest> <settings.json>` before editing either
6. `{{.Bin}} docs` for this page
