package audit

import (
	"path"
	"slices"
	"strings"
)

// dataVolume is a second path to everything under /Users, /private, /opt and
// the other directories macOS keeps on its data volume. The sandbox matches the
// short path only, so an entry has to name that one.
const dataVolume = "/System/Volumes/Data"

// broadDirs hold files of many programs, so an entry for one opens far more
// than any single program needs.
var broadDirs = []string{
	"~/.aws", "~/.cache", "~/.claude", "~/.codex", "~/.config", "~/.docker", "~/.gnupg",
	"~/.kube", "~/.local", "~/.local/bin", "~/.local/share", "~/.local/state", "~/.ssh",
	"~/Applications", "~/Desktop", "~/Documents", "~/Downloads", "~/Library",
	"~/Library/Application Support", "~/Library/Caches", "~/Library/Containers",
	"~/Library/Group Containers", "~/Library/Keychains", "~/Library/LaunchAgents",
	"~/Library/Logs", "~/Library/Mobile Documents", "~/Library/Preferences",
	"~/Movies", "~/Music", "~/Pictures", "~/Public",
	"~/code", "~/dev", "~/go", "~/projects", "~/repos", "~/src", "~/work", "~/workspace",
	"/Library/LaunchAgents", "/Library/LaunchDaemons", "/opt/homebrew", "/private/etc",
	"/private/var", "/usr/local", "/usr/local/bin",
}

// shortPath is target as the sandbox matches it: clean, without the data
// volume's prefix, and with each of homes as ~. What is left keeps the case it
// has in the log. A target that is no path stays as it is.
func shortPath(target string, homes []string) string {
	if !isPath(target) {
		return target
	}
	p := offDataVolume(target)
	for _, home := range homes {
		if rest, ok := cutDir(p, home); ok {
			return "~" + rest
		}
	}
	return p
}

// homeForms are the distinct absolute forms of the home directory to match.
func homeForms(homes ...string) []string {
	var out []string
	for _, home := range homes {
		home = offDataVolume(home)
		if strings.HasPrefix(home, "/") && home != "/" && !slices.Contains(out, home) {
			out = append(out, home)
		}
	}
	return out
}

func offDataVolume(p string) string {
	p = path.Clean(p)
	if rest, ok := cutDir(p, dataVolume); ok {
		return path.Join("/", rest)
	}
	return p
}

// multiFold spells out the letters that fold to several ASCII ones.
var multiFold = strings.NewReplacer(
	"\u00df", "ss", "\u1e9e", "ss", "\ufb00", "ff", "\ufb01", "fi", "\ufb02", "fl",
	"\ufb03", "ffi", "\ufb04", "ffl", "\ufb05", "st", "\ufb06", "st",
)

// fold is p in the one form that all its spellings share for the macOS sandbox,
// which ignores case as Unicode's full case folding does: an entry for
// .con\ufb01g/SRT, with the one-letter fi, opens .config/srt. Going through
// upper case also catches letters such as the long s.
func fold(p string) string {
	return strings.ToLower(strings.ToUpper(multiFold.Replace(p)))
}

// cutDir is what follows dir in p, and whether p is dir or lies inside it. It
// compares whole path elements, because two spellings can differ in length.
func cutDir(p, dir string) (rest string, ok bool) {
	end, depth := len(p), strings.Count(dir, "/")
	for i, r := range p {
		if r != '/' {
			continue
		}
		if depth == 0 {
			end = i
			break
		}
		depth--
	}
	return p[end:], fold(p[:end]) == fold(dir)
}

func isPath(target string) bool {
	return target == "~" || strings.HasPrefix(target, "~/") || strings.HasPrefix(target, "/")
}

// holdsHome reports whether p is home or a directory above it.
func holdsHome(p string, homes []string) bool {
	return p == "~" || p == "/" || slices.ContainsFunc(homes, func(home string) bool {
		_, ok := cutDir(home, p)
		return ok
	})
}

// isBroadDir reports whether p is known to hold the files of many programs.
// Every directory at the top of the disk counts.
func isBroadDir(p string) bool {
	return path.Dir(p) == "/" ||
		slices.ContainsFunc(broadDirs, func(dir string) bool { return fold(dir) == fold(p) })
}

// opensTree reports whether p is a directory an entry would open with all that
// is in it: a well-known one, one that holds another path of the log, or one
// that is a directory on disk.
func (m mapper) opensTree(p string) bool {
	inside := fold(p) + "/"
	return isBroadDir(p) || m.isDir(p) ||
		slices.ContainsFunc(m.logged, func(q string) bool { return strings.HasPrefix(q, inside) })
}

// isDir asks the machine about p, with ~ written out.
func (m mapper) isDir(p string) bool {
	if m.machine.IsDir == nil {
		return false
	}
	if rest, ok := strings.CutPrefix(p, "~"); ok {
		if len(m.homes) == 0 {
			return false
		}
		p = m.homes[0] + rest
	}
	return m.machine.IsDir(p)
}
