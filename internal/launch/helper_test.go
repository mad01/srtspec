package launch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// helperWait bounds every wait on the helper, which takes about 4 seconds to
// start and stop.
const helperWait = 30 * time.Second

// record is one line of the observe log.
type record struct{ Src, Proc, Op, Target string }

// helperRun is one run of observe.mjs against the srt package in
// testdata/srt-stub and a shell script in place of /usr/bin/log.
type helperRun struct {
	dir            string
	log            string // the observe log
	cmd            *exec.Cmd
	stdout, stderr bytes.Buffer
}

// eachRuntime runs test on every JavaScript runtime here.
func eachRuntime(t *testing.T, test func(t *testing.T, js string)) {
	t.Helper()
	for _, js := range runtimes(t) {
		t.Run(filepath.Base(js), func(t *testing.T) {
			t.Parallel()
			test(t, js)
		})
	}
}

// newHelper prepares a run of argv. stream is the body of the stand-in log
// script; $DIR in it is the run's scratch dir, and its pid lands in
// $DIR/stream.pid. settings "" means empty host lists.
func newHelper(t *testing.T, js, stream, settings string, argv ...string) *helperRun {
	t.Helper()
	dir := t.TempDir()
	if settings == "" {
		settings = `{"network": {"allowedDomains": [], "deniedDomains": []}}`
	}
	writeExec(t, filepath.Join(dir, "log"),
		"#!/bin/sh\nDIR='"+dir+"'\necho $$ > \"$DIR/stream.pid\"\n"+stream+"\n")
	if err := os.WriteFile(filepath.Join(dir, "svc.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	stub, err := filepath.Abs("testdata/srt-stub")
	if err != nil {
		t.Fatal(err)
	}
	h := &helperRun{dir: dir, log: filepath.Join(dir, "state", "svc.jsonl")}
	args := []string{
		"observe.mjs", stub, filepath.Join(dir, "svc.json"), h.log, "svc",
		filepath.Join(dir, "log"), "env", "SRT_RUN=svc",
	}
	h.cmd = exec.Command(js, append(args, argv...)...)
	h.cmd.Stdout, h.cmd.Stderr = &h.stdout, &h.stderr
	// A group of its own, so a test can signal it the way a terminal does.
	h.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// An orphan that holds the output open must not hang Wait.
	h.cmd.WaitDelay = time.Second
	return h
}

func (h *helperRun) start(t *testing.T) {
	t.Helper()
	if err := h.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(helperWait, func() { _ = h.cmd.Process.Kill() })
	t.Cleanup(func() {
		timer.Stop()
		_ = syscall.Kill(-h.cmd.Process.Pid, syscall.SIGKILL)
		if data, err := os.ReadFile(filepath.Join(h.dir, "stream.pid")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && alive(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
}

// wait returns the helper's exit status, -1 when a signal ended it.
func (h *helperRun) wait(t *testing.T) int {
	t.Helper()
	err := h.cmd.Wait()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatal(err)
	}
	return h.cmd.ProcessState.ExitCode()
}

func (h *helperRun) run(t *testing.T) int {
	t.Helper()
	h.start(t)
	return h.wait(t)
}

// records reads the observe log; a missing one holds none.
func (h *helperRun) records(t *testing.T) []record {
	t.Helper()
	data, err := os.ReadFile(h.log)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var all []record
	for line := range strings.Lines(string(data)) {
		var r record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		all = append(all, r)
	}
	return all
}

// from returns the records of one source.
func from(all []record, src string) []record {
	return slices.DeleteFunc(slices.Clone(all), func(r record) bool { return r.Src != src })
}

// pid waits for the file name in the run's dir and reads the pid in it.
func (h *helperRun) pid(t *testing.T, name string) int {
	t.Helper()
	pid := 0
	waitFor(t, "a pid in "+name, func() bool {
		data, err := os.ReadFile(filepath.Join(h.dir, name))
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	})
	return pid
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(helperWait); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s", what)
		}
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func gone(pid int) func() bool { return func() bool { return !alive(pid) } }

// event is a line of log stream --style ndjson.
func event(message string) string {
	data, _ := json.Marshal(map[string]string{"eventMessage": message})
	return string(data)
}

// emit is the shell that prints lines as the log stream would.
func emit(lines ...string) string {
	return "cat <<'EOF'\n" + strings.Join(lines, "\n") + "\nEOF\n"
}

// banner is the line log stream prints once it runs; the helper waits for it.
const banner = "echo 'Filtering the log data using \"x\"'\n"

const holdStream = banner + "exec sleep 300"

func TestHelperPassesTheCommandThrough(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		args := []string{"plain", "two words", `it's "quoted"`, "$HOME `id` \\", "", "line\nbreak's \\"}
		script := `printf '<%s>' "$SRT_RUN" "$@"; exit 7`
		h := newHelper(t, js, holdStream, "",
			append([]string{"/bin/sh", "-c", script, "sh"}, args...)...)
		if code := h.run(t); code != 7 {
			t.Errorf("exit %d, want the command's 7; stderr:\n%s", code, &h.stderr)
		}
		if want := "<svc><" + strings.Join(args, "><") + ">"; h.stdout.String() != want {
			t.Errorf("stdout %q, want only the command's %q", &h.stdout, want)
		}
		want := []record{
			{Src: "observe", Op: "start", Target: "/bin/sh"},
			{Src: "observe", Op: "exit", Target: "status 7"},
		}
		if got := h.records(t); !slices.Equal(got, want) {
			t.Errorf("records %v, want %v", got, want)
		}
	})
}

func TestHelperRecordsKernelReports(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		stream := emit(
			event("Sandbox: cat(41) allow file-read-data /x/a b\nCMD64_x_END_stub_abc123_SBX"),
			event("2 duplicate reports for Sandbox: cat(41) allow file-read-data /x/a b"),
			event("Sandbox: my tool(42) deny(1) mach-lookup com.example.svc"),
		)
		h := newHelper(t, js, stream+holdStream, "", "/usr/bin/true")
		if code := h.run(t); code != 0 {
			t.Errorf("exit %d; stderr:\n%s", code, &h.stderr)
		}
		want := []record{
			{"kernel", "cat", "file-read-data", "/x/a b"},
			{"kernel", "my tool", "mach-lookup", "com.example.svc"},
		}
		if got := from(h.records(t), "kernel"); !slices.Equal(got, want) {
			t.Errorf("kernel records %v, want %v", got, want)
		}
		if h.stdout.Len() > 0 {
			t.Errorf("the helper wrote to stdout: %q", &h.stdout)
		}
	})
}

// wantProxyRows runs a command under settings, whose "stub" key lists the
// hosts it asks for, and compares the proxy's records. A connection observe
// did not let through has a network-blocked record. The helper must not warn.
func wantProxyRows(t *testing.T, settings string, want ...record) {
	t.Helper()
	eachRuntime(t, func(t *testing.T, js string) {
		h := newHelper(t, js, holdStream, settings, "/usr/bin/true")
		if code := h.run(t); code != 0 {
			t.Errorf("exit %d; stderr:\n%s", code, &h.stderr)
		}
		if h.stderr.Len() > 0 {
			t.Errorf("the helper warned:\n%s", &h.stderr)
		}
		if got := from(h.records(t), "proxy"); !slices.Equal(got, want) {
			t.Errorf("proxy records:\n%v\nwant:\n%v", got, want)
		}
	})
}

func proxyRow(op, target string) record { return record{Src: "proxy", Op: op, Target: target} }

// Each host run would refuse is logged, and none that it would let through.
func TestHelperRecordsHosts(t *testing.T) {
	t.Parallel()
	wantProxyRows(
		t, `{
  "network": {
    "allowedDomains": ["*.example.com", "192.0.2.1", "192.0.2.2", "db.example.net:5432"],
    "deniedDomains": ["evil.example.com", "192.0.2.2"],
    "strictAllowlist": true
  },
  "stub": [
    {"host": "api.example.com", "port": 443},
    {"host": "192.0.2.1", "port": 443},
    {"host": "db.example.net", "port": 5432},
    {"host": "off.example.org", "port": 443},
    {"host": "db.example.net", "port": 22},
    {"host": "evil.example.com", "port": 443},
    {"host": "192.0.2.2", "port": 80},
    {"host": "127.0.0.1", "port": 8080},
    {"host": "::1", "port": 8080},
    {"host": "API.Example.com.", "port": 443},
    {"host": "Off.Example.ORG.", "port": 443}
  ]
}`,
		proxyRow("network-host", "off.example.org:443"),
		proxyRow("network-host", "db.example.net:22"),
		proxyRow("network-host", "evil.example.com:443"),
		proxyRow("network-host", "192.0.2.2:80"),
		proxyRow("network-host", "127.0.0.1:8080"),
		proxyRow("network-host", "[::1]:8080"),
		proxyRow("network-host", "off.example.org:443"),
	)
}

// A name whose address run would refuse gets through and is logged with the
// reason, beside the row for a name that is off the list.
func TestHelperRecordsAddresses(t *testing.T) {
	t.Parallel()
	wantProxyRows(
		t, `{
  "network": {
    "allowedDomains": ["*.example.com", "192.0.2.1", "127.0.0.2"],
    "deniedDomains": ["198.51.100.7", "127.0.0.2:80"],
    "deniedResolvedAddresses": ["10.0.0.1"]
  },
  "stub": [
    {"host": "public.example.com", "port": 443},
    {"host": "named.example.com", "port": 443, "resolved": ["192.0.2.1"]},
    {"host": "mixed.example.com", "port": 80, "resolved": ["127.0.0.1", "203.0.113.1"]},
    {"host": "other-port.example.com", "port": 8080, "resolved": ["127.0.0.2"]},
    {"host": "Local.Example.com.", "port": 80, "resolved": ["127.0.0.1", "::1"]},
    {"host": "off.example.org", "port": 80, "resolved": ["127.0.0.1"]},
    {"host": "meta.example.com", "port": 80, "resolved": ["169.254.169.254"]},
    {"host": "denied.example.com", "port": 80, "resolved": ["198.51.100.7"]},
    {"host": "denied-port.example.com", "port": 80, "resolved": ["127.0.0.2"]},
    {"host": "listed.example.com", "port": 80, "resolved": ["10.0.0.1"]}
  ]
}`,
		proxyRow("network-address", "local.example.com:80 (resolved to a loopback address)"),
		proxyRow("network-host", "off.example.org:80"),
		proxyRow("network-address", "off.example.org:80 (resolved to a loopback address)"),
		proxyRow("network-address", "meta.example.com:80 (resolved to a link-local address)"),
		proxyRow("network-address", "denied.example.com:80 (resolved to a deny-listed address)"),
		proxyRow("network-address", "denied-port.example.com:80 (resolved to a deny-listed address)"),
		proxyRow("network-address", "listed.example.com:80 (resolved to a listed address)"),
	)
}

// In a tunnel whose TLS srt terminates, srt asks about the first request only
// and checks the address again for each later one.
func TestHelperKeepsAddressOpen(t *testing.T) {
	t.Parallel()
	wantProxyRows(
		t, `{
  "network": {"allowedDomains": ["local.example.com"], "deniedDomains": []},
  "stub": [
    {"host": "local.example.com", "port": 443, "resolved": ["127.0.0.1"], "again": 600},
    {"host": "local.example.com", "port": 443, "resolved": ["127.0.0.1"]}
  ]
}`,
		proxyRow("network-address", "local.example.com:443 (resolved to a loopback address)"),
		proxyRow("network-address", "local.example.com:443 (resolved to a loopback address)"),
	)
}

// The stub throws on a second updateConfig, which the helper would warn about.
func TestHelperOpensAnAddressOnce(t *testing.T) {
	t.Parallel()
	wantProxyRows(
		t, `{
  "network": {"allowedDomains": ["*.example.com"], "deniedDomains": []},
  "stubUpdates": 1,
  "stub": [
    {"host": "one.example.com", "port": 8080, "resolved": ["127.0.0.1"]},
    {"host": "two.example.com", "port": 8080, "resolved": ["127.0.0.1"]}
  ]
}`,
		proxyRow("network-address", "one.example.com:8080 (resolved to a loopback address)"),
		proxyRow("network-address", "two.example.com:8080 (resolved to a loopback address)"),
	)
}

// srt does not ask about an address on its allow list, so a dial of the
// address itself is logged only until a name opens it, and only on that port.
func TestHelperRecordsAnAddressUntilANameOpensIt(t *testing.T) {
	t.Parallel()
	wantProxyRows(
		t, `{
  "network": {"allowedDomains": ["local.example.com"], "deniedDomains": []},
  "stub": [
    {"host": "127.0.0.1", "port": 8080},
    {"host": "local.example.com", "port": 8080, "resolved": ["127.0.0.1"]},
    {"host": "127.0.0.1", "port": 8080},
    {"host": "127.0.0.1", "port": 9090}
  ]
}`,
		proxyRow("network-host", "127.0.0.1:8080"),
		proxyRow("network-address", "local.example.com:8080 (resolved to a loopback address)"),
		proxyRow("network-host", "127.0.0.1:9090"),
	)
}

// When srt takes no new allow list, the need is still logged and the command
// still runs; only the connection is blocked.
func TestHelperSurvivesFailedOpen(t *testing.T) {
	t.Parallel()
	settings := `{
  "network": {"allowedDomains": ["*.example.com"], "deniedDomains": []},
  "stubUpdates": 0,
  "stub": [
    {"host": "one.example.com", "port": 80, "resolved": ["127.0.0.1"]},
    {"host": "two.example.com", "port": 80, "resolved": ["127.0.0.1"]}
  ]
}`
	eachRuntime(t, func(t *testing.T, js string) {
		h := newHelper(t, js, holdStream, settings, "/bin/sh", "-c", "exit 7")
		if code := h.run(t); code != 7 {
			t.Errorf("exit %d, want the command's 7; stderr:\n%s", code, &h.stderr)
		}
		if n := strings.Count(h.stderr.String(), "cannot open 127.0.0.1:80"); n != 1 {
			t.Errorf("%d warnings, want 1; stderr:\n%s", n, &h.stderr)
		}
		want := []record{
			proxyRow("network-address", "one.example.com:80 (resolved to a loopback address)"),
			proxyRow("network-blocked", "one.example.com:80 (resolved to a loopback address)"),
			proxyRow("network-address", "two.example.com:80 (resolved to a loopback address)"),
			proxyRow("network-blocked", "two.example.com:80 (resolved to a loopback address)"),
		}
		if got := from(h.records(t), "proxy"); !slices.Equal(got, want) {
			t.Errorf("proxy records:\n%v\nwant:\n%v", got, want)
		}
	})
}

// A failed lookup in the helper logs and blocks nothing by itself. When srt's
// own lookup then finds an address it refuses, the refusal is logged as what
// it is: a connection observe blocked.
func TestHelperSurvivesFailedLookup(t *testing.T) {
	t.Parallel()
	wantProxyRows(
		t, `{
  "network": {"allowedDomains": ["*.example.com"], "deniedDomains": []},
  "stub": [
    {"host": "gone.example.com", "port": 80, "failures": 2},
    {"host": "flaky.example.com", "port": 80, "failures": 1},
    {"host": "late.example.com", "port": 80, "failures": 1, "resolved": ["127.0.0.1"]}
  ]
}`,
		proxyRow("network-blocked", "late.example.com:80 (resolved to a loopback address)"),
	)
}

// srt checks no address behind another proxy, so run would not refuse one.
func TestHelperSkipsAddressesBehindAProxy(t *testing.T) {
	t.Parallel()
	wantProxyRows(
		t, `{
  "network": {
    "allowedDomains": ["*.example.com"], "deniedDomains": [],
    "parentProxy": {"http": "http://192.0.2.1:3128", "noProxy": "direct.example.com,mitm.example.com"},
    "mitmProxy": {"socketPath": "/x/mitm.sock", "domains": ["mitm.example.com"]}
  },
  "stub": [
    {"host": "parent.example.com", "port": 80, "resolved": ["127.0.0.1"]},
    {"host": "mitm.example.com", "port": 80, "resolved": ["127.0.0.1"]},
    {"host": "direct.example.com", "port": 80, "resolved": ["127.0.0.1"]}
  ]
}`,
		proxyRow("network-address", "direct.example.com:80 (resolved to a loopback address)"),
	)
}

func TestHelperSIGTERMStopsCommandAndStream(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		h := newHelper(t, js, holdStream, "",
			"/bin/sh", "-c", `echo $$ > "$1/child.pid"; exec sleep 300`, "sh")
		h.cmd.Args = append(h.cmd.Args, h.dir)
		h.start(t)
		child, stream := h.pid(t, "child.pid"), h.pid(t, "stream.pid")
		if err := h.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if code := h.wait(t); code != 0 {
			t.Errorf("exit %d, want 0 for a clean stop; stderr:\n%s", code, &h.stderr)
		}
		waitFor(t, "the command to stop", gone(child))
		waitFor(t, "the stream to stop", gone(stream))
	})
}

// SIGKILL gives the helper no chance to clean up.
func TestHelperSIGKILLStopsStream(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		h := newHelper(t, js, holdStream, "",
			"/bin/sh", "-c", `echo $$ > "$1/child.pid"; exec sleep 300`, "sh")
		h.cmd.Args = append(h.cmd.Args, h.dir)
		h.start(t)
		h.pid(t, "child.pid")
		stream := h.pid(t, "stream.pid")
		if err := h.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		h.wait(t)
		waitFor(t, "the stream to stop", gone(stream))
	})
}

// Ctrl-C reaches the whole process group; a command that handles it keeps
// running and must stay observed.
func TestHelperStreamSurvivesCtrlC(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		late := event("Sandbox: cat(41) allow file-read-data /x/late")
		stream := banner + "until [ -e \"$DIR/late\" ]; do sleep 0.05; done\n" + emit(late) + holdStream
		// The helper passes its SIGINT on as well, so the trap may run twice.
		script := `trap ': > "$1/trapped"' INT
echo $$ > "$1/child.pid"
until [ -e "$1/trapped" ]; do sleep 0.05; done
sleep 0.5
: > "$1/late"
until grep -q /x/late "$1/state/svc.jsonl"; do sleep 0.05; done`
		h := newHelper(t, js, stream, "", "/bin/sh", "-c", script, "sh")
		h.cmd.Args = append(h.cmd.Args, h.dir)
		h.start(t)
		h.pid(t, "child.pid")
		if err := syscall.Kill(-h.cmd.Process.Pid, syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		if code := h.wait(t); code != 0 {
			t.Errorf("exit %d, want 0; stderr:\n%s\nrecords %v", code, &h.stderr, h.records(t))
		}
	})
}

func TestHelperRefusesWithoutStream(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		h := newHelper(t, js, "exit 3", "", "/bin/sh", "-c", "echo ran")
		if code := h.run(t); code != 1 {
			t.Errorf("exit %d, want 1", code)
		}
		if !strings.Contains(h.stderr.String(), "refusing to start: log stream ended with status 3") {
			t.Errorf("stderr %q does not say why", &h.stderr)
		}
		if h.stdout.Len() > 0 || len(h.records(t)) > 0 {
			t.Errorf("the command ran: stdout %q, records %v", &h.stdout, h.records(t))
		}
	})
}

func TestHelperRecordsLostStream(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		stream := banner + "until [ -e \"$DIR/started\" ]; do sleep 0.05; done\nexit 3"
		script := `: > "$1/started"
until grep -q stream-lost "$1/state/svc.jsonl"; do sleep 0.05; done
echo done`
		h := newHelper(t, js, stream, "", "/bin/sh", "-c", script, "sh")
		h.cmd.Args = append(h.cmd.Args, h.dir)
		if code := h.run(t); code != 0 || h.stdout.String() != "done\n" {
			t.Errorf("exit %d, stdout %q; the command must keep running", code, &h.stdout)
		}
		want := record{Src: "observe", Op: "stream-lost", Target: "ended with status 3"}
		if got := h.records(t); len(got) != 3 || got[1] != want {
			t.Errorf("records %v, want %v between start and exit", got, want)
		}
		if !strings.Contains(h.stderr.String(), "no longer recorded") {
			t.Errorf("stderr %q has no warning", &h.stderr)
		}
	})
}

// A file size limit of 0 fails every write to the log, as a full disk does.
func TestHelperSurvivesFailedLogWrite(t *testing.T) {
	t.Parallel()
	eachRuntime(t, func(t *testing.T, js string) {
		stream := emit(event("Sandbox: cat(41) allow file-read-data /x/a")) + holdStream
		h := newHelper(t, js, stream, "", "/bin/sh", "-c", "echo ran; exit 5")
		// The stand-in log writes its pid file, so it gets its limit back.
		limited := `trap '' XFSZ; ulimit -S -f 0; exec "$@"`
		writeExec(t, filepath.Join(h.dir, "log"), "#!/bin/sh\n"+stream+"\n")
		h.cmd.Args = append([]string{"/bin/sh", "-c", limited, "sh", js}, h.cmd.Args[1:]...)
		h.cmd.Path = "/bin/sh"
		if code := h.run(t); code != 5 || h.stdout.String() != "ran\n" {
			t.Errorf("exit %d, stdout %q; want 5 and the command's output", code, &h.stdout)
		}
		if n := strings.Count(h.stderr.String(), "the log is incomplete"); n != 1 {
			t.Errorf("%d warnings, want 1; stderr:\n%s", n, &h.stderr)
		}
	})
}

// The helper imports these from srt; the stub has to offer each one.
func TestStubHasTheLibraryFiles(t *testing.T) {
	for _, name := range srtLibrary {
		if _, err := os.Stat(filepath.Join("testdata/srt-stub", name)); err != nil {
			t.Error(fmt.Errorf("the stub lacks a file observe imports: %w", err))
		}
	}
}
