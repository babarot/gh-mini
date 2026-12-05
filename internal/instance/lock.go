package instance

import (
	"os"
	"path/filepath"
	"strconv"
)

// Lock waits until no other gh-mini looks for or starts a server on port,
// and keeps others waiting until unlock is called or this process ends:
// two typed at once would otherwise both find none and start one each.
// dir is Dir, which the lock is kept beside.
func Lock(dir string, port int) (unlock func(), err error) {
	locks := filepath.Join(filepath.Dir(dir), "locks")
	if err := os.MkdirAll(locks, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(locks, strconv.Itoa(port)+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	// Closing the file lets go of the lock
	return func() { f.Close() }, nil
}
