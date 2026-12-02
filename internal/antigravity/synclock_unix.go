//go:build unix

package antigravity

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// lockFileExclusive takes an exclusive advisory flock, retrying until the
// timeout expires. The kernel drops the lock when the process exits, even on
// crash, so lock files never go stale.
func lockFileExclusive(f *os.File, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		if time.Now().After(deadline) {
			return errLockTimeout
		}
		time.Sleep(syncLockRetry)
	}
}

func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
