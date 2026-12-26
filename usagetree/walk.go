package usagetree

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"sync"
)

// ReadDirFunc lists a folder's entries, without following links.
type ReadDirFunc func(dir string) ([]fs.FileInfo, error)

// ParallelWalk returns a WalkFunc that reads up to workers folders at once. On
// a big library nearly all of the time goes into waiting for the disks, so
// asking for several folders together is much faster than one by one.
//
// fn is never called concurrently, and always for a folder before anything in
// it. Otherwise the order is unspecified. An unreadable folder is reported to
// fn like filepath.Walk does. filepath.SkipDir is understood for folders only.
func ParallelWalk(readDir ReadDirFunc, workers int) WalkFunc {
	return func(root string, fn filepath.WalkFunc) error {
		w := &walker{readDir: readDir, fn: fn, slots: make(chan struct{}, max(workers-1, 0))}
		w.dir(root, nil)
		w.wg.Wait()
		return w.err
	}
}

type walker struct {
	readDir ReadDirFunc
	fn      filepath.WalkFunc
	slots   chan struct{} // extra goroutines besides the caller's
	wg      sync.WaitGroup

	mu  sync.Mutex // guards err and calls to fn
	err error
}

// visit calls fn and reports whether to go into the entry.
func (w *walker) visit(p string, info fs.FileInfo, err error) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return false
	}
	switch e := w.fn(p, info, err); {
	case e == nil:
		return true
	case errors.Is(e, filepath.SkipDir):
		return false
	default:
		w.err = e
		return false
	}
}

func (w *walker) dir(p string, info fs.FileInfo) {
	entries, err := w.readDir(p)
	if err != nil {
		w.visit(p, info, err)
		return
	}
	for _, e := range entries {
		child := path.Join(p, e.Name())
		if !w.visit(child, e, nil) || !e.IsDir() {
			continue
		}
		select {
		case w.slots <- struct{}{}:
			w.wg.Add(1)
			go func() {
				defer func() { <-w.slots; w.wg.Done() }()
				w.dir(child, e)
			}()
		default:
			w.dir(child, e)
		}
	}
}
