package usagetree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func osReadDir(root string) ReadDirFunc {
	return func(dir string) ([]fs.FileInfo, error) {
		f, err := os.Open(filepath.Join(root, dir))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return f.Readdir(-1)
	}
}

// The parallel walk has to give exactly the tree the plain one gives.
func TestParallelWalkBuildsTheSameTree(t *testing.T) {
	root := t.TempDir()
	for i := range 30 {
		for j := range 5 {
			dir := filepath.Join(root, fmt.Sprintf("d%02d", i), fmt.Sprintf("s%d", j))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "f.mkv"), make([]byte, 10*i+j+1), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	plain := func(r string, fn filepath.WalkFunc) error {
		return filepath.Walk(filepath.Join(root, r), func(p string, i fs.FileInfo, err error) error {
			rel := strings.TrimPrefix(p, root)
			if rel == "" {
				rel = "/"
			}
			return fn(rel, i, err)
		})
	}
	opts := Options{Depth: 2, SkipDir: func(n string) bool { return n == "d07" }}
	want, err := Build(plain, "/", opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, workers := range []int{1, 8} {
		got, err := Build(ParallelWalk(osReadDir(root), workers), "/", opts)
		if err != nil {
			t.Fatal(err)
		}
		if got.Root.Size != want.Root.Size || got.Root.Files != want.Root.Files ||
			len(got.Root.Children) != len(want.Root.Children) {
			t.Fatalf("%d workers: root %+v, want %+v", workers, got.Root, want.Root)
		}
		for i, w := range want.Root.Children {
			g := got.Root.Children[i]
			if g.Name != w.Name || g.Size != w.Size || len(g.Children) != len(w.Children) {
				t.Errorf("%d workers: child %d = %+v, want %+v", workers, i, g, w)
			}
		}
		for i, w := range want.Largest {
			if got.Largest[i].Path != w.Path {
				t.Errorf("%d workers: largest %d = %s, want %s", workers, i, got.Largest[i].Path, w.Path)
			}
		}
	}
}

type fakeDir struct {
	fs.FileInfo
	name string
}

func (d fakeDir) Name() string { return d.name }
func (d fakeDir) IsDir() bool  { return true }

func TestParallelWalkReadsTogetherWithinTheLimit(t *testing.T) {
	var mu sync.Mutex
	var now, most int
	count := func(change int) {
		mu.Lock()
		defer mu.Unlock()
		now += change
		most = max(most, now)
	}
	read := func(dir string) ([]fs.FileInfo, error) {
		if dir != "/" {
			count(1)
			time.Sleep(5 * time.Millisecond)
			count(-1)
			return nil, nil
		}
		var out []fs.FileInfo
		for i := range 20 {
			out = append(out, fakeDir{name: fmt.Sprint(i)})
		}
		return out, nil
	}
	if err := ParallelWalk(read, 4)("/", func(string, fs.FileInfo, error) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if most < 2 || most > 4 {
		t.Errorf("read %d folders at once, want 2 to 4", most)
	}
}

func TestParallelWalkErrors(t *testing.T) {
	boom := errors.New("boom")
	read := func(dir string) ([]fs.FileInfo, error) {
		if dir == "/" {
			return []fs.FileInfo{fakeDir{name: "bad"}, fakeDir{name: "ok"}}, nil
		}
		if dir == "/bad" {
			return nil, fs.ErrPermission
		}
		return nil, nil
	}
	// An unreadable folder reaches fn and doesn't stop the rest.
	var denied, ok bool
	err := ParallelWalk(read, 2)("/", func(p string, _ fs.FileInfo, err error) error {
		denied = denied || (p == "/bad" && errors.Is(err, fs.ErrPermission))
		ok = ok || p == "/ok"
		return nil
	})
	if err != nil || !denied || !ok {
		t.Errorf("err %v, denied %v, ok %v", err, denied, ok)
	}
	// An error from fn ends the walk.
	err = ParallelWalk(read, 2)("/", func(string, fs.FileInfo, error) error { return boom })
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
}
