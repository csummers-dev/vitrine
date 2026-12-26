//go:build !windows

package fileutils

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/spf13/afero"
)

// A leftover link (mysql.sock -> gone) and a live socket used to fail the whole
// move.
func TestCopyLinksAndSockets(t *testing.T) {
	// Not t.TempDir: a socket path has a length limit.
	root, err := os.MkdirTemp("", "vt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	afs := afero.NewBasePathFs(afero.NewOsFs(), root)
	seed(t, afs, "/src/d/data.txt", "data")
	seed(t, afs, "/src/d/sub/f.txt", "f")
	for name, target := range map[string]string{
		"mysql.sock": "/var/run/nowhere/mysqld.sock",
		"dir-link":   "sub",
		"file-link":  "data.txt",
	} {
		if err := os.Symlink(target, filepath.Join(root, "src/d", name)); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("unix", filepath.Join(root, "src/d/live.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := syscall.Mkfifo(filepath.Join(root, "src/d/pipe"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CopyVerified(context.Background(), afs, "/src/d", "/dst/d", 0o644, 0o755, nil); err != nil {
		t.Fatalf("copy: %v", err)
	}
	wantFile(t, afs, "/dst/d/data.txt", "data")
	wantFile(t, afs, "/dst/d/file-link", "data")
	wantFile(t, afs, "/dst/d/dir-link/f.txt", "f")
	if got, err := os.Readlink(filepath.Join(root, "dst/d/mysql.sock")); err != nil || got != "/var/run/nowhere/mysqld.sock" {
		t.Errorf("broken link = %q (err %v)", got, err)
	}
	if got, _ := os.Readlink(filepath.Join(root, "dst/d/dir-link")); got != "sub" {
		t.Errorf("folder link = %q, want sub", got)
	}
	wantGone(t, afs, "/dst/d/live.sock")
	wantGone(t, afs, "/dst/d/pipe")

	// Again, on top of the first copy: links are replaced, not tripped over.
	if err := Copy(afs, "/src/d", "/dst/d", 0o644, 0o755); err != nil {
		t.Fatalf("second copy: %v", err)
	}
	wantNoPartials(t, afs, "/dst/d")
}
