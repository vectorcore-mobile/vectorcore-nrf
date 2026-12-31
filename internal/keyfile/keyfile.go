// Package keyfile reads files with a private key.
package keyfile

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// Read returns the content of path, if other users cannot read or change it. The
// errors never have a part of the file.
func Read(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Of the open file, so that it cannot be changed for another one in between.
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	// If the file is of another user, such as root, its group is how we may read it:
	// that can be so with LoadCredential of systemd.
	bad := os.FileMode(0o077)
	if s, ok := info.Sys().(*syscall.Stat_t); ok && int(s.Uid) != os.Geteuid() {
		bad = 0o037
	}
	if m := info.Mode().Perm(); m&bad != 0 {
		return nil, fmt.Errorf("%s can be read or changed by other users (mode %04o): use chmod 600", path, m)
	}
	return io.ReadAll(io.LimitReader(f, 64<<10))
}
