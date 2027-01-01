package audit

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// patternChars are the characters that make srt or the access package read an
// entry as a pattern: containsGlobChars in srt's sandbox-utils.js, and hasGlob
// in access.
const patternChars = "*?[]{}"

// privateService is the kernel's mark on a service that is not global: (xpc) for
// one inside an app or a framework, (per-pid) for one of a single process. srt's
// profile has only global-name rules (macos-sandbox-utils.js), which match neither.
var privateService = regexp.MustCompile(` \([a-z-]+\)$`)

// srtPort is a port as srt reads it, without a leading zero.
var srtPort = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)

const maxPort = 65535

func hasPattern(name string) bool { return strings.ContainsAny(name, patternChars) }

// hostReason is why target can't be an entry of a host list, or "". It mirrors
// isValidAllowedDomainEntry in srt's domain-pattern.js, but takes no wildcard:
// srt refuses to start with a settings file that holds an entry it rejects.
func hostReason(target string) string {
	if addr, isIPv6 := strings.CutPrefix(target, "["); isIPv6 {
		addr, port, closed := strings.Cut(addr, "]")
		ip, err := netip.ParseAddr(addr)
		if !closed || err != nil || !ip.Is6() || ip.Zone() != "" || !isPortSuffix(port) {
			return reasonHost
		}
		return ""
	}
	if hasPattern(target) {
		return reasonPattern
	}
	host := target
	if i := strings.Index(target, ":"); i >= 0 {
		host = target[:i]
		if !isPortSuffix(target[i:]) {
			return reasonHost
		}
	}
	if host == "localhost" {
		return ""
	}
	if !strings.Contains(host, ".") || strings.Contains(host, "/") ||
		strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return reasonHost
	}
	return ""
}

// isPortSuffix reports whether s is empty or a : and a port srt accepts.
func isPortSuffix(s string) bool {
	if s == "" {
		return true
	}
	digits, ok := strings.CutPrefix(s, ":")
	if !ok || !srtPort.MatchString(digits) {
		return false
	}
	port, err := strconv.Atoi(digits)
	return err == nil && port <= maxPort
}

// serviceReason is why name can't be an entry of allowMachLookup, or "". srt
// takes a * at the end as a prefix match, and rejects one anywhere else
// (allowMachLookup in its sandbox-config.js).
func serviceReason(name string) string {
	switch {
	case name == "":
		return reasonNoService
	case privateService.MatchString(name):
		return reasonPrivate
	case hasPattern(name):
		return reasonPattern
	}
	return ""
}
