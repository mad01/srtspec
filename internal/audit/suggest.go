package audit

import (
	"cmp"
	"path"
	"slices"
	"strings"
)

// Suggestion is one entry to add to the access manifest.
type Suggestion struct {
	Field    string `json:"field"`           // dotted from the manifest's top, such as extra.allowPty
	Value    any    `json:"value"`           // a string is an item of the field's list; a number or bool is the field's value
	Note     string `json:"note,omitempty"`  // what to know before adding it
	Broad    bool   `json:"broad"`           // opens far more than its rows, as Note says; the text shows it commented out
	Wider    *Wider `json:"wider,omitempty"` // on the first of several paths in one directory
	Launch   bool   `json:"launch"`          // every row behind it is one the launch logs too
	Evidence []Row  `json:"evidence"`
}

// Wider is the directory several suggested paths share. Suggest never picks it:
// it opens more than what was observed.
type Wider struct {
	Path  string `json:"path"`
	Count int    `json:"count"` // the suggested paths it would replace
}

// Unmapped is a row no manifest entry answers.
type Unmapped struct {
	Reason string `json:"reason"`
	Launch bool   `json:"launch"`
	Row
}

// Refusal is an entry that would answer its rows, but that the renderer rejects.
type Refusal struct {
	Field    string `json:"field"`
	Value    any    `json:"value"`
	Rule     string `json:"rule"` // the renderer's own words
	Launch   bool   `json:"launch"`
	Evidence []Row  `json:"evidence"`
}

// Suggestions sorts a log's rows by what the manifest can do about them. Each
// row is in exactly one list, and each list has what the program did before
// what only the launch did. In Add, the broad entries are between the two.
type Suggestions struct {
	Add     []Suggestion `json:"suggestions"`
	NoField []Unmapped   `json:"no_field"`
	Refused []Refusal    `json:"refused"`
}

// fieldOrder is the order a manifest lists its fields in.
var fieldOrder = []string{
	fieldListen, fieldEgress, fieldReads, fieldWrites, fieldTLS,
	fieldAppleEvents, fieldPty, fieldLocalBinding, fieldRawHosts, fieldMachLookup, fieldUnixSockets,
}

// Machine is what Suggest has to know about the machine the log is from. The zero
// value knows nothing, so Suggest then goes by the log and by name alone.
type Machine struct {
	RealHome string                 // the home directory without symlinks, as the kernel logs it
	IsDir    func(path string) bool // whether the absolute path is, or may be, a directory
}

// Suggest maps what sum holds to manifest entries. Every suggested entry passes
// the access package's own checks and doesn't open home.
func Suggest(sum Summary, machine Machine) Suggestions {
	out := Suggestions{Add: []Suggestion{}, NoField: []Unmapped{}, Refused: []Refusal{}}
	var found []Suggestion
	m := newMapper(sum, machine)
	for _, r := range sum.Rows {
		a := m.answer(r.Denial)
		if a.reason != "" {
			out.NoField = append(out.NoField, Unmapped{Reason: a.reason, Launch: r.fromLaunch(), Row: r})
			continue
		}
		found = addEvidence(found, a, r)
	}
	if sum.StreamLost > 0 {
		lost := Row{Count: sum.StreamLost, Denial: Denial{Src: markSource, Op: opStreamLost}}
		out.NoField = append(out.NoField, Unmapped{Reason: reasonStreamLost, Row: lost})
	}
	for _, s := range found {
		s.Launch = !slices.ContainsFunc(s.Evidence, func(r Row) bool { return !r.fromLaunch() })
		if rule := refusedBy(s, m.homes); rule != "" {
			out.Refused = append(out.Refused, Refusal{s.Field, s.Value, rule, s.Launch, s.Evidence})
			continue
		}
		out.Add = append(out.Add, s)
	}
	out.sort()
	markWider(out.Add, m.homes)
	return out
}

// addEvidence adds r to the entry a names, which is new when no earlier row
// asked for it.
func addEvidence(found []Suggestion, a answer, r Row) []Suggestion {
	i := slices.IndexFunc(found, func(s Suggestion) bool {
		return s.Field == a.field && s.Value == a.value
	})
	if i < 0 {
		return append(found, Suggestion{
			Field: a.field, Value: a.value, Note: a.note, Broad: a.broad, Evidence: []Row{r},
		})
	}
	found[i].Evidence = append(found[i].Evidence, r)
	if found[i].Note == "" {
		found[i].Note = a.note
	}
	return found
}

// sort puts the program's rows before the launch's in each list. Suggestions
// follow the manifest's field order, with the paths of one directory together.
func (s *Suggestions) sort() {
	slices.SortStableFunc(s.Add, func(a, b Suggestion) int {
		return cmp.Or(
			falseFirst(a.Launch, b.Launch),
			falseFirst(a.Broad, b.Broad),
			cmp.Compare(slices.Index(fieldOrder, a.Field), slices.Index(fieldOrder, b.Field)),
			comparePaths(a, b),
		)
	})
	slices.SortStableFunc(s.NoField, func(a, b Unmapped) int { return falseFirst(a.Launch, b.Launch) })
	slices.SortStableFunc(s.Refused, func(a, b Refusal) int { return falseFirst(a.Launch, b.Launch) })
}

func falseFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func comparePaths(a, b Suggestion) int {
	x, y := a.path(), b.path()
	return cmp.Or(cmp.Compare(path.Dir(x), path.Dir(y)), cmp.Compare(x, y))
}

// path is the file or directory s opens, or "" when it opens something else.
func (s Suggestion) path() string {
	if s.Field != fieldReads && s.Field != fieldWrites {
		return ""
	}
	p, _ := s.Value.(string)
	return p
}

// markWider names the shared directory on the first of the program's paths in
// it, unless that directory is suggested itself, would be refused, or is broad.
func markWider(add []Suggestion, homes []string) {
	type dir struct{ field, path string }
	counts := map[dir]int{}
	listed := map[dir]bool{}
	for _, s := range add {
		p := s.path()
		if p == "" || s.Launch {
			continue
		}
		listed[dir{s.Field, p}] = true
		if !s.Broad {
			counts[dir{s.Field, path.Dir(p)}]++
		}
	}
	for i, s := range add {
		d := dir{s.Field, path.Dir(s.path())}
		n := counts[d]
		if s.Launch || s.Broad || n < 2 || listed[d] || isBroadDir(d.path) {
			continue
		}
		delete(counts, d)
		if refusedBy(Suggestion{Field: d.field, Value: d.path}, homes) == "" {
			add[i].Wider = &Wider{Path: d.path, Count: n}
		}
	}
}

// fromLaunch reports whether the launch logs this row. A program that is a shell
// looks through PATH again and repeats the launch's rows, so some of r's count
// can be the program's. The row still says nothing about what it needs.
func (r Row) fromLaunch() bool { return r.Launch > 0 }

// launchTracker tells the launch's rows from the program's. srt starts a shell,
// which execs env, which execs the program, all in one process: that process's
// rows are the launch's until it runs something else. A process name alone
// can't tell, because the program may be a shell too. Nor can the process, when
// env logged nothing, so only what the launch is known to do counts as its own.
type launchTracker struct {
	active bool // from a run's start until something else than the launch shows
	stage  int  // an index in launchChain
	pid    int  // the launch's process, 0 until its first row
}

var launchChain = []string{"bash", "env"}

// inLaunch reports whether d is something bash and env do on every start: read
// one sysctl, look through PATH, and reach the system log's service.
func inLaunch(d Denial) bool {
	switch d.Op {
	case "sysctl-read":
		return d.Target == "kern.iossupportversion"
	case "mach-lookup":
		return d.Target == "com.apple.diagnosticd"
	}
	return d.Op == opMetadata
}

// start begins a run.
func (t *launchTracker) start() { *t = launchTracker{active: true} }

// owns reports whether the launch logged this row.
func (t *launchTracker) owns(d Denial, pid int) bool {
	if t.active && t.pid == 0 {
		t.pid = pid
	}
	if !t.active || pid != t.pid {
		return false
	}
	i := slices.Index(launchChain[t.stage:], d.Proc)
	if i < 0 || !inLaunch(d) {
		t.active = false
		return false
	}
	t.stage += i
	return true
}

// boundPort is the port the program listened on most often, or 0 when it only
// took ports the system picked.
func boundPort(rows []Row) int {
	for _, r := range rows {
		if r.Op != opBind {
			continue
		}
		if port := portOf(r.Target); strings.HasPrefix(r.Target, localPrefix) && port > 0 {
			return port
		}
	}
	return 0
}
