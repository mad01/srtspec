# Security

srtspec renders sandbox policy and launches processes under it, on one macOS
machine. The sandbox itself is
[srt](https://github.com/anthropics/sandbox-runtime); srtspec decides what
settings it gets. These count as security issues: a render that grants more
than its manifest declares, `srtspec run` starting a process with a wider
policy than `srtspec explain` shows, a machine-local layer that does more than
widen being accepted, or a command started outside the sandbox. A hole in the
sandbox itself belongs to the srt project.

## Reporting a vulnerability

Use GitHub's private vulnerability reporting: open the Security tab of this
repository and choose "Report a vulnerability". That keeps the details out of
the public issue list until a fix has shipped.

Include the output of `srtspec version -o json` and steps to reproduce.

## What to expect

This is a one-person project. Reports get an acknowledgement within a week.
Fixes ship as a normal release, with a line in `CHANGELOG.md`.

## Supported versions

Only the latest release gets fixes. Releases are tagged `vX.Y.Z`.
