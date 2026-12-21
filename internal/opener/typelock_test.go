//go:build unix

package opener

import (
	"testing"
	"time"
)

func TestLockTypingSerialises(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	old := typingLockWait
	typingLockWait = 200 * time.Millisecond
	defer func() { typingLockWait = old }()

	unlock, err := lockTyping()
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if _, err := lockTyping(); err == nil {
		t.Fatal("second lock succeeded while the first was held")
	}
	unlock()
	unlock2, err := lockTyping()
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	unlock2()
}

func TestLockTypingWaitsForRelease(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	unlock, err := lockTyping()
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(150 * time.Millisecond); unlock() }()
	start := time.Now()
	unlock2, err := lockTyping()
	if err != nil {
		t.Fatalf("waiting lock: %v", err)
	}
	unlock2()
	if time.Since(start) < 100*time.Millisecond {
		t.Fatal("second lock did not wait for the first")
	}
}
