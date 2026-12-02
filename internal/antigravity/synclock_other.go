//go:build !unix && !windows

package antigravity

import (
	"os"
	"time"
)

// Fallback for platforms without flock/LockFileEx support (e.g. plan9, js).
// The in-process syncMu still serializes ApplySync/RemoveSync there.
func lockFileExclusive(f *os.File, timeout time.Duration) error { return nil }

func unlockFile(f *os.File) error { return nil }
