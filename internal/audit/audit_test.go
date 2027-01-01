package audit

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const home = "/h/me"

// read sums up a log that holds lines. The last line has no line break, as
// in a log whose writer was killed.
func read(t *testing.T, lines ...string) Summary {
	t.Helper()
	path := filepath.Join(t.TempDir(), "svc.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := Read(path, home)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func row(count int, src, proc, op, target string) Row {
	return Row{Count: count, Denial: Denial{Src: src, Proc: proc, Op: op, Target: target}}
}

// The same denial from another process id or time is one row. The most
// frequent comes first, and equal counts sort by source, process, operation
// and target.
func TestReadGroupsAndOrders(t *testing.T) {
	sum := read(t,
		`{"src":"proxy","op":"network-host","target":"a.example.com:443"}`,
		`{"src":"kernel","proc":"sh","op":"file-read-data","target":"/x/a"}`,
		`{"src":"kernel","proc":"cat","op":"file-write-create","target":"/x/a"}`,
		`{"src":"kernel","proc":"cat","op":"file-read-data","target":"/x/b"}`,
		`{"src":"kernel","proc":"cat","op":"file-read-data","target":"/x/a"}`,
		`{"t":"2026-01-02T03:04:05Z","src":"kernel","proc":"zsh","pid":1,"op":"mach-lookup","target":"svc"}`,
		`{"t":"2026-01-02T03:04:06Z","src":"kernel","proc":"zsh","pid":2,"op":"mach-lookup","target":"svc"}`,
	)
	want := []Row{
		row(2, "kernel", "zsh", "mach-lookup", "svc"),
		row(1, "kernel", "cat", "file-read-data", "/x/a"),
		row(1, "kernel", "cat", "file-read-data", "/x/b"),
		row(1, "kernel", "cat", "file-write-create", "/x/a"),
		row(1, "kernel", "sh", "file-read-data", "/x/a"),
		row(1, "proxy", "", "network-host", "a.example.com:443"),
	}
	if !slices.Equal(sum.Rows, want) {
		t.Errorf("rows:\n%v\nwant:\n%v", sum.Rows, want)
	}
	if sum.Skipped != 0 || sum.StreamLost != 0 {
		t.Errorf("skipped %d, stream lost %d; want 0 and 0", sum.Skipped, sum.StreamLost)
	}
}

func TestReadShortensHome(t *testing.T) {
	for target, want := range map[string]string{
		"/h/me":             "~",
		"/h/me/.gitconfig":  "~/.gitconfig",
		"/h/me2/.gitconfig": "/h/me2/.gitconfig",
		"/x/h/me/a":         "/x/h/me/a",
	} {
		sum := read(t, `{"src":"kernel","proc":"cat","op":"file-read-data","target":"`+target+`"}`)
		if len(sum.Rows) != 1 || sum.Rows[0].Target != want {
			t.Errorf("target %s gives rows %v, want %s", target, sum.Rows, want)
		}
	}
}

func TestReadSkipsMalformedLines(t *testing.T) {
	sum := read(t,
		`not json`,
		``,
		`{"op":"file-read-data","target":"/x/no-src"}`,
		`{"src":"kernel","proc":"cat","op":"file-read-data","target":"/x/a"}`,
		`{"src":"kernel","proc":"ca`,
	)
	if sum.Skipped != 4 {
		t.Errorf("skipped %d, want 4", sum.Skipped)
	}
	if want := []Row{row(1, "kernel", "cat", "file-read-data", "/x/a")}; !slices.Equal(sum.Rows, want) {
		t.Errorf("rows %v, want %v", sum.Rows, want)
	}
}

// The helper's own records name no denial: they give no row and are not
// unreadable either. Only stream-lost is counted, once for each run.
func TestReadLeavesOutRunRecords(t *testing.T) {
	const (
		start = `{"src":"observe","pid":7,"op":"start","target":"notes"}`
		lost  = `{"src":"observe","pid":7,"op":"stream-lost","target":"ended with status 1"}`
		exit  = `{"src":"observe","pid":7,"op":"exit","target":"status 0"}`
	)
	for _, tc := range []struct {
		name  string
		lines []string
		lost  int
	}{
		{"whole run", []string{start, exit}, 0},
		{"one of two runs lost its stream", []string{start, lost, exit, start, exit}, 1},
		{"both runs lost it", []string{start, lost, exit, start, lost, exit}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sum := read(t, tc.lines...)
			if len(sum.Rows) != 0 || sum.Skipped != 0 || sum.StreamLost != tc.lost {
				t.Errorf("summary %+v, want no rows, 0 skipped and %d lost", sum, tc.lost)
			}
		})
	}
}

func TestReadMissingLog(t *testing.T) {
	_, err := Read(filepath.Join(t.TempDir(), "svc.jsonl"), home)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Read = %v, want os.ErrNotExist", err)
	}
}

// The observed process picks its file names, so none may reach the terminal
// as a control sequence.
func TestWriteTable(t *testing.T) {
	var out bytes.Buffer
	err := WriteTable(&out, []Row{
		row(12, "kernel", "sh", "file-write-create", "/x/\x1b[2J"),
		row(1, "proxy", "", "network-host", "a.example.com:443"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `COUNT  SRC     PROC  OP                 TARGET
12     kernel  sh    file-write-create  "/x/\x1b[2J"
1      proxy   -     network-host       a.example.com:443
`
	if out.String() != want {
		t.Errorf("table:\n%s\nwant:\n%s", &out, want)
	}
}
