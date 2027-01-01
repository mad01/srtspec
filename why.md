# why srtspec

## The problem

Every sandboxed process in the fleet runs under a hand-written srt settings
file. The JSON says what the kernel enforces, but not why: which entry is the
listening port, which read is the binary, which host is a machine's own.
Reviewers had to reverse-engineer intent from six lists. The same rules (no
bare `*` host, `~` read-denied, no write into the policy directory) were
re-checked by a shell test after the fact, when they could have been
impossible to write in the first place.

On a machine, the question flips: what does this process actually get once
the launcher adds the hosts from `SRT_RUN_ALLOW_DOMAINS` and any local
widening? Answering it meant reading two files and an environment variable
and merging them by hand. The launcher itself was a shell script with the
widening rules written a second time in jq.

## Why its own tool

The manifest (spec.access in service-info.yaml, or a recipe's access.yaml)
is a short YAML block a reviewer reads in seconds. Something has to turn it
into the JSON srt reads, check the committed JSON never drifts from it,
merge a machine's layers into it at launch, and explain the merged result
on a live machine. Those jobs share one schema and one merge, so they live
in one binary; the schema itself sits in the `access` package
of the moon-kit module, so any other Go tool can read it too.

## Why this shape

No serve process, no store, no MCP server: every command reads files and
exits, and run ends by becoming srt. observe is the exception: it stays up
beside the command it runs. Rendering is deterministic so CI can
diff it. run and explain share one merge and run the same fixtures, so
explain cannot promise a policy the launcher would refuse.

## Non-goals

srtspec is not a sandbox. srt and the kernel do the confining; srtspec writes
the policy, checks it and hands it over.

- It doesn't supervise. run ends by becoming srt, so restarts, logs and
  schedules belong to whatever started it.
- It doesn't watch for denials. It tags each process with `SRT_RUN=<label>`
  so another tool can tell them apart.
- observe is the one exception to those two. srt only blocks, so without it you
  find a policy one denial at a time, and an early denial hides the needs that
  come after it. observe runs the command unconfined and logs what the policy
  would deny. The kernel never stores those reports, so a parent has to stay up
  and read them live ([thismoon ADR-0027](https://github.com/mad01/thismoon/blob/main/docs/adr/0027-access-manifest-source-of-truth.md),
  amendment of 2027-01-01).
- It doesn't install anything on a machine: not srt, not a runtime, not the
  settings files. doctor reports what is missing and repairs nothing.
- It doesn't let a machine narrow a policy. A local layer only widens, and a
  tighter policy is a change to the manifest.
- It doesn't render for other sandboxes. A manifest can say `seatbelt` or
  `none` with a reason, and srtspec renders nothing for it.
