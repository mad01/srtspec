package audit

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mad01/moon-kit/access"
)

// observedHome is the home directory testdata/observed.jsonl was captured
// under: two runs of srtspec observe on macOS with srt 0.0.83.
const observedHome = "/private/tmp/srtspec-suggest/home"

func observed(t *testing.T) Summary {
	t.Helper()
	sum, err := Read("testdata/observed.jsonl", observedHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Rows) == 0 || sum.Skipped != 0 {
		t.Fatalf("fixture has %d rows and %d unreadable lines", len(sum.Rows), sum.Skipped)
	}
	return sum
}

// testHome is the home directory of the rows the tests make up.
const testHome = "/Users/me"

func suggest(rows ...Row) Suggestions { return suggestOn(Machine{}, rows...) }

func suggestOn(machine Machine, rows ...Row) Suggestions {
	return Suggest(Summary{Home: testHome, Rows: rows}, machine)
}

func text(t *testing.T, s Suggestions) string {
	t.Helper()
	var out bytes.Buffer
	if err := WriteSuggestions(&out, s); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestSuggestEntry(t *testing.T) {
	for _, tc := range []struct {
		name  string
		row   Row
		field string
		value any
	}{
		{"read", row(1, "kernel", "cat", "file-read-data", "~/a.md"), "reads", "~/a.md"},
		{"read of metadata", row(1, "kernel", "cat", "file-read-metadata", "~/a.md"), "reads", "~/a.md"},
		{"read of an attribute", row(1, "kernel", "xattr", "file-read-xattr", "~/a.md"), "reads", "~/a.md"},
		{"new file", row(1, "kernel", "sh", "file-write-create", "~/out/a b"), "writes", "~/out/a b"},
		{"write outside home", row(1, "kernel", "sh", "file-write-data", "/opt/x/log"), "writes", "/opt/x/log"},
		{"touch", row(1, "kernel", "touch", "file-write*", "~/out/a"), "writes", "~/out/a"},
		{"host", row(1, "proxy", "", "network-host", "a.example.com:443"), "egress", "a.example.com:443"},
		{"IPv4 host", row(1, "proxy", "", "network-host", "1.1.1.1:80"), "egress", "1.1.1.1:80"},
		{
			"IPv6 host", row(1, "proxy", "", "network-host", "[2001:db8::1]:443"),
			"extra.network.allowedDomains", "[2001:db8::1]:443",
		},
		{
			"name for loopback",
			row(1, "proxy", "", "network-address", "localtest.me:8080 (resolved to a loopback address)"),
			"egress", "127.0.0.1:8080",
		},
		{
			"service", row(1, "kernel", "curl", "mach-lookup", "com.apple.diagnosticd"),
			"extra.network.allowMachLookup", "com.apple.diagnosticd",
		},
		{
			"unix socket", row(1, "kernel", "ssh", "network-outbound", "~/run/app.sock"),
			"extra.network.allowUnixSockets", "~/run/app.sock",
		},
		{
			"unix socket listener", row(1, "kernel", "app", "network-bind", "/x/app.sock"),
			"extra.network.allowUnixSockets", "/x/app.sock",
		},
		{"fixed port", row(1, "kernel", "nc", "network-bind", "local:*:8080"), "listen", 8080},
		{
			"port the system picks", row(1, "kernel", "nc", "network-bind", "local:*:0"),
			"extra.network.allowLocalBinding", true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := suggest(tc.row)
			if len(got.Add) != 1 || len(got.NoField) != 0 || len(got.Refused) != 0 {
				t.Fatalf("got %+v, want one suggestion", got)
			}
			if s := got.Add[0]; s.Field != tc.field || s.Value != tc.value || s.Launch || s.Broad ||
				!slices.Equal(s.Evidence, []Row{tc.row}) {
				t.Errorf("got %+v, want %s %v with its row", s, tc.field, tc.value)
			}
			renders(t, got)
		})
	}
}

func TestSuggestNoField(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  Row
		want string
	}{
		{"sysctl", row(1, "kernel", "cat", "sysctl-read", "kern.iossupportversion"), reasonSysctl},
		{"iokit", row(1, "kernel", "app", "iokit-open", "AGXDeviceUserClient"), reasonOther},
		{"signal", row(1, "kernel", "sh", "signal", "x"), reasonOther},
		{"process", row(1, "kernel", "ps", "process-info-pidinfo", "x"), reasonOther},
		{"ioctl", row(1, "kernel", "app", "file-ioctl", "path:/dev/disk0 ioctl-command:x"), reasonOther},
		{"port without a host", row(1, "kernel", "nc", "network-outbound", "remote:*:443"), reasonPortOnly},
		{"connection without a target", row(1, "kernel", "nc", "network-outbound", ""), reasonPortOnly},
		{
			"connection observe blocked",
			row(1, "proxy", "", "network-blocked", "a.example.com:80 (resolved to a loopback address)"),
			reasonBlocked,
		},
		{
			"address of unknown value",
			row(1, "proxy", "", "network-address", "a.example.com:80 (resolved to a link-local address)"),
			reasonNoAddress,
		},
		{
			"address on deniedDomains",
			row(1, "proxy", "", "network-address", "a.example.com:80 (resolved to a deny-listed address)"),
			reasonPolicyDeny,
		},
		{
			"address on deniedResolvedAddresses",
			row(1, "proxy", "", "network-address", "a.example.com:80 (resolved to a listed address)"),
			reasonPolicyDeny,
		},
		{"read outside home", row(1, "kernel", "cat", "file-read-data", "/x/sealed"), reasonOutside},
		{"read of a glob name", row(1, "kernel", "cat", "file-read-data", "~/app/[id]/page"), reasonPattern},
		{"write of a glob name", row(1, "kernel", "sh", "file-write-create", "~/app/a*"), reasonPattern},
		{"pattern in a service", row(1, "kernel", "app", "mach-lookup", "*"), reasonPattern},
		{"prefix of a service", row(1, "kernel", "app", "mach-lookup", "com.apple.*"), reasonPattern},
		{"star inside a service", row(1, "kernel", "app", "mach-lookup", "a*b"), reasonPattern},
		{"service without a name", row(1, "kernel", "app", "mach-lookup", ""), reasonNoService},
		{
			"XPC service",
			row(1, "kernel", "osascript", "mach-lookup", "com.apple.hiservices-xpcservice (xpc)"), reasonPrivate,
		},
		{
			"service of one process",
			row(1, "kernel", "app", "mach-lookup", "com.apple.axserver (per-pid)"), reasonPrivate,
		},
		{"every host", row(1, "proxy", "", "network-host", "*:443"), reasonPattern},
		{"wildcard host", row(1, "proxy", "", "network-host", "*.example.com:443"), reasonPattern},
		{"wildcard top-level host", row(1, "proxy", "", "network-host", "*.com:443"), reasonPattern},
		{"host of one label", row(1, "proxy", "", "network-host", "intranet:8080"), reasonHost},
		{"host with a last dot", row(1, "proxy", "", "network-host", "a.example.com.:443"), reasonHost},
		{"host with port 0", row(1, "proxy", "", "network-host", "a.example.com:0"), reasonHost},
		{"host with a zero before the port", row(1, "proxy", "", "network-host", "a.example.com:0443"), reasonHost},
		{"host with too high a port", row(1, "proxy", "", "network-host", "[::1]:65536"), reasonHost},
		{"IPv6 host without brackets", row(1, "proxy", "", "network-host", "2001:db8::1:443"), reasonHost},
		{"junk in brackets", row(1, "proxy", "", "network-host", "[a*]:443"), reasonHost},
		{"socket at the root", row(1, "kernel", "app", "network-outbound", "/"), reasonSocketDir},
		{"socket at home", row(1, "kernel", "app", "network-outbound", "~"), reasonSocketDir},
		{"socket at home with a slash", row(1, "kernel", "app", "network-outbound", "~/"), reasonSocketDir},
		{"socket above home", row(1, "kernel", "app", "network-bind", "/System/Volumes/Data/Users"), reasonSocketDir},
		{"socket in a broad directory", row(1, "kernel", "app", "network-outbound", "/private/var"), reasonSocketDir},
		{"socket of a pattern", row(1, "kernel", "app", "network-outbound", "~/run/*.sock"), reasonPattern},
		{"new socket", row(1, "kernel", "route", "system-socket", ""), reasonSocket},
		{"write of a name srt reads as a pattern", row(1, "kernel", "sh", "file-write-create", "~/a]b"), reasonPattern},
		{"shell config", row(1, "kernel", "sh", "file-write-create", "~/.zshrc"), reasonProtected},
		{"shell config in another case", row(1, "kernel", "sh", "file-write-create", "~/.ZSHRC"), reasonProtected},
		{"git hook", row(1, "kernel", "sh", "file-write-create", "~/src/.git/hooks/pre-push"), reasonProtected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := suggest(tc.row)
			if len(got.NoField) != 1 || len(got.Add) != 0 || len(got.Refused) != 0 {
				t.Fatalf("got %+v, want one row without a field", got)
			}
			if u := got.NoField[0]; u.Reason != tc.want || u.Row != tc.row {
				t.Errorf("got %+v, want reason %q", u, tc.want)
			}
		})
	}
}

func TestSuggestReportsStreamLost(t *testing.T) {
	got := Suggest(Summary{StreamLost: 2}, Machine{})
	if len(got.NoField) != 1 || got.NoField[0].Op != "stream-lost" || got.NoField[0].Count != 2 {
		t.Errorf("got %+v, want stream-lost counted twice", got.NoField)
	}
}

func TestSuggestRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  Row
		want string
	}{
		{
			"write into the settings",
			row(1, "kernel", "sh", "file-write-create", "~/.config/srt/x.json"), "reaches ~/.config/srt",
		},
		{
			"write into the sources cache",
			row(1, "kernel", "sh", "file-write-create", "~/.config/ralph/sources/a/b"),
			"reaches ~/.config/ralph/sources",
		},
		{
			"write into the settings in another case",
			row(1, "kernel", "sh", "file-write-create", "~/.config/SRT"),
			`writes "~/.config/SRT" reaches ~/.config/srt`,
		},
		{
			"write into the sources cache in another case",
			row(1, "kernel", "sh", "file-write-create", "~/.config/ralph/SOURCES"),
			`writes "~/.config/ralph/SOURCES" reaches ~/.config/ralph/sources`,
		},
		{
			"write into the settings with a ligature",
			row(1, "kernel", "sh", "file-write-create", "~/.con\ufb01g/srt/a"), "reaches ~/.config/srt",
		},
		{
			"write into the settings with a long s",
			row(1, "kernel", "sh", "file-write-create", "~/.config/\u017frt/a"), "reaches ~/.config/srt",
		},
		{
			"read of home in another case",
			row(1, "kernel", "ls", "file-read-data", "/users/ME"), "would lift the ~ read deny",
		},
		{
			"write of every home in another case",
			row(1, "kernel", "mkdir", "file-write-create", "/USERS"), "holds your home directory",
		},
		{
			"write into the settings by their other path in another case",
			row(1, "kernel", "sh", "file-write-create", "/system/volumes/DATA/users/me/.Config/srt/a"),
			"reaches ~/.config/srt",
		},
		{"write of a parent", row(1, "kernel", "mkdir", "file-write-create", "~/.config"), "reaches ~/.config"},
		{"read of home", row(1, "kernel", "ls", "file-read-data", "~"), "would lift the ~ read deny"},
		{"write of home", row(1, "kernel", "touch", "file-write-times", "~"), "would lift the ~ read deny"},
		{
			"write of every home", row(1, "kernel", "mkdir", "file-write-create", "/Users"),
			"holds your home directory",
		},
		{
			"write of every home by its other path",
			row(1, "kernel", "mkdir", "file-write-create", "/System/Volumes/Data/Users"),
			"holds your home directory",
		},
		{
			"write of the disk by its other path",
			row(1, "kernel", "touch", "file-write-times", "/System/Volumes/Data"), "would lift the ~ read deny",
		},
		{
			"write into the settings by their other path",
			row(1, "kernel", "sh", "file-write-create", "/System/Volumes/Data/Users/me/.config/srt/a.json"),
			"reaches ~/.config/srt",
		},
		{
			"write into the settings through a parent",
			row(1, "kernel", "sh", "file-write-create", "~/x/../.config/srt/a.json"), "reaches ~/.config/srt",
		},
		{
			"read of home by its other path",
			row(1, "kernel", "ls", "file-read-data", "/System/Volumes/Data/Users/me"), "would lift the ~ read deny",
		},
		{"odd host", row(1, "proxy", "", "network-host", "_srv.example.com:443"), "want host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := suggest(tc.row)
			if len(got.Refused) != 1 || len(got.Add) != 0 || len(got.NoField) != 0 {
				t.Fatalf("got %+v, want one refusal", got)
			}
			if r := got.Refused[0]; !strings.Contains(r.Rule, tc.want) || !slices.Equal(r.Evidence, []Row{tc.row}) {
				t.Errorf("got %+v, want a rule with %q", r, tc.want)
			}
			out := text(t, got)
			if !strings.Contains(out, "# Nothing to add.") || !strings.Contains(out, tc.want) {
				t.Errorf("text lacks the rule:\n%s", out)
			}
		})
	}
}

// uncommented is the broad block of out as the manifest a person would make of
// it: the entry lines without their marks.
func uncommented(t *testing.T, out string) string {
	t.Helper()
	var manifest strings.Builder
	for line := range strings.Lines(out) {
		if entry, ok := strings.CutPrefix(line, "#   "); ok {
			manifest.WriteString(entry)
		}
	}
	return manifest.String()
}

// A broad entry is never live YAML. Its comment says what it opens, and still
// holds an entry that a person can copy.
func TestSuggestBroad(t *testing.T) {
	read := func(path string) Row { return row(1, "kernel", "ls", "file-read-data", path) }
	for _, tc := range []struct {
		name  string
		row   Row
		entry string
		note  string
	}{
		{
			"trust service", row(1, "kernel", "gh", "mach-lookup", "com.apple.trustd.agent"),
			"tls: true", "potential data exfiltration",
		},
		{
			"apple events service", row(1, "kernel", "osascript", "mach-lookup", "com.apple.coreservices.appleevents"),
			"extra: {allowAppleEvents: true}", "removes code-execution isolation",
		},
		{
			"core services", row(1, "kernel", "open", "mach-lookup", "com.apple.CoreServices.coreservicesd"),
			"extra: {allowAppleEvents: true}", "removes code-execution isolation",
		},
		{
			"quarantine resolver",
			row(1, "kernel", "open", "mach-lookup", "com.apple.coreservices.quarantine-resolver"),
			"extra: {allowAppleEvents: true}", "removes code-execution isolation",
		},
		{
			"apple event", row(1, "kernel", "osascript", "appleevent-send", "x"),
			"extra: {allowAppleEvents: true}", "removes code-execution isolation",
		},
		{
			"open", row(1, "kernel", "open", "lsopen", ""),
			"extra: {allowAppleEvents: true}", "removes code-execution isolation",
		},
		{"pty", row(1, "kernel", "python3", "pseudo-tty", ""), "extra: {allowPty: true}", "/dev/ttys device"},
		{
			"pty ioctl", row(1, "kernel", "python3", "file-ioctl", `path:/dev/ptmx ioctl-command:(_IO "t" 84)`),
			"extra: {allowPty: true}", "/dev/ttys device",
		},
		{
			"pty write", row(1, "kernel", "python3", "file-write-data", "/dev/ttys002"),
			"extra: {allowPty: true}", "/dev/ttys device",
		},
		{"config directory", read("~/.config"), `reads: ["~/.config"]`, "opens everything below it"},
		{"config directory in another case", read("~/.Config"), `reads: ["~/.Config"]`, "opens everything below it"},
		{"state directory", read("~/.local"), `reads: ["~/.local"]`, "opens everything below it"},
		{"code directory", read("~/code"), `reads: ["~/code"]`, "opens everything below it"},
		{
			"code directory by its other path", read("/System/Volumes/Data/Users/me/code"),
			`reads: ["~/code"]`, "opens everything below it",
		},
		{
			"new top directory", row(1, "kernel", "mkdir", "file-write-create", "/opt"),
			`writes: ["/opt"]`, "opens everything below it",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := suggest(tc.row)
			if len(got.Add) != 1 || !got.Add[0].Broad || !slices.Equal(got.Add[0].Evidence, []Row{tc.row}) {
				t.Fatalf("got %+v, want one broad suggestion", got)
			}
			if !strings.Contains(got.Add[0].Note, tc.note) {
				t.Errorf("note %q lacks %q", got.Add[0].Note, tc.note)
			}
			out := text(t, got)
			for line := range strings.Lines(out) {
				if line != "\n" && !strings.HasPrefix(line, "#") {
					t.Errorf("live line %q in:\n%s", line, out)
				}
			}
			entry := uncommented(t, out)
			if entry != tc.entry+"\n" {
				t.Errorf("commented entry %q, want %q", entry, tc.entry)
			}
			if _, err := access.Parse([]byte("sandbox: srt\n" + entry)); err != nil {
				t.Errorf("the entry is no manifest: %v", err)
			}
		})
	}
}

// A directory that holds another logged path is broad, whichever list that path
// ends up in, and the entries below it stay live.
func TestSuggestListing(t *testing.T) {
	got := suggest(
		row(2, "kernel", "ls", "file-read-data", "~/notes"),
		row(1, "kernel", "cat", "file-read-data", "~/notes/a.md"),
		row(1, "kernel", "cat", "file-read-data", "~/notes-old"),
		row(1, "kernel", "ls", "file-read-data", "~/app"),
		row(1, "kernel", "cat", "file-read-data", "~/app/[id].md"),
	)
	broad := map[any]bool{}
	for _, s := range got.Add {
		broad[s.Value] = s.Broad
	}
	want := map[any]bool{"~/notes": true, "~/notes/a.md": false, "~/notes-old": false, "~/app": true}
	if !maps.Equal(broad, want) {
		t.Errorf("broad %v, want %v", broad, want)
	}
	reads := renders(t, got)["filesystem"].(map[string]any)["allowRead"].([]any)
	if !slices.Equal(reads, []any{"~/notes-old", "~/notes/a.md"}) {
		t.Errorf("allowRead = %v, want the two files only", reads)
	}
}

// The kernel logs real paths, so with a symlink as HOME no row starts with it.
func TestSuggestRealHome(t *testing.T) {
	machine := Machine{RealHome: "/Volumes/Disk/me"}
	for _, tc := range []struct{ name, op, target, refused, value string }{
		{"settings", "file-write-create", "/Volumes/Disk/me/.config/srt/a.json", "reaches ~/.config/srt", ""},
		{"home", "file-write-times", "/Volumes/Disk/me", "would lift the ~ read deny", ""},
		{"above home", "file-write-times", "/Volumes/Disk", "holds your home directory", ""},
		{"above home as HOME has it", "file-write-times", "/Users", "holds your home directory", ""},
		{"file", "file-read-data", "/volumes/disk/me/a.md", "", "~/a.md"},
		{"other directory", "file-write-create", "/Volumes/Disk/me2/a", "", "/Volumes/Disk/me2/a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := suggestOn(machine, row(1, "kernel", "app", tc.op, tc.target))
			if tc.refused != "" {
				if len(got.Refused) != 1 || !strings.Contains(got.Refused[0].Rule, tc.refused) {
					t.Errorf("got %+v, want a refusal with %q", got, tc.refused)
				}
				return
			}
			if len(got.Add) != 1 || got.Add[0].Value != tc.value {
				t.Errorf("got %+v, want %s", got, tc.value)
			}
		})
	}
}

// One listing of a directory no name list knows is broad when the disk says it
// is a directory.
func TestSuggestDirectoryOnDisk(t *testing.T) {
	dirs := []string{"/Users/me/Library/Safari", "/opt/homebrew/bin", "/Volumes/Disk", "/x/run"}
	machine := Machine{IsDir: func(path string) bool { return slices.Contains(dirs, path) }}
	got := suggestOn(
		machine,
		row(1, "kernel", "ls", "file-read-data", "~/Library/Safari"),
		row(1, "kernel", "cat", "file-read-data", "~/a.md"),
		row(1, "kernel", "sh", "file-write-create", "/opt/homebrew/bin"),
		row(1, "kernel", "sh", "file-write-create", "/Volumes/Disk"),
		row(1, "kernel", "sh", "file-write-create", "/x/gone"),
		row(1, "kernel", "app", "network-outbound", "/x/run"),
	)
	broad := map[any]bool{}
	for _, s := range got.Add {
		broad[s.Value] = s.Broad
		if s.Broad && !strings.Contains(s.Note, "can be a listing") {
			t.Errorf("%v has note %q", s.Value, s.Note)
		}
	}
	want := map[any]bool{
		"~/Library/Safari": true, "~/a.md": false,
		"/opt/homebrew/bin": true, "/Volumes/Disk": true, "/x/gone": false,
	}
	if !maps.Equal(broad, want) {
		t.Errorf("broad %v, want %v", broad, want)
	}
	if len(got.NoField) != 1 || got.NoField[0].Reason != reasonSocketDir {
		t.Errorf("no field %+v, want the socket directory", got.NoField)
	}
	renders(t, got)
}

func TestSuggestSockets(t *testing.T) {
	for _, tc := range []struct {
		target string
		broad  bool
	}{
		{"/private/var/run/docker.sock", true},
		{"/private/var/run/Docker.sock", true},
		{"~/.docker/run/docker.sock", true},
		{"/private/run/containerd/containerd.sock", true},
		{"/private/var/folders/x/T/podman/podman-machine-default-api.sock", true},
		{"/private/tmp/com.apple.launchd.aB3/Listeners", true},
		{"/private/tmp/ssh-aB3/agent.123", true},
		{"~/.ssh/agent/s.aB3.agent.cD4", true},
		{"~/run/agent.sock", true},
		{"~/.gnupg/S.gpg-agent", true},
		{"/private/tmp/x/S.gpg-agent.ssh", true},
		{"/private/tmp/app.sock", false},
		{"/private/var/run/mDNSResponder", false},
	} {
		t.Run(tc.target, func(t *testing.T) {
			got := suggest(row(1, "kernel", "app", "network-outbound", tc.target))
			if len(got.Add) != 1 || got.Add[0].Value != tc.target || got.Add[0].Broad != tc.broad ||
				!strings.Contains(got.Add[0].Note, "whatever the daemon behind it allows") {
				t.Fatalf("got %+v, want one entry with broad %v and the socket note", got, tc.broad)
			}
			network := renders(t, got)["network"].(map[string]any)
			sockets, _ := network["allowUnixSockets"].([]any)
			if live := slices.Contains(sockets, any(tc.target)); live == tc.broad {
				t.Errorf("live %v, want %v:\n%s", live, !tc.broad, text(t, got))
			}
		})
	}
}

func TestSuggestDirectDNSNamesEgress(t *testing.T) {
	got := suggest(row(1, "kernel", "dig", "network-outbound", "/private/var/run/mDNSResponder"))
	if len(got.Add) != 1 || !strings.Contains(got.Add[0].Note, "bypasses the egress list") {
		t.Errorf("got %+v, want a note that DNS bypasses the egress list", got.Add)
	}
}

// Without a row from env, bash as the program looks like bash in the launch.
// What the launch never does still counts as the program's, and so does all
// that follows it.
func TestSuggestShellProgramWithoutEnvRow(t *testing.T) {
	for _, tc := range []struct{ op, target string }{
		{"file-write-create", "~/state/db"},
		{"file-read-data", "~/state/db"},
		{"network-outbound", "~/state/app.sock"},
		{"mach-lookup", "com.apple.pasteboard.1"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			event := func(op, target string) string {
				return `{"src":"kernel","pid":20,"proc":"bash","op":"` + op + `","target":"` +
					strings.Replace(target, "~", "/h/me", 1) + `"}`
			}
			got := Suggest(read(t,
				`{"src":"observe","pid":7,"op":"start","target":"/bin/bash"}`,
				event("sysctl-read", "kern.iossupportversion"),
				event("mach-lookup", "com.apple.diagnosticd"),
				event("file-read-metadata", "~/.local/tools/a"),
				event(tc.op, tc.target),
				event("file-read-metadata", "~/notes"),
			), Machine{})
			launch := map[any]bool{}
			for _, s := range got.Add {
				launch[s.Value] = s.Launch
			}
			want := map[any]bool{
				"com.apple.diagnosticd": true, "~/.local/tools/a": true, tc.target: false, "~/notes": false,
			}
			if !maps.Equal(launch, want) {
				t.Errorf("launch %v, want %v", launch, want)
			}
		})
	}
}

// Several rows for one path are one entry, and the port in listen is a fixed
// one even when the system also picked some.
func TestSuggestJoinsEvidence(t *testing.T) {
	got := suggest(
		row(3, "kernel", "app", "network-inbound", "local:*:50111"),
		row(2, "kernel", "app", "network-bind", "local:*:0"),
		row(2, "kernel", "cat", "file-read-data", "~/a.md"),
		row(1, "kernel", "app", "network-bind", "local:*:8080"),
		row(1, "kernel", "stat", "file-read-metadata", "~/a.md"),
	)
	if len(got.Add) != 2 || got.Add[0].Value != 8080 || len(got.Add[0].Evidence) != 3 ||
		got.Add[1].Value != "~/a.md" || len(got.Add[1].Evidence) != 2 {
		t.Errorf("got %+v, want listen 8080 from 3 rows and one read from 2", got.Add)
	}
	if out := text(t, got); !strings.Contains(out, "# 2x cat file-read-data, 1x stat file-read-metadata\n") {
		t.Errorf("evidence is not above the entry:\n%s", out)
	}
}

func TestSuggestNamesSharedDirectory(t *testing.T) {
	read := func(path string) Row { return row(1, "kernel", "cat", "file-read-data", path) }
	for _, tc := range []struct {
		name string
		rows []Row
		want *Wider // on the first suggestion; no other may have one
	}{
		{"directory of another user", []Row{
			row(1, "kernel", "sh", "file-write-create", "/Users/a/x"),
			row(1, "kernel", "sh", "file-write-create", "/Users/a/y"),
		}, &Wider{Path: "/Users/a", Count: 2}},
		{"parent of every home", []Row{
			row(1, "kernel", "sh", "file-write-create", "/Users/a"),
			row(1, "kernel", "sh", "file-write-create", "/Users/b"),
		}, nil},
		{"well-known directory", []Row{read("~/.local/share/a"), read("~/.local/share/b")}, nil},
		{"two files", []Row{read("~/n/b"), read("~/n/a")}, &Wider{Path: "~/n", Count: 2}},
		{"one file", []Row{read("~/n/a"), read("~/m/a")}, nil},
		{"home itself", []Row{read("~/a"), read("~/b")}, nil},
		{"directory suggested already", []Row{read("~/n"), read("~/n/a"), read("~/n/b")}, nil},
		{
			"read and write",
			[]Row{read("~/n/a"), row(1, "kernel", "sh", "file-write-create", "~/n/b")},
			nil,
		},
		{"parent the rules refuse", []Row{
			row(1, "kernel", "sh", "file-write-create", "~/.config/a"),
			row(1, "kernel", "sh", "file-write-create", "~/.config/b"),
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := suggest(tc.rows...)
			if len(got.Add) != len(tc.rows) {
				t.Fatalf("got %d entries for %d paths", len(got.Add), len(tc.rows))
			}
			for i, s := range got.Add {
				want := tc.want
				if i > 0 {
					want = nil
				}
				if (s.Wider == nil) != (want == nil) || want != nil && *s.Wider != *want {
					t.Errorf("entry %v has wider %+v, want %+v", s.Value, s.Wider, want)
				}
			}
			if tc.want != nil && !strings.Contains(text(t, got), "# "+tc.want.Path+" holds 2 of these entries.") {
				t.Errorf("text doesn't name the directory:\n%s", text(t, got))
			}
		})
	}
}

// The launch is one process that runs bash, then env, then the program. The
// program is a shell here too, so only the process and the order tell them
// apart.
func TestSuggestSetsLaunchApart(t *testing.T) {
	const start = `{"src":"observe","pid":7,"op":"start","target":"/bin/sh"}`
	event := func(pid, proc, op, target string) string {
		return `{"src":"kernel","pid":` + pid + `,"proc":"` + proc + `","op":"` + op + `","target":"` + target + `"}`
	}
	sum := read(t,
		start,
		event("20", "bash", "file-read-metadata", "/h/me/.local/tools/a"),
		event("20", "bash", "file-read-metadata", "/h/me/.local/tools/b"),
		event("20", "env", "sysctl-read", "kern.iossupportversion"),
		event("20", "sh", "sysctl-read", "kern.iossupportversion"),
		event("20", "bash", "file-read-metadata", "/h/me/.local/tools/a"),
		event("20", "bash", "file-read-metadata", "/h/me/notes"),
		event("21", "bash", "file-write-create", "/h/me/out"),
		event("20", "env", "sysctl-read", "hw.ncpu"),
		start,
		event("30", "bash", "file-read-metadata", "/h/me/.local/tools/b"),
		event("30", "env", "sysctl-read", "kern.iossupportversion"),
		event("30", "cat", "file-read-data", "/h/me/.local/tools/b"),
	)
	got := Suggest(sum, Machine{})
	var order []string
	for _, s := range got.Add {
		name := s.Field + " " + s.Value.(string)
		if s.Launch {
			name += " launch"
		}
		order = append(order, name)
	}
	// cat reads tools/b, so that one is the program's as well.
	want := []string{"reads ~/notes", "reads ~/.local/tools/b", "writes ~/out", "reads ~/.local/tools/a launch"}
	if !slices.Equal(order, want) {
		t.Errorf("suggestions %q, want %q", order, want)
	}
	last := got.NoField[len(got.NoField)-1]
	if len(got.NoField) != 3 || !last.Launch || last.Proc != "env" || last.Count != 2 {
		t.Errorf("rows without a field %+v, want the launch's env row last", got.NoField)
	}
	out := text(t, got)
	for _, want := range []string{
		"#   reads ~/.local/tools/a\n#     2x bash file-read-metadata (1 from the launch)\n",
		"2x env sysctl-read kern.iossupportversion (from the launch)\n",
		"  # 2x bash file-read-metadata (from the launch), 1x cat file-read-data\n  - ~/.local/tools/b\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
}

// renders fails unless the YAML printed for s is a manifest that access
// decodes strictly and renders, and returns the settings.
func renders(t *testing.T, s Suggestions) map[string]any {
	t.Helper()
	m, err := access.Parse([]byte("sandbox: srt\n" + text(t, s)))
	if err != nil {
		t.Fatalf("%v\n%s", err, text(t, s))
	}
	data, err := access.Render(m)
	if err != nil {
		t.Fatalf("%v\n%s", err, text(t, s))
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	return settings
}

// Everything suggested for a real log reaches the settings srt reads.
func TestSuggestObservedLogRenders(t *testing.T) {
	got := Suggest(observed(t), Machine{})
	settings := renders(t, got)
	network := settings["network"].(map[string]any)
	files := settings["filesystem"].(map[string]any)
	for _, tc := range []struct {
		name string
		list any
		want string
	}{
		{"allowRead", files["allowRead"], "~/notes/a.md"},
		{"allowWrite", files["allowWrite"], "~/out/b c.txt"},
		{"allowedDomains", network["allowedDomains"], "example.com:443"},
		{"allowedDomains", network["allowedDomains"], "127.0.0.1:18099"},
		{"allowMachLookup", network["allowMachLookup"], "com.apple.diagnosticd"},
		{"allowUnixSockets", network["allowUnixSockets"], "~/out/app.sock"},
	} {
		if items, _ := tc.list.([]any); !slices.Contains(items, any(tc.want)) {
			t.Errorf("%s = %v, want %s in it", tc.name, tc.list, tc.want)
		}
	}
	if network["allowLocalBinding"] != true {
		t.Errorf("allowLocalBinding is not on: %v", settings)
	}
	if settings["allowPty"] != nil || slices.Contains(files["allowRead"].([]any), any("~/notes")) {
		t.Errorf("a broad entry is on: %v", settings)
	}
	if out := text(t, got); !strings.Contains(out, "#   extra: {allowPty: true}\n") ||
		!strings.Contains(out, "#   reads: [\"~/notes\"]\n") {
		t.Errorf("text lacks the broad entries:\n%s", out)
	}
	if len(got.Refused) != 2 {
		t.Errorf("refused %+v, want the write into ~/.config/srt and the read of ~", got.Refused)
	}
}

// Each row of the log ends up in one list, and none is dropped.
func TestSuggestKeepsEveryRow(t *testing.T) {
	sum := observed(t)
	got := Suggest(sum, Machine{})
	seen := map[Row]int{}
	for _, s := range got.Add {
		for _, r := range s.Evidence {
			seen[r]++
		}
	}
	for _, u := range got.NoField {
		seen[u.Row]++
	}
	for _, r := range got.Refused {
		for _, e := range r.Evidence {
			seen[e]++
		}
	}
	for _, r := range sum.Rows {
		if seen[r] != 1 {
			t.Errorf("row %+v is in %d places, want 1", r, seen[r])
		}
	}
}

// The observed process picks its file names, so a name must not reach the
// terminal as a control sequence or end a comment and add an entry.
func TestSuggestEscapesNames(t *testing.T) {
	got := suggest(
		row(1, "kernel", "a\nreads: [~/x]", "file-write-create", "~/out/\x1b[2J\ntls: true"),
		row(1, "kernel", "sh", "file-write-create", "~/out/a\ntls: true"),
		row(1, "kernel", "sh", "file-write-create", "~/.config/srt/a\ntls: true"),
		row(1, "kernel", "ls", "file-read-data", "~/dir\ntls: true"),
		row(1, "kernel", "ls", "file-read-data", "~/dir\ntls: true/a"),
	)
	out := text(t, got)
	if strings.Contains(out, "\x1b") {
		t.Errorf("text holds a control character:\n%q", out)
	}
	settings := renders(t, got)
	if _, ok := settings["enableWeakerNetworkIsolation"]; ok {
		t.Errorf("a file name turned tls on:\n%s", out)
	}
	allow := settings["filesystem"].(map[string]any)["allowWrite"].([]any)
	if !slices.Contains(allow, any("~/out/a\ntls: true")) {
		t.Errorf("allowWrite = %q, want the exact name", allow)
	}
}

func TestWriteSuggestionsHeader(t *testing.T) {
	const note = "file-read-metadata row can stand for"
	data := suggest(row(1, "kernel", "cat", "file-read-data", "~/a"))
	if out := text(t, data); strings.Contains(out, note) {
		t.Errorf("text warns about metadata without such a row:\n%s", out)
	}
	metadata := suggest(
		row(1, "kernel", "cat", "file-read-metadata", "~/a"),
		row(1, "kernel", "cat", "file-read-metadata", "~/b"),
	)
	if out := text(t, metadata); strings.Count(out, note) != 1 {
		t.Errorf("text doesn't warn about metadata once:\n%s", out)
	}
	host := suggest(row(1, "proxy", "", "network-host", "a.example.com:443"))
	if out := text(t, host); !strings.Contains(out, access.EgressAtLaunch) {
		t.Errorf("text doesn't say where a per-machine host goes:\n%s", out)
	}
}

func TestWriteSuggestionsJSON(t *testing.T) {
	var out bytes.Buffer
	err := WriteSuggestionsJSON(&out, suggest(
		row(2, "kernel", "cat", "file-read-data", "~/a"),
		row(1, "kernel", "cat", "sysctl-read", "hw.ncpu"),
		row(1, "kernel", "ls", "file-read-data", "~"),
	))
	if err != nil {
		t.Fatal(err)
	}
	type object = map[string]any
	var got map[string][]object
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	if len(got["suggestions"]) != 1 || len(got["no_field"]) != 1 || len(got["refused"]) != 1 {
		t.Fatalf("lists are not one each:\n%s", &out)
	}
	add := got["suggestions"][0]
	evidence := add["evidence"].([]any)[0].(object)
	if add["field"] != "reads" || add["value"] != "~/a" || add["launch"] != false || add["broad"] != false ||
		evidence["count"] != 2.0 || evidence["proc"] != "cat" {
		t.Errorf("suggestion = %v", add)
	}
	if row := got["no_field"][0]; row["reason"] != reasonSysctl || row["op"] != "sysctl-read" {
		t.Errorf("no_field = %v", row)
	}
	if r := got["refused"][0]; !strings.Contains(r["rule"].(string), "~ read deny") {
		t.Errorf("refused = %v", r)
	}

	out.Reset()
	if err := WriteSuggestionsJSON(&out, suggest()); err != nil || strings.Contains(out.String(), "null") {
		t.Errorf("empty log gives %q, %v; want empty lists", out.String(), err)
	}
}

func TestFixtureHoldsNoRealHome(t *testing.T) {
	data, err := os.ReadFile("testdata/observed.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("/Users/")) {
		t.Error("testdata/observed.jsonl names a real home directory")
	}
}
