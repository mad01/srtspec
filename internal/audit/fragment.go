package audit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/mad01/moon-kit/access"
)

const suggestHeader = `# What to add to the access manifest so that run stops denying what observe saw.
# Add only what you can explain. Merge each list into the one the manifest has.
# An entry that names a directory opens everything in it, and the row behind it
# can be a mere listing. An entry that one of the manifest's own deny patterns
# covers undoes that deny for its path.
`

const metadataHeader = `# A file-read-metadata row can stand for a full read of the file.
`

const broadHeader = `
# Broad, so not turned on. Each entry below opens far more than what was
# observed. Read its note. To use one, copy it without the # into the manifest.
`

const launchHeader = `
# From the launch, not the program: srt's shell and env log these before the
# program starts, and a program that is a shell repeats them. A launch works
# without them, so don't add them for that.
`

// egressComment is wrapped by hand, so the literal to copy stays on one line.
const egressComment = "A host that differs per machine doesn't belong here. Write the literal\n" +
	access.EgressAtLaunch + " instead, and put the host in that variable or\n" +
	"in the machine's <label>.local.json. An entry here doesn't open a host that\n" +
	"deniedDomains holds."

// commentWidth is where a comment's text wraps, before its indent.
const commentWidth = 76

// WriteSuggestions prints s as a YAML fragment of a manifest. Everything that
// is not an entry to add is a comment, and so is a broad entry.
func WriteSuggestions(w io.Writer, s Suggestions) error {
	var live, broad, launch []Suggestion
	for _, a := range s.Add {
		switch {
		case a.Launch:
			launch = append(launch, a)
		case a.Broad:
			broad = append(broad, a)
		default:
			live = append(live, a)
		}
	}
	var out bytes.Buffer
	out.WriteString(suggestHeader)
	if slices.ContainsFunc(s.Add, understated) {
		out.WriteString(metadataHeader)
	}
	out.WriteByte('\n')
	if len(live) == 0 {
		out.WriteString("# Nothing to add.\n")
	} else if err := encodeFragment(&out, live); err != nil {
		return err
	}
	writeBroad(&out, broad)
	writeLaunch(&out, launch)
	writeNoField(&out, s.NoField)
	writeRefused(&out, s.Refused)
	_, err := out.WriteTo(w)
	return err
}

// WriteSuggestionsJSON prints s as one JSON object.
func WriteSuggestionsJSON(w io.Writer, s Suggestions) error { return writeJSON(w, s) }

// understated reports whether all that was seen of a read is its metadata.
func understated(s Suggestion) bool {
	return s.Field == fieldReads &&
		!slices.ContainsFunc(s.Evidence, func(r Row) bool { return r.Op != opMetadata })
}

func writeBroad(w io.Writer, broad []Suggestion) {
	if len(broad) == 0 {
		return
	}
	fmt.Fprint(w, broadHeader)
	for _, s := range broad {
		fmt.Fprintf(w, "#\n%s\n#   %s\n", commented(comment(s), "# "), entryText(s))
	}
}

// entryText is s as one line of YAML, with a string quoted so that no name can
// end the line.
func entryText(s Suggestion) string {
	text := fmt.Sprint(s.Value)
	if item, ok := s.Value.(string); ok {
		text = "[" + strconv.Quote(item) + "]"
	}
	keys := strings.Split(s.Field, ".")
	last := len(keys) - 1
	text = keys[last] + ": " + text
	for _, key := range slices.Backward(keys[:last]) {
		text = key + ": {" + text + "}"
	}
	return text
}

func writeLaunch(w io.Writer, launch []Suggestion) {
	if len(launch) == 0 {
		return
	}
	fmt.Fprint(w, launchHeader)
	for _, s := range launch {
		fmt.Fprintf(w, "#   %s %s\n%s\n", s.Field, valueText(s.Value),
			commented(evidenceText(s), "#     "))
	}
}

func writeNoField(w io.Writer, rows []Unmapped) {
	if len(rows) == 0 {
		return
	}
	fmt.Fprint(w, "\n# No manifest field:\n")
	byReason := map[string][]Unmapped{}
	var reasons []string
	for _, r := range rows {
		if byReason[r.Reason] == nil {
			reasons = append(reasons, r.Reason)
		}
		byReason[r.Reason] = append(byReason[r.Reason], r)
	}
	for _, reason := range reasons {
		fmt.Fprintf(w, "#\n%s\n", commented(wrap(reason), "# "))
		for _, r := range byReason[reason] {
			fmt.Fprintf(w, "#   %s\n", rowText(r.Row, true))
		}
	}
}

func writeRefused(w io.Writer, refused []Refusal) {
	if len(refused) == 0 {
		return
	}
	fmt.Fprint(w, "\n# Refused by the fleet rules:\n#\n")
	for _, r := range refused {
		evidence := evidenceText(Suggestion{Value: r.Value, Evidence: r.Evidence})
		fmt.Fprintf(w, "%s\n%s\n", commented(wrap(cell(r.Rule)), "# "), commented(evidence, "#   "))
	}
}

func valueText(v any) string { return cell(fmt.Sprint(v)) }

// evidenceText lists the rows behind s, several to a line. A row's target shows
// only when it is not the entry's own value.
func evidenceText(s Suggestion) string {
	texts := make([]string, len(s.Evidence))
	for i, r := range s.Evidence {
		texts[i] = rowText(r, r.Target != fmt.Sprint(s.Value))
	}
	return pack(texts, ", ")
}

func rowText(r Row, withTarget bool) string {
	who := r.Proc
	if who == "" {
		who = r.Src
	}
	text := fmt.Sprintf("%dx %s %s", r.Count, cell(who), cell(r.Op))
	if withTarget && r.Target != "" {
		text += " " + cell(r.Target)
	}
	switch {
	case !r.fromLaunch():
		return text
	case r.Launch == r.Count:
		return text + " (from the launch)"
	}
	return text + fmt.Sprintf(" (%d from the launch)", r.Launch)
}

// comment is what stands above s in the fragment.
func comment(s Suggestion) string {
	var lines []string
	if s.Wider != nil {
		lines = append(lines, wrap(fmt.Sprintf(
			"%s holds %d of these entries. It is the wider alternative, and opens everything in it.",
			cell(s.Wider.Path), s.Wider.Count)))
	}
	lines = append(lines, evidenceText(s))
	if s.Note != "" {
		lines = append(lines, wrap(s.Note))
	}
	return strings.Join(lines, "\n")
}

// wrap breaks text into lines of at most commentWidth, at single spaces.
func wrap(text string) string { return pack(strings.Split(text, " "), " ") }

// pack joins parts with sep, and breaks the line between two parts where the
// next one would pass commentWidth. A part that is longer gets its own line.
func pack(parts []string, sep string) string {
	var out strings.Builder
	width := 0
	for i, part := range parts {
		switch {
		case i == 0:
		case width+len(sep)+len(part) > commentWidth:
			out.WriteString(strings.TrimRight(sep, " ") + "\n")
			width = 0
		default:
			out.WriteString(sep)
			width += len(sep)
		}
		out.WriteString(part)
		width += len(part)
	}
	return out.String()
}

// commented puts prefix before each line of text.
func commented(text, prefix string) string {
	return prefix + strings.ReplaceAll(text, "\n", "\n"+prefix)
}

// refusedBy is why the renderer rejects a manifest with s in it, or "". The
// renderer compares paths as text and doesn't know where home is, so a write
// above home, or to a policy directory in another case, is refused here.
func refusedBy(s Suggestion, homes []string) string {
	var doc bytes.Buffer
	fmt.Fprintf(&doc, "sandbox: %s\n", access.SandboxSRT)
	err := encodeFragment(&doc, []Suggestion{s})
	if err == nil {
		err = render(doc.Bytes())
	}
	if err != nil {
		return strings.TrimPrefix(err.Error(), "access: ")
	}
	if s.Field != fieldWrites {
		return ""
	}
	if holdsHome(s.path(), homes) {
		return fmt.Sprintf("writes %q holds your home directory; name the directories instead", s.path())
	}
	if dir, ok := access.ReachesPolicy(fold(s.path())); ok {
		return fmt.Sprintf("writes %q reaches %s, where the policy lives; macOS ignores case", s.path(), dir)
	}
	return ""
}

func render(manifest []byte) error {
	m, err := access.Parse(manifest)
	if err != nil {
		return err
	}
	_, err = access.Render(m)
	return err
}

// encodeFragment writes add as the YAML of a manifest without its sandbox.
func encodeFragment(w io.Writer, add []Suggestion) error {
	root := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range add {
		if err := insert(root, s); err != nil {
			return err
		}
	}
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return err
	}
	return enc.Close()
}

// insert sets s in the tree at root: a string joins its field's list, any other
// value is the field's own.
func insert(root *yaml.Node, s Suggestion) error {
	value := &yaml.Node{}
	if err := value.Encode(s.Value); err != nil {
		return err
	}
	keys := strings.Split(s.Field, ".")
	last := len(keys) - 1
	parent := root
	for _, key := range keys[:last] {
		_, parent = child(parent, key, yaml.MappingNode)
	}
	if _, isItem := s.Value.(string); !isItem {
		key := &yaml.Node{Kind: yaml.ScalarNode, Value: keys[last], HeadComment: comment(s)}
		parent.Content = append(parent.Content, key, value)
		return nil
	}
	key, list := child(parent, keys[last], yaml.SequenceNode)
	if s.Field == fieldEgress {
		key.HeadComment = egressComment
	}
	value.HeadComment = comment(s)
	list.Content = append(list.Content, value)
	return nil
}

// child finds key in a mapping, or adds it with an empty node of kind.
func child(parent *yaml.Node, name string, kind yaml.Kind) (key, value *yaml.Node) {
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == name {
			return parent.Content[i], parent.Content[i+1]
		}
	}
	key = &yaml.Node{Kind: yaml.ScalarNode, Value: name}
	value = &yaml.Node{Kind: kind}
	parent.Content = append(parent.Content, key, value)
	return key, value
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
