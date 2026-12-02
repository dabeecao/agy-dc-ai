//go:build windows

package antigravity

import (
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Windows advisory locking via LockFileEx (kernel32), stdlib syscall only —
// keeps the repo zero-dependency. Like flock, the OS releases the lock when
// the owning process exits or the handle closes, so crashes never leave a
// stale lock.
var (
	modkernel32      = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = modkernel32.NewProc("LockFileEx")
	procUnlockFileEx = modkernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	// ERROR_LOCK_VIOLATION: byte range already locked by another process.
	errLockViolation = syscall.Errno(33)
	// ERROR_IO_PENDING can surface if the handle is ever overlapped.
	errIOPending = syscall.Errno(997)
)

func lockFileExclusive(f *os.File, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	overlapped := new(syscall.Overlapped)
	for {
		r1, _, err := procLockFileEx.Call(
			f.Fd(),
			uintptr(lockfileExclusiveLock|lockfileFailImmediately),
			0,
			1, 0, // lock 1 byte at offset 0
			uintptr(unsafe.Pointer(overlapped)),
		)
		if r1 != 0 {
			return nil
		}
		if !errors.Is(err, errLockViolation) && !errors.Is(err, errIOPending) {
			return err
		}
		if time.Now().After(deadline) {
			return errLockTimeout
		}
		time.Sleep(syncLockRetry)
	}
}

func unlockFile(f *os.File) error {
	overlapped := new(syscall.Overlapped)
	r1, _, err := procUnlockFileEx.Call(
		f.Fd(),
		0,
		1, 0,
		uintptr(unsafe.Pointer(overlapped)),
	)
	if r1 == 0 {
		return err
	}
	return nil
}
