package fileutils

import (
	"context"
	"io/fs"
	"os"
	"path"

	"github.com/spf13/afero"
)

// Progress receives copy progress for a transfer. Methods are called from the
// goroutine performing the copy. A nil Progress is normalized to a no-op at the
// public entry points, so internal helpers can assume it's non-nil.
//
// The interface is intentionally structural: *jobs.Job satisfies it, so the job
// layer passes a job straight in without fileutils importing jobs.
type Progress interface {
	// AddBytes reports n freshly-written bytes.
	AddBytes(n int64)
	// StartFile marks the file now being copied (base name + destination).
	StartFile(name, to string)
	// FinishFile marks the current file as fully copied.
	FinishFile()
}

type nopProgress struct{}

func (nopProgress) AddBytes(int64)           {}
func (nopProgress) StartFile(string, string) {}
func (nopProgress) FinishFile()              {}

// Copy copies a file or folder from one place to another.
func Copy(afs afero.Fs, src, dst string, fileMode, dirMode fs.FileMode) error {
	return CopyWithProgress(context.Background(), afs, src, dst, fileMode, dirMode, nil)
}

// CopyWithProgress is Copy with cancellation + progress reporting. ctx is
// checked between chunks and files so a large copy aborts promptly on cancel;
// p (may be nil) receives byte + per-file progress.
//
// When dst already exists the copy MERGES into it: same-named files are
// replaced, everything else is kept. On any error — including cancellation —
// only what this copy created is removed again, so a folder that was already
// there never loses its contents.
func CopyWithProgress(ctx context.Context, afs afero.Fs, src, dst string, fileMode, dirMode fs.FileMode, p Progress) error {
	made := &created{}
	if err := copyTree(ctx, afs, src, dst, fileMode, dirMode, p, made); err != nil {
		made.undo(afs)
		return err
	}
	return nil
}

// CopyVerified is CopyWithProgress followed by an integrity check (Verify). On
// a mismatch the new copy is removed and ErrVerifyMismatch returned.
func CopyVerified(ctx context.Context, afs afero.Fs, src, dst string, fileMode, dirMode fs.FileMode, p Progress) error {
	made := &created{}
	err := copyTree(ctx, afs, src, dst, fileMode, dirMode, p, made)
	if err == nil {
		err = Verify(afs, src, dst)
	}
	if err != nil {
		made.undo(afs)
	}
	return err
}

// created records, in order, the files and folders a copy added, so a failed
// copy can take back exactly those and nothing that was there before.
type created struct{ paths []string }

func (c *created) add(p string) { c.paths = append(c.paths, p) }

// undo removes the recorded paths, newest first (children before their
// folder). Remove, not RemoveAll: a folder that something else has written to
// since stays.
func (c *created) undo(afs afero.Fs) {
	for i := len(c.paths) - 1; i >= 0; i-- {
		_ = afs.Remove(c.paths[i])
	}
	c.paths = nil
}

func copyTree(ctx context.Context, afs afero.Fs, src, dst string, fileMode, dirMode fs.FileMode, p Progress, made *created) error {
	if p == nil {
		p = nopProgress{}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if src = path.Clean("/" + src); src == "" {
		return os.ErrNotExist
	}
	if dst = path.Clean("/" + dst); dst == "" {
		return os.ErrNotExist
	}
	if src == "/" || dst == "/" {
		// Prohibit copying from or to the virtual root directory.
		return os.ErrInvalid
	}
	if dst == src {
		return os.ErrInvalid
	}

	info, err := afs.Stat(src)
	if err != nil {
		// A link whose target is gone can't be followed, but it can be copied.
		if li, lerr := lstat(afs, src); lerr == nil && li.Mode()&fs.ModeSymlink != 0 {
			return copySymlink(afs, src, dst, made)
		}
		return err
	}
	if info.IsDir() {
		return copyDir(ctx, afs, src, dst, fileMode, dirMode, p, made)
	}
	return copyFile(ctx, afs, src, dst, fileMode, dirMode, p, made)
}

// CountBytes walks src and returns the total size + count of regular files —
// the denominator for a transfer's progress percentage. Directories, symlinks,
// and devices are skipped (only real bytes-to-copy are counted).
func CountBytes(afs afero.Fs, src string) (bytes int64, files int, err error) {
	werr := afero.Walk(afs, src, func(_ string, info fs.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		bytes += info.Size()
		files++
		return nil
	})
	return bytes, files, werr
}
