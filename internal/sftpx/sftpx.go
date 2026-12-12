// Package sftpx holds SFTP helpers shared by the file uploader and the file
// manager.
package sftpx

import (
	"crypto/rand"
	"encoding/hex"
	"path"

	"github.com/pkg/sftp"
)

// TempName returns a hidden temporary name next to dest. It does not embed
// the destination name, so long file names stay within name limits.
func TempName(dest string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return path.Join(path.Dir(dest), ".sshcab-"+hex.EncodeToString(b)+".part")
}

// Replace moves tmp to dest. With overwrite, an existing dest is replaced;
// the old file is kept until the new one is in place, so a failure never
// leaves neither file.
func Replace(sc *sftp.Client, tmp, dest string, overwrite bool) error {
	if overwrite {
		if _, ok := sc.HasExtension("posix-rename@openssh.com"); ok {
			return sc.PosixRename(tmp, dest) // atomic replace
		}
	}
	err := sc.Rename(tmp, dest) // plain SFTP rename never replaces
	if err == nil || !overwrite {
		return err
	}
	if _, serr := sc.Lstat(dest); serr != nil {
		return err // dest does not exist: the rename failed for another reason
	}
	backup := TempName(dest)
	if berr := sc.Rename(dest, backup); berr != nil {
		return berr
	}
	if err := sc.Rename(tmp, dest); err != nil {
		_ = sc.Rename(backup, dest)
		return err
	}
	_ = sc.Remove(backup)
	return nil
}
