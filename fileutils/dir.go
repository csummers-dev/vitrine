package fileutils

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/spf13/afero"
)

// CopyDir copies a directory from source to dest and all of its
// sub-directories. It doesn't stop on a per-file error (collects + joins them);
// it DOES stop promptly on context cancellation. On an error it removes what it
// had created. Returns an error if any.
func CopyDir(afs afero.Fs, source, dest string, fileMode, dirMode fs.FileMode) error {
	made := &created{}
	err := copyDir(context.Background(), afs, source, dest, fileMode, dirMode, nopProgress{}, made)
	if err != nil {
		made.undo(afs)
	}
	return err
}

func copyDir(ctx context.Context, afs afero.Fs, source, dest string, fileMode, dirMode fs.FileMode, p Progress, made *created) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	// Get properties of source.
	srcinfo, err := afs.Stat(source)
	if err != nil {
		return fmt.Errorf("stat dir %q: %w", source, err)
	}

	// Create the destination directory, preserving the source's permission
	// bits. Mask to .Perm() (the low permission bits) so the os.ModeDir / type
	// bits are never handed to MkdirAll — some filesystems reject a mode that
	// carries them.
	_, statErr := lstat(afs, dest)
	if err = afs.MkdirAll(dest, srcinfo.Mode().Perm()); err != nil {
		return fmt.Errorf("mkdir %q: %w", dest, err)
	}
	if errors.Is(statErr, fs.ErrNotExist) {
		made.add(dest)
	}

	dir, err := afs.Open(source)
	if err != nil {
		return fmt.Errorf("open dir %q: %w", source, err)
	}
	obs, err := dir.Readdir(-1)
	_ = dir.Close()
	if err != nil {
		return fmt.Errorf("read dir %q: %w", source, err)
	}

	var errs []error

	for _, obj := range obs {
		// Bail promptly on cancellation rather than attempting every remaining
		// child (the partial destination is cleaned up by the caller — e.g.
		// MoveFileWithProgress removes it and leaves the source intact).
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}

		fsource := source + "/" + obj.Name()
		fdest := dest + "/" + obj.Name()

		switch mode := obj.Mode(); {
		case obj.IsDir():
			// Create sub-directories, recursively.
			err = copyDir(ctx, afs, fsource, fdest, fileMode, dirMode, p, made)
		case mode&fs.ModeSymlink != 0 && !pointsToFile(afs, fsource):
			// A link to a folder, or one whose target is gone (a leftover
			// mysql.sock, say): copy the link itself. A link to a file is
			// followed below and its content copied.
			err = copySymlink(afs, fsource, fdest, made)
		case mode&(fs.ModeSocket|fs.ModeNamedPipe|fs.ModeDevice) != 0:
			// Sockets, pipes and devices hold no data to copy, and opening a
			// pipe would block forever. Whatever made them makes them again.
			continue
		default:
			// Perform the file copy.
			err = copyFile(ctx, afs, fsource, fdest, fileMode, dirMode, p, made)
		}
		if err != nil {
			// A cancellation aborts the whole tree immediately; an ordinary
			// per-file error is collected so the copy makes maximum progress.
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			errs = append(errs, err)
		}
	}

	// errors.Join returns nil when errs is empty, and preserves each wrapped
	// child error (op + path + errno) for diagnosis.
	return errors.Join(errs...)
}
