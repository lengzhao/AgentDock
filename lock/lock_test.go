package lock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExclusiveAcrossHandover(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.lock")
	var first os.FileInfo
	for range 3 {
		release, err := Acquire(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if first != nil && !os.SameFile(first, info) {
			t.Fatal("lock inode changed")
		}
		first = info
		if other, err := Acquire(path); !errors.Is(err, ErrAlreadyRunning) {
			if other != nil {
				other()
			}
			t.Fatal("second instance was not excluded", err)
		}
		release()
		if info, err = os.Stat(path); err != nil || !os.SameFile(first, info) || info.Size() != 0 {
			t.Fatal("lock handover", err)
		}
	}
}
