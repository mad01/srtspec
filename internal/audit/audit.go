// Package audit sums up the log srtspec observe writes: how often each
// process did something its policy would deny, and what to add to the access
// manifest so that it no longer does.
package audit

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/mad01/srtspec/internal/layers"
)

// markSource is the src of the records that mark a run's start and exit.
// They name no denial, so they get no row.
const markSource = "observe"

// opStart marks the point where observe starts the command.
const opStart = "start"

// opStreamLost marks the point in a run where the kernel's reports stopped
// coming, so the run's later file and service denials are not in the log.
const opStreamLost = "stream-lost"

// Denial is one thing the policy would deny.
type Denial struct {
	Src    string `json:"src"`    // kernel or proxy
	Proc   string `json:"proc"`   // the process name; "" for the proxy, which sees only the host
	Op     string `json:"op"`     // the seatbelt operation, or network-host, network-address or network-blocked
	Target string `json:"target"` // a path, service or host:port; home shows as ~
}

// Row is a denial and the number of times it was logged.
type Row struct {
	Count  int `json:"count"`
	Launch int `json:"-"` // how many of Count the launch logged, before the program ran
	Denial
}

// Summary is what one log holds.
type Summary struct {
	Home       string // the home directory that Rows show as ~
	Rows       []Row  // the most frequent denial first
	Skipped    int    // lines that are no record, such as one a killed run left half written
	StreamLost int    // runs that lost the kernel's reports before they ended
}

// Read sums up the log at path. It holds one line at a time, so a log that
// grew over many runs costs no more memory than its distinct denials.
func Read(path, home string) (Summary, error) {
	f, err := os.Open(path)
	if err != nil {
		return Summary{}, err
	}
	defer f.Close()
	sum := Summary{Home: filepath.Clean(home)}
	t := tally{home: sum.Home, rows: map[Denial]Row{}}
	for r := bufio.NewReader(f); ; {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			sum.add(line, &t)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Summary{}, err
		}
	}
	sum.Rows = sortedRows(t.rows)
	return sum, nil
}

// tally is what Read keeps between lines.
type tally struct {
	home   string
	rows   map[Denial]Row
	launch launchTracker
}

// add counts one line of the log.
func (s *Summary) add(line []byte, t *tally) {
	var rec struct {
		Denial
		Pid int `json:"pid"`
	}
	switch err := json.Unmarshal(line, &rec); {
	case err != nil || rec.Src == "":
		s.Skipped++
	case rec.Src != markSource:
		rec.Target = layers.Tilde(rec.Target, t.home)
		t.count(rec.Denial, rec.Pid)
	case rec.Op == opStart:
		t.launch.start()
	case rec.Op == opStreamLost:
		s.StreamLost++
	}
}

func (t *tally) count(d Denial, pid int) {
	r := t.rows[d]
	r.Denial = d
	r.Count++
	if d.Src != srcProxy && t.launch.owns(d, pid) {
		r.Launch++
	}
	t.rows[d] = r
}

func sortedRows(counted map[Denial]Row) []Row {
	rows := slices.AppendSeq(make([]Row, 0, len(counted)), maps.Values(counted))
	slices.SortFunc(rows, func(a, b Row) int {
		return cmp.Or(
			cmp.Compare(b.Count, a.Count),
			cmp.Compare(a.Src, b.Src),
			cmp.Compare(a.Proc, b.Proc),
			cmp.Compare(a.Op, b.Op),
			cmp.Compare(a.Target, b.Target),
		)
	})
	return rows
}

// WriteTable prints rows as aligned columns.
func WriteTable(w io.Writer, rows []Row) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(w, "no would-be denials logged")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "COUNT\tSRC\tPROC\tOP\tTARGET")
	for _, r := range rows {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n",
			r.Count, cell(r.Src), cell(r.Proc), cell(r.Op), cell(r.Target))
	}
	return tw.Flush()
}

// cell is s as the table shows it: - when empty, quoted when it holds a
// control character. The observed process picks its file names, so one could
// otherwise write to the terminal.
func cell(s string) string {
	switch {
	case s == "":
		return "-"
	case strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }):
		return strconv.Quote(s)
	}
	return s
}

// WriteJSON prints rows as one JSON array.
func WriteJSON(w io.Writer, rows []Row) error {
	return writeJSON(w, rows)
}
