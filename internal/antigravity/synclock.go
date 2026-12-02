package antigravity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agy-dc-ai/internal/config"
)

// syncMu serializes ApplySync/RemoveSync within this process: HTTP handlers
// and CLI code paths can run concurrently in the same gateway process, and
// flock alone would NOT exclude two goroutines of one process (the lock is
// per open-file-description, and the goroutines would each open the file).
var syncMu sync.Mutex

const (
	// syncLockName is the advisory lock file guarding read-modify-write cycles
	// on Antigravity settings surfaces. It lives in agy-dc-ai's OWN config dir,
	// never inside Antigravity's directories.
	syncLockName = "settings-sync.lock"
	// syncLockTimeout bounds how long we wait for a peer process to finish its
	// read-modify-write cycle before giving up with an error.
	syncLockTimeout = 10 * time.Second
	syncLockRetry   = 50 * time.Millisecond
)

var errLockTimeout = errors.New("timed out waiting for another agy-dc-ai process to finish syncing settings")

// lockSyncSettings acquires the cross-process advisory lock covering ALL
// settings surfaces (CLI settings.json, IDE settings.json, env hook / shell
// RCs). Callers must hold syncMu. The OS releases the lock automatically when
// the holding process exits (including crashes), so a leftover lock file on
// disk is never stale — no stale-timeout heuristics are needed.
//
// Antigravity itself does not take this lock, but each surface re-reads its
// file under the lock immediately before rewriting, keeping the read→rename
// window in which a concurrent user edit could be lost as small as possible.
func lockSyncSettings() (func(), error) {
	dir, err := config.DefaultConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve lock dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create lock dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, syncLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open settings sync lock: %w", err)
	}
	if err := lockFileExclusive(f, syncLockTimeout); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("acquire settings sync lock: %w", err)
	}
	return func() {
		_ = unlockFile(f)
		_ = f.Close()
	}, nil
}
