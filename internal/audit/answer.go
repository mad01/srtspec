package audit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The manifest fields a suggestion can name, dotted from the manifest's top.
// Those under extra are srt's own keys.
const (
	fieldListen       = "listen"
	fieldEgress       = "egress"
	fieldReads        = "reads"
	fieldWrites       = "writes"
	fieldTLS          = "tls"
	fieldAppleEvents  = "extra.allowAppleEvents"
	fieldPty          = "extra.allowPty"
	fieldLocalBinding = "extra.network.allowLocalBinding"
	fieldRawHosts     = "extra.network.allowedDomains"
	fieldMachLookup   = "extra.network.allowMachLookup"
	fieldUnixSockets  = "extra.network.allowUnixSockets"
)

// Names and shapes in the log: observe's own operations, then the kernel's.
const (
	srcProxy       = "proxy"
	opHost         = "network-host"
	opAddress      = "network-address"
	opBlocked      = "network-blocked"
	opMetadata     = "file-read-metadata"
	opBind         = "network-bind"
	localPrefix    = "local:"                            // a TCP or UDP port of this machine
	trustd         = "com.apple.trustd.agent"            // srt opens it for tls
	dnsSocket      = "/private/var/run/mDNSResponder"    // where the system's name lookups go
	resolvedToLoop = " (resolved to a loopback address)" // srt's reason, as observe logs it
	resolvedToDeny = "a deny-listed address"             // from deniedDomains
	resolvedToList = "a listed address"                  // from deniedResolvedAddresses
)

// Why a row has no entry to suggest.
const (
	reasonStreamLost = "The kernel's reports stopped before these runs ended, so the log is incomplete. Delete it and observe again."
	reasonBlocked    = "observe blocked this connection itself, so the program may have stopped early. Observe again."
	reasonPolicyDeny = "The policy denies this address on purpose, and no entry to add undoes that. See its deniedDomains and deniedResolvedAddresses."
	reasonNoAddress  = "The log doesn't hold the address the name resolved to. To allow it, look it up and add address:port to egress."
	reasonOutside    = "Reads outside ~ are open by default, so a deny in the policy closes this one. Change that deny if the read is right."
	reasonPattern    = "The name holds a pattern character, so a manifest entry would open more than what was observed."
	reasonProtected  = "srt refuses writes to shell, git, editor and agent config below the directory it starts in, whatever the manifest allows."
	reasonPortOnly   = "The connection skipped srt's proxy, so the log has no host. A service on this machine needs listen or local. Any other host needs the program to use the proxy."
	reasonSysctl     = "srt has no setting for sysctls. Most programs run without the ones it denies."
	reasonHost       = "srt takes a full host name with a dot in it, localhost or an IP address, and refuses to start with any other entry. Have the program use the full name."
	reasonNoService  = "The log doesn't hold the service's name."
	reasonPrivate    = "This service belongs to one app, framework or process. allowMachLookup opens global services only, and srt has no setting for these."
	reasonSocketDir  = "This is a directory, and allowUnixSockets opens every socket below its entry. Name the socket itself."
	reasonSocket     = "The program created a socket that is not TCP or UDP, and the row doesn't say which kind. An allowUnixSockets entry lets it create Unix sockets, so look for a row with the socket's path. srt has no setting for other kinds, such as routing sockets."
	reasonOther      = "srt has no setting that opens this operation."
)

// What a broad entry opens. The first three follow srt's own description of the
// key and the rules it adds for it (sandbox-config.js, macos-sandbox-utils.js).
const (
	noteSocket      = "A socket gives whatever the daemon behind it allows, and that daemon runs outside the sandbox."
	noteControl     = noteSocket + " This looks like the socket of a container runtime, which can start a container with your files in it, or of an SSH or GPG agent, which signs with your keys."
	noteAppleEvents = "This removes code-execution isolation. The program can launch other apps outside the sandbox, with no prompt and none of its file or network limits. It can also script running apps, as far as macOS automation consent lets it."
	noteTLS         = "This weakens network isolation: srt calls the trust service a potential data exfiltration vector. Only a program that checks TLS certificates itself, as Go programs do, needs it."
	notePty         = "This opens pseudo-terminals, and lets the program read and write every /dev/ttys device your user can open, other terminal windows included."
	noteTree        = "The row can be a listing of this directory or a change to the directory itself. The entry opens everything below it. Name the exact paths instead when you can."
)

// srtProtected matches the paths srt never lets a command write below its
// start directory: DANGEROUS_FILES, DANGEROUS_DIRECTORIES and the git entries
// in srt's sandbox-utils.js and macos-sandbox-utils.js.
var srtProtected = regexp.MustCompile(
	`/(\.(gitconfig|gitmodules|bashrc|bash_profile|zshrc|zprofile|profile|ripgreprc|mcp\.json|vscode|idea)` +
		`|\.claude/(commands|agents)|\.git/(hooks|config))(/|$)`)

// ptyDevice matches the devices allowPty opens. An ioctl row writes the path
// as path:<path> ioctl-command:<command>.
var ptyDevice = regexp.MustCompile(`^(path:)?/dev/(ptmx|ttys)`)

// appleEventServices are the services srt opens for allowAppleEvents. open needs
// the last two on macOS 14 and 15 (macos-sandbox-utils.js).
var appleEventServices = []string{
	"com.apple.coreservices.appleevents",
	"com.apple.CoreServices.coreservicesd",
	"com.apple.coreservices.quarantine-resolver",
}

// controlSocket matches, in a folded path, the sockets of container runtimes and
// of the SSH and GPG agents. A match only turns the entry into a comment, so the
// names are loose.
var controlSocket = regexp.MustCompile(
	`docker|containerd|podman` +
		`|(ssh|gpg)-?agent|/agent\.[^/]*$|\.ssh(/|$)|/\.gnupg/|/ssh-[^/]*/` +
		`|/com\.apple\.launchd\.[^/]*/listeners$`)

// answer is what the manifest can do about one denial: an entry to add, or the
// reason there is none.
type answer struct {
	field  string
	value  any
	note   string
	broad  bool   // the entry opens far more than the row, as note says
	reason string // set when there is no entry
}

// The entries that open far more than any row behind them.
var (
	answerAppleEvents = answer{field: fieldAppleEvents, value: true, note: noteAppleEvents, broad: true}
	answerTLS         = answer{field: fieldTLS, value: true, note: noteTLS, broad: true}
	answerPty         = answer{field: fieldPty, value: true, note: notePty, broad: true}
)

// mapper holds what an answer depends on besides its own row.
type mapper struct {
	machine Machine
	homes   []string // the forms of the home directory, the one of the log first
	bound   int      // the port the program listens on, or 0 when it has no fixed one
	logged  []string // every path in the log, as shortPath writes it, folded
}

func newMapper(sum Summary, machine Machine) mapper {
	m := mapper{
		machine: machine, homes: homeForms(sum.Home, machine.RealHome), bound: boundPort(sum.Rows),
	}
	for _, r := range sum.Rows {
		if p := m.short(r.Denial); isPath(p) {
			m.logged = append(m.logged, fold(p))
		}
	}
	return m
}

// short is d's target, with a path in the form the sandbox matches.
func (m mapper) short(d Denial) string {
	if d.Src == srcProxy {
		return d.Target
	}
	return shortPath(d.Target, m.homes)
}

// answer maps d to what the manifest can do about it.
func (m mapper) answer(d Denial) answer {
	d.Target = m.short(d)
	switch {
	case d.Src == srcProxy:
		return proxyAnswer(d)
	case d.Op == "pseudo-tty", ptyDevice.MatchString(fold(d.Target)):
		return answerPty
	case strings.HasPrefix(d.Op, "file-read"):
		return m.readAnswer(d.Target)
	case strings.HasPrefix(d.Op, "file-write"):
		return m.writeAnswer(d.Target)
	case d.Op == "mach-lookup":
		return machAnswer(d.Target)
	case d.Op == "appleevent-send", d.Op == "lsopen":
		return answerAppleEvents
	case d.Op == "system-socket":
		return answer{reason: reasonSocket}
	case strings.HasPrefix(d.Op, "network-"):
		return m.networkAnswer(d)
	case strings.HasPrefix(d.Op, "sysctl-"):
		return answer{reason: reasonSysctl}
	}
	return answer{reason: reasonOther}
}

func proxyAnswer(d Denial) answer {
	switch d.Op {
	case opHost:
		if reason := hostReason(d.Target); reason != "" {
			return answer{reason: reason}
		}
		// egress has no form for an IPv6 address; srt's own list does.
		if strings.HasPrefix(d.Target, "[") {
			return answer{field: fieldRawHosts, value: d.Target}
		}
		return answer{field: fieldEgress, value: d.Target}
	case opAddress:
		return addressAnswer(d.Target)
	case opBlocked:
		return answer{reason: reasonBlocked}
	}
	return answer{reason: reasonOther}
}

// addressAnswer is for a name that resolves to an address run refuses. The
// entry is the address, which the log names only by its kind.
func addressAnswer(target string) answer {
	host, loopback := strings.CutSuffix(target, resolvedToLoop)
	switch {
	case loopback && portOf(host) > 0:
		return answer{
			field: fieldEgress,
			value: "127.0.0.1:" + strconv.Itoa(portOf(host)),
			note: "The address behind the name, which needs its own entry. " +
				"Write [::1] under extra.network.allowedDomains if the name has only an IPv6 address.",
		}
	case strings.Contains(target, resolvedToDeny), strings.Contains(target, resolvedToList):
		return answer{reason: reasonPolicyDeny}
	}
	return answer{reason: reasonNoAddress}
}

func (m mapper) readAnswer(target string) answer {
	switch {
	case target != "~" && !strings.HasPrefix(target, "~/"):
		return answer{reason: reasonOutside}
	case hasPattern(target):
		return answer{reason: reasonPattern}
	}
	return m.pathAnswer(fieldReads, target)
}

func (m mapper) writeAnswer(target string) answer {
	switch {
	case hasPattern(target):
		return answer{reason: reasonPattern}
	case srtProtected.MatchString(fold(target)):
		return answer{reason: reasonProtected}
	}
	return m.pathAnswer(fieldWrites, target)
}

// pathAnswer is an entry for a file, or a broad one for a directory. The log
// doesn't say which of the two a target is, and a path that is gone stays a file.
func (m mapper) pathAnswer(field, target string) answer {
	if m.opensTree(target) {
		return answer{field: field, value: target, note: noteTree, broad: true}
	}
	return answer{field: field, value: target}
}

func machAnswer(service string) answer {
	switch {
	case service == trustd:
		return answerTLS
	case slices.Contains(appleEventServices, service):
		return answerAppleEvents
	}
	if reason := serviceReason(service); reason != "" {
		return answer{reason: reason}
	}
	return answer{field: fieldMachLookup, value: service}
}

// networkAnswer is for a connection or listener the kernel saw. A Unix socket
// has a path. Anything else has a port and no address, so an outbound one can
// be on this machine or anywhere.
func (m mapper) networkAnswer(d Denial) answer {
	switch {
	case fold(d.Target) == fold(dnsSocket):
		return answer{
			field: fieldUnixSockets, value: d.Target,
			note: noteSocket + " Here that is name lookups outside srt's proxy. Direct DNS bypasses the egress list: a lookup can reach " +
				"any domain and carry data in the name. A program that uses the proxy doesn't need this.",
		}
	case isPath(d.Target):
		return m.socketAnswer(d.Target)
	case !strings.HasPrefix(d.Target, localPrefix):
		return answer{reason: reasonPortOnly}
	case m.bound > 0:
		return answer{field: fieldListen, value: m.bound, note: "Opens every local port, not only this one."}
	}
	return answer{
		field: fieldLocalBinding, value: true,
		note: "The system picks the port, so there is none to write in listen. Opens every local port.",
	}
}

func (m mapper) socketAnswer(target string) answer {
	switch {
	case hasPattern(target):
		return answer{reason: reasonPattern}
	case holdsHome(target, m.homes), m.opensTree(target):
		return answer{reason: reasonSocketDir}
	case controlSocket.MatchString(fold(target)):
		return answer{field: fieldUnixSockets, value: target, note: noteControl, broad: true}
	}
	return answer{field: fieldUnixSockets, value: target, note: noteSocket}
}

// portOf is the port at the end of a target, or 0 without one.
func portOf(target string) int {
	port, err := strconv.Atoi(target[strings.LastIndex(target, ":")+1:])
	if err != nil {
		return 0
	}
	return port
}
