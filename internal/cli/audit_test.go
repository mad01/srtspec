package cli

import (
	"encoding/json"
	"maps"
	"os"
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

func TestAuditSuggest(t *testing.T) {
	auditHome(t, observeLog)
	out, err := run(t, "audit", "svc", "--suggest")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"skipped 1 unreadable lines",
		"  # 1x proxy network-host\n  - api.example.com:443\n",
		"reads:\n  # 2x cat file-read-data, 1x sh file-read-data\n  - ~/.gitconfig\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "COUNT") {
		t.Errorf("output has the table too:\n%s", out)
	}
}

func TestAuditSuggestJSON(t *testing.T) {
	auditHome(t, strings.Split(observeLog, "\n")[2])
	out, err := run(t, "audit", "svc", "--suggest", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string][]map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got["suggestions"]) != 1 || got["suggestions"][0]["value"] != "~/.gitconfig" ||
		got["no_field"] == nil || got["refused"] == nil {
		t.Errorf("got %v, want one suggestion and three lists", got)
	}
}

func TestAuditSuggestStreamLost(t *testing.T) {
	auditHome(t, `{"label":"svc","src":"observe","pid":7,"op":"stream-lost","target":"ended with status 1"}`+"\n")
	out, err := run(t, "audit", "svc", "--suggest")
	if err != nil || !strings.Contains(out, "warning: incomplete log: 1 observed runs") ||
		!strings.Contains(out, "1x observe stream-lost") {
		t.Errorf("audit --suggest = %q, %v; want the warning and the row", out, err)
	}
}

// The kernel logs a path without symlinks, and a directory on disk is broad.
func TestAuditSuggestAsksTheDisk(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", link)
	if err := os.MkdirAll(filepath.Join(real, "Library/Safari"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(real, "a.md"), "x")
	write(t, filepath.Join(real, "b.md"), "x")
	var log strings.Builder
	for _, target := range []string{"/.config/srt/a.json", "", "/Library/Safari", "/a.md", "/gone", "/b.md/gone"} {
		log.WriteString(`{"src":"kernel","proc":"app","pid":8,"op":"file-write-create","target":"` +
			real + target + `"}` + "\n")
	}
	write(t, launch.ObserveLog(link, "svc"), log.String())

	out, err := run(t, "audit", "svc", "--suggest", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Suggestions []struct {
			Value string
			Broad bool
		}
		Refused []struct{ Value string }
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	broad := map[string]bool{}
	for _, s := range got.Suggestions {
		broad[s.Value] = s.Broad
	}
	want := map[string]bool{"~/Library/Safari": true, "~/a.md": false, "~/gone": false, "~/b.md/gone": false}
	if !maps.Equal(broad, want) {
		t.Errorf("broad %v, want %v", broad, want)
	}
	if len(got.Refused) != 2 {
		t.Errorf("refused %v, want home and the settings", got.Refused)
	}
}
