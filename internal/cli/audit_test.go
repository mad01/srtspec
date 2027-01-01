package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mad01/srtspec/internal/launch"
)

// observeLog is a log of one run under home. @ stands for home.
const observeLog = `{"t":"2026-01-02T03:04:05.000Z","label":"svc","src":"observe","proc":"","pid":7,"op":"start","target":"notes"}
{"t":"2026-01-02T03:04:06.000Z","label":"svc","src":"proxy","proc":"","pid":0,"op":"network-host","target":"api.example.com:443"}
{"t":"2026-01-02T03:04:06.000Z","label":"svc","src":"kernel","proc":"cat","pid":8,"op":"file-read-data","target":"@/.gitconfig"}
{"t":"2026-01-02T03:04:07.000Z","label":"svc","src":"kernel","proc":"cat","pid":9,"op":"file-read-data","target":"@/.gitconfig"}
{"t":"2026-01-02T03:04:07.000Z","label":"svc","src":"kernel","proc":"sh","pid":9,"op":"file-read-data","target":"@/.gitconfig"}
{"t":"2026-01-02T03:04:08.000Z","label":"svc","src":"kernel","proc":"sh","pid":9,"op":"file-write-create","target":"/x/\u001b[2J"}
{"t":"2026-01-02T03:04:09.000Z","label":"svc","src":"observe","proc":"","pid":7,"op":"exit","target":"status 0"}
{"t":"2026-01-02T03:0`

func auditHome(t *testing.T, log string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if log != "" {
		write(t, launch.ObserveLog(home, "svc"), strings.ReplaceAll(log, "@", home))
	}
	return home
}

func TestAuditTable(t *testing.T) {
	home := auditHome(t, observeLog)
	out, err := run(t, "audit", "svc")
	if err != nil {
		t.Fatal(err)
	}
	want := "skipped 1 unreadable lines in " + launch.ObserveLog(home, "svc") + `
COUNT  SRC     PROC  OP                 TARGET
2      kernel  cat   file-read-data     ~/.gitconfig
1      kernel  sh    file-read-data     ~/.gitconfig
1      kernel  sh    file-write-create  "/x/\x1b[2J"
1      proxy   -     network-host       api.example.com:443
`
	if out != want {
		t.Errorf("audit printed:\n%s\nwant:\n%s", out, want)
	}
}

func TestAuditJSON(t *testing.T) {
	// One whole record: the skipped note goes to stderr, which run merges in.
	auditHome(t, strings.Split(observeLog, "\n")[2])
	out, err := run(t, "audit", "svc", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0]["count"] != 1.0 || rows[0]["target"] != "~/.gitconfig" ||
		rows[0]["src"] != "kernel" || rows[0]["proc"] != "cat" || rows[0]["op"] != "file-read-data" {
		t.Errorf("rows = %v", rows)
	}
}

func TestAuditNoDenials(t *testing.T) {
	auditHome(t, strings.SplitAfter(observeLog, "\n")[0])
	if out, err := run(t, "audit", "svc"); err != nil || out != "no would-be denials logged\n" {
		t.Errorf("audit = %q, %v", out, err)
	}
	if out, err := run(t, "audit", "svc", "-o", "json"); err != nil || out != "[]\n" {
		t.Errorf("audit -o json = %q, %v", out, err)
	}
}

// A log without rows must not read as a clean policy when a run stopped
// seeing the kernel's reports.
func TestAuditStreamLost(t *testing.T) {
	lost := `{"label":"svc","src":"observe","pid":7,"op":"stream-lost","target":"ended with status 1"}`
	auditHome(t, strings.SplitAfter(observeLog, "\n")[0]+lost+"\n")
	out, err := run(t, "audit", "svc")
	if err != nil || !strings.Contains(out, "warning: incomplete log: 1 observed runs lost the kernel log stream") {
		t.Errorf("audit = %q, %v; want a warning", out, err)
	}
}

func TestAuditMissingLog(t *testing.T) {
	home := auditHome(t, "")
	_, err := run(t, "audit", "svc")
	if err == nil || ExitCode(err) != 1 {
		t.Fatalf("audit = %v, want exit 1", err)
	}
	for _, want := range []string{
		filepath.Join(home, ".local/state/srtspec/observe/svc.jsonl"),
		"srtspec observe ~/.config/srt/svc.json -- <command>",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if _, err := run(t, "audit", "../svc"); err == nil || !strings.Contains(err.Error(), "must match") {
		t.Errorf("audit ../svc = %v, want the label refused", err)
	}
}

func TestAuditRefusesUnknownFormat(t *testing.T) {
	auditHome(t, observeLog)
	for _, format := range []string{"yaml", "JSON", ""} {
		out, err := run(t, "audit", "svc", "-o", format)
		if err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "text or json") {
			t.Errorf("audit -o %q = %v, want exit 2 and the formats", format, err)
		}
		if out != "" {
			t.Errorf("audit -o %q printed %q", format, out)
		}
	}
}

func TestObserveUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"settings.json"}, {"settings.json", "--"}} {
		_, err := run(t, append([]string{"observe"}, args...)...)
		if err == nil || ExitCode(err) != 2 ||
			!strings.Contains(err.Error(), "usage: srtspec observe <settings-file>") {
			t.Errorf("observe %v = %v, want exit 2 and the usage", args, err)
		}
	}
}

func TestStartLine(t *testing.T) {
	c := launch.Command{Label: "svc", Runtime: "bun"}
	if got := startLine(c); got != "srt-run: svc runtime bun" {
		t.Errorf("run prints %q", got)
	}
	c.Report = "/h/svc.jsonl"
	want := "srt-run: svc runtime bun observe: NOT confined, would-be denials go to /h/svc.jsonl"
	if got := startLine(c); got != want {
		t.Errorf("observe prints %q, want %q", got, want)
	}
}
