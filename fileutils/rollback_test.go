package fileutils

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/spf13/afero"
)

func wantFile(t *testing.T, afs afero.Fs, name, want string) {
	t.Helper()
	got, err := afero.ReadFile(afs, name)
	if err != nil || string(got) != want {
		t.Errorf("%s = %q (err %v); want %q", name, got, err, want)
	}
}

func wantGone(t *testing.T, afs afero.Fs, name string) {
	t.Helper()
	if _, err := afs.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s should not exist (err %v)", name, err)
	}
}

func wantNoPartials(t *testing.T, afs afero.Fs, dir string) {
	t.Helper()
	left, err := afero.Glob(afs, dir+"/.vitrine-*")
	if err != nil || len(left) > 0 {
		t.Errorf("partial files left behind: %v (err %v)", left, err)
	}
}

// seedMerge sets up a transfer of /src/d onto a /dst/d that already has files.
func seedMerge(t *testing.T, afs afero.Fs) {
	seed(t, afs, "/src/d/a.txt", "new a")
	seed(t, afs, "/src/d/b.txt", "new b")
	seed(t, afs, "/src/d/sub/c.txt", "new c")
	seed(t, afs, "/dst/d/b.txt", "old b")
	seed(t, afs, "/dst/d/precious.txt", "keep me")
	seed(t, afs, "/dst/d/sub/also.txt", "keep me too")
}

// The data-loss case: a transfer onto an existing folder fails. Everything that
// was there before must survive.
func TestFailedMergeKeepsExistingFolder(t *testing.T) {
	ops := map[string]func(afero.Fs) error{
		"copy": func(f afero.Fs) error {
			return CopyWithProgress(context.Background(), f, "/src/d", "/dst/d", 0o644, 0o755, nil)
		},
		"verified copy": func(f afero.Fs) error {
			return CopyVerified(context.Background(), f, "/src/d", "/dst/d", 0o644, 0o755, nil)
		},
		"move": func(f afero.Fs) error {
			return MoveFileWithProgress(context.Background(), f, "/src/d", "/dst/d", 0o644, 0o755, nil)
		},
		"verified move": func(f afero.Fs) error {
			return MoveFileVerified(context.Background(), f, "/src/d", "/dst/d", 0o644, 0o755, nil)
		},
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			afs := copyFailFs{xdevFs: newXdev(), failName: "/dst/d/sub/c.txt"}
			seedMerge(t, afs)
			if err := op(afs); err == nil {
				t.Fatal("expected an error")
			}
			wantFile(t, afs, "/dst/d/precious.txt", "keep me")
			wantFile(t, afs, "/dst/d/sub/also.txt", "keep me too")
			wantGone(t, afs, "/dst/d/a.txt") // added by the failed transfer
			wantFile(t, afs, "/src/d/a.txt", "new a")
			wantFile(t, afs, "/src/d/b.txt", "new b")
			wantNoPartials(t, afs, "/dst/d")
		})
	}
}

func TestCanceledMergeKeepsExistingFiles(t *testing.T) {
	afs := newXdev()
	seed(t, afs, "/src/d/b.txt", "new b")
	seed(t, afs, "/dst/d/b.txt", "old b")
	seed(t, afs, "/dst/d/precious.txt", "keep me")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	made := &created{}
	err := copyFile(ctx, afs, "/src/d/b.txt", "/dst/d/b.txt", 0o644, 0o755, nopProgress{}, made)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
	err = MoveFileWithProgress(ctx, afs, "/src/d", "/dst/d", 0o644, 0o755, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
	wantFile(t, afs, "/dst/d/b.txt", "old b")
	wantFile(t, afs, "/dst/d/precious.txt", "keep me")
	wantNoPartials(t, afs, "/dst/d")
}

func TestMergeReplacesAndKeeps(t *testing.T) {
	afs := newXdev()
	seedMerge(t, afs)
	// Verified: files that were only at the destination must not count as a
	// mismatch.
	if err := MoveFileVerified(context.Background(), afs, "/src/d", "/dst/d", 0o644, 0o755, nil); err != nil {
		t.Fatalf("merge: %v", err)
	}
	wantFile(t, afs, "/dst/d/a.txt", "new a")
	wantFile(t, afs, "/dst/d/b.txt", "new b")
	wantFile(t, afs, "/dst/d/sub/c.txt", "new c")
	wantFile(t, afs, "/dst/d/precious.txt", "keep me")
	wantNoPartials(t, afs, "/dst/d")
	wantGone(t, afs, "/src/d")
}

// A replaced file stays whole when the write that should replace it fails.
func TestFailedReplaceKeepsOldFile(t *testing.T) {
	afs := copyFailFs{xdevFs: newXdev(), failName: partialPath("/dst/b.txt")}
	seed(t, afs, "/src/b.txt", "new b")
	seed(t, afs, "/dst/b.txt", "old b")
	if err := MoveFile(afs, "/src/b.txt", "/dst/b.txt", 0o644, 0o755); err == nil {
		t.Fatal("expected an error")
	}
	wantFile(t, afs, "/dst/b.txt", "old b")
	wantFile(t, afs, "/src/b.txt", "new b")
}

func TestFolderInTheWayOfFile(t *testing.T) {
	afs := newXdev()
	seed(t, afs, "/src/x", "file")
	seed(t, afs, "/dst/x/keep.txt", "keep me")
	if err := MoveFile(afs, "/src/x", "/dst/x", 0o644, 0o755); err == nil {
		t.Fatal("expected an error")
	}
	wantFile(t, afs, "/dst/x/keep.txt", "keep me")
}

// Without a real filesystem behind it a link can't be recreated. A move must
// then keep the source rather than drop the link.
func TestLinkNeedsRealFilesystem(t *testing.T) {
	if _, ok := osPath(afero.NewMemMapFs(), "/a", "/"); ok {
		t.Error("an in-memory filesystem has no real path")
	}
	other := afero.NewBasePathFs(afero.NewMemMapFs(), "/definitely/not/here")
	if _, ok := osPath(other, "/a", "/"); ok {
		t.Error("a scoped in-memory filesystem has no real path")
	}
}
