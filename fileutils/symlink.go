package fileutils

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"

	"github.com/spf13/afero"
)

var errNoSymlinks = errors.New("this filesystem can't copy links")

// lstat is Stat without following a final symlink, where the filesystem
// supports it.
func lstat(afs afero.Fs, name string) (fs.FileInfo, error) {
	if l, ok := afs.(afero.Lstater); ok {
		info, _, err := l.LstatIfPossible(name)
		return info, err
	}
	return afs.Stat(name)
}

// pointsToFile reports whether following name ends at a regular file.
func pointsToFile(afs afero.Fs, name string) bool {
	info, err := afs.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// osPath returns name's path on the real filesystem. ok is false when afs isn't
// backed by it (an in-memory filesystem). dir must be an existing folder that
// is name or holds it; it's how that is checked.
func osPath(afs afero.Fs, name, dir string) (string, bool) {
	var full func(string) string
	switch v := afs.(type) {
	case *afero.BasePathFs:
		full = func(p string) string { return afero.FullBaseFsPath(v, p) }
	case *afero.OsFs:
		full = func(p string) string { return p }
	default:
		return "", false
	}
	a, err := afs.Stat(dir)
	if err != nil {
		return "", false
	}
	b, err := os.Stat(full(dir))
	if err != nil || !os.SameFile(a, b) {
		return "", false
	}
	return full(name), true
}

// copySymlink makes dest a link with the same target text as source, like mv
// does. It goes around afero because BasePathFs rewrites the target. The link
// gives no access that source didn't already give.
func copySymlink(afs afero.Fs, source, dest string, made *created) error {
	from, ok1 := osPath(afs, source, path.Dir(source))
	to, ok2 := osPath(afs, dest, path.Dir(dest))
	if !ok1 || !ok2 {
		return fmt.Errorf("copy link %q: %w", source, errNoSymlinks)
	}
	target, err := os.Readlink(from)
	if err != nil {
		return fmt.Errorf("read link %q: %w", source, err)
	}
	if _, err = os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
		if err = os.Symlink(target, to); err != nil {
			return fmt.Errorf("create link %q: %w", dest, err)
		}
		made.add(dest)
		return nil
	}
	// Something is there already: replace it in one step, or not at all.
	tmp, tmpOS := partialPath(dest), partialPath(to)
	_ = afs.Remove(tmp)
	if err = os.Symlink(target, tmpOS); err != nil {
		return fmt.Errorf("create link %q: %w", dest, err)
	}
	if err = os.Rename(tmpOS, to); err != nil {
		_ = os.Remove(tmpOS)
		return fmt.Errorf("replace %q: %w", dest, err)
	}
	return nil
}
