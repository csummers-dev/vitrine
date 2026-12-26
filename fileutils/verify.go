package fileutils

import (
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/cespare/xxhash/v2"
	"github.com/spf13/afero"
)

// ErrVerifyMismatch is returned by Verify (and MoveFileVerified) when a freshly
// copied destination does not byte-for-byte match its source — the opt-in
// integrity check for transfers (2.4.0 Stage 4). The caller keeps the source and
// reports it; nothing is lost.
var ErrVerifyMismatch = errors.New("integrity check failed: the copy does not match the source")

// fileHash is the xxhash64 of one file's content.
func fileHash(afs afero.Fs, name string) (uint64, error) {
	f, err := afs.Open(name)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	h := xxhash.New()
	if _, err = io.Copy(h, f); err != nil {
		return 0, err
	}
	return h.Sum64(), nil
}

// Verify returns nil when every regular file under a (or a itself) has a
// byte-identical counterpart at the same place under b, and ErrVerifyMismatch
// when one is missing or differs. Extra files under b are fine: a copy merged
// into a folder that already existed has them. Symlinks and devices carry no
// bytes and are skipped, matching CountBytes. A read error on either side
// surfaces as that error (treated as a verification failure by callers, who
// keep the source). It re-reads both sides in full — that's the cost of an
// integrity check — so it's only invoked when verification is opted in.
func Verify(afs afero.Fs, a, b string) error {
	return afero.Walk(afs, a, func(p string, info fs.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		other := b + filepath.ToSlash(strings.TrimPrefix(p, a))
		oi, err := afs.Stat(other)
		if errors.Is(err, fs.ErrNotExist) {
			return ErrVerifyMismatch
		}
		if err != nil {
			return err
		}
		if oi.Size() != info.Size() {
			return ErrVerifyMismatch
		}
		ha, err := fileHash(afs, p)
		if err != nil {
			return err
		}
		hb, err := fileHash(afs, other)
		if err != nil {
			return err
		}
		if ha != hb {
			return ErrVerifyMismatch
		}
		return nil
	})
}
