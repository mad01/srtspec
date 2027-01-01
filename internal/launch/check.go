package launch

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/mad01/srtspec/internal/layers"
)

// accessWriteSearch asks access(2) for write and search permission, what
// creating an entry in a directory takes.
const accessWriteSearch = 0x2 | 0x1

// CheckSrt reports whether a launch from this environment finds srt.
func CheckSrt(home string, env map[string]string) error {
	_, err := findSrt(home, launchEnv(home, env))
	return err
}

// CheckRuntime reports whether a launch from this environment has a
// JavaScript runtime for srt. It picks the runtime the way Plan does, and
// for node also looks for the binary: Plan leaves that to srt's npm wrapper.
func CheckRuntime(home string, env map[string]string) error {
	env = launchEnv(home, env)
	srt, err := findSrt(home, env)
	if err != nil {
		return err
	}
	rt, err := pickRuntime(home, env, srt, "a process")
	if err != nil {
		return err
	}
	if rt.name != "node" {
		return nil
	}
	if _, ok := lookPath("node", env["PATH"]); !ok {
		return missing("srt would run under node, but there is no node on PATH; " +
			"install bun or node with mise")
	}
	return nil
}

// CheckLibrary reports whether the srt a launch from this environment uses
// has the library files observe imports.
func CheckLibrary(home string, env map[string]string) error {
	env = launchEnv(home, env)
	srt, err := findSrt(home, env)
	if err != nil {
		return err
	}
	_, err = srtPackage(findSrtCLI(srt, env), srt)
	return err
}

// CheckMergedDir reports whether a launch could write its merged copy,
// without writing one. A directory that is not there yet passes when the
// launch could create it.
func CheckMergedDir(home string) error {
	dir := mergedDir(home)
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		parent := layers.Dir(home)
		if err := syscall.Access(parent, accessWriteSearch); err != nil {
			return fmt.Errorf("cannot create %s: %s is not writable: %w", dir, parent, err)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory; move it away", dir)
	}
	// A launch sets the directory to mode 700 first, so the mode it has now
	// does not matter, but only its owner may do that.
	st, ok := info.Sys().(*syscall.Stat_t)
	if euid := os.Geteuid(); ok && euid != 0 && int(st.Uid) != euid {
		return fmt.Errorf("%s belongs to uid %d, not to you (uid %d); a launch cannot write there",
			dir, st.Uid, euid)
	}
	return nil
}
