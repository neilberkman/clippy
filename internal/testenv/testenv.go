// Package testenv keeps the tests away from the clipboard, configuration and
// temporary files of the person running them.
package testenv

import (
	"os"
	"path/filepath"

	"github.com/neilberkman/clippy/pkg/clipboard"
)

// Isolate gives this process, and every program it starts, a pasteboard, a
// home directory and a temporary directory of their own. The system clipboard
// is shared with every other program on the machine, and through Universal
// Clipboard with other machines, so a test that used it could read what
// something else copied a moment earlier. Call the returned function once the
// tests have run.
func Isolate() func() {
	root, err := os.MkdirTemp("", "clippytest-")
	if err != nil {
		panic("could not create a directory for the tests: " + err.Error())
	}
	env := map[string]string{
		clipboard.PasteboardEnv: filepath.Base(root),
		"HOME":                  filepath.Join(root, "home"),
		"TMPDIR":                filepath.Join(root, "tmp"),
	}
	for _, name := range []string{"HOME", "TMPDIR"} {
		if err := os.Mkdir(env[name], 0o700); err != nil {
			panic("could not create a directory for the tests: " + err.Error())
		}
	}
	for name, value := range env {
		if err := os.Setenv(name, value); err != nil {
			panic("could not set " + name + " for the tests: " + err.Error())
		}
	}
	return func() {
		clipboard.ReleasePasteboard()
		_ = os.RemoveAll(root)
	}
}
