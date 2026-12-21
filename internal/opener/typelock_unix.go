//go:build unix

package opener

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// typingLockWait is how long a launch waits for another one to finish typing.
var typingLockWait = 30 * time.Second

// lockTyping serialises the AppleScript flows that type a command into a new
// terminal tab. Two launches typing at once interleave their keystrokes (one
// tab gets "…/lbaton:workercd '…'" and the other nothing), so every LTS
// process takes this lock before opening a tab and holds it until the typing
// is done. The lock is released automatically if the process dies.
func lockTyping() (func(), error) {
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "lts-terminal-typing.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, nil // no lock file: keep the old, unserialised behaviour
	}
	deadline := time.Now().Add(typingLockWait)
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("another LTS launch is still typing into the terminal; try again")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
