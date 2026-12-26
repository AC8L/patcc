package lockfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSecondAcquireFailsUntilRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not", "yet", "there.lock")
	release, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for range 2 { // a refusal takes nothing from the holder
		if _, err := Acquire(path); !errors.Is(err, ErrLocked) {
			t.Fatalf("a second Acquire gave %v, want ErrLocked", err)
		}
	}

	release()
	again, err := Acquire(path)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	defer again()
	release() // a second time, which must not take the lock from the next holder
	if _, err := Acquire(path); !errors.Is(err, ErrLocked) {
		t.Errorf("after releasing twice: %v, want ErrLocked", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the file: %v", err)
	}
}

func TestAcquireOfWhatCannotBeAFile(t *testing.T) {
	_, err := Acquire(t.TempDir())
	if err == nil || errors.Is(err, ErrLocked) {
		t.Errorf("Acquire of a folder gave %v, want an error other than ErrLocked", err)
	}
}
