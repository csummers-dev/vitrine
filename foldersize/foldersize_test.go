package foldersize

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/afero"

	"github.com/csummers-dev/vitrine/v4/events"
)

func seed(t *testing.T, afs afero.Fs, name, content string) {
	t.Helper()
	if err := afero.WriteFile(afs, name, []byte(content), 0o644); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
}

func TestSizeSumsTreeAndExcludesTrash(t *testing.T) {
	c := New()
	defer c.Close()
	fs := afero.NewMemMapFs()
	seed(t, fs, "/a.txt", "12345")          // 5
	seed(t, fs, "/sub/b.txt", "678")        // 3
	seed(t, fs, "/.trash/junk", "01234567") // 8 — must NOT be counted

	got, at, err := c.Size(t.Context(), 1, fs, "/")
	if err != nil {
		t.Fatalf("Size: %v", err)
	}
	if got != 8 {
		t.Errorf("size = %d, want 8 (trash excluded)", got)
	}
	if at.IsZero() {
		t.Error("computedAt should be set")
	}
}

func TestSizeRejectsNonDir(t *testing.T) {
	c := New()
	defer c.Close()
	fs := afero.NewMemMapFs()
	seed(t, fs, "/file.txt", "x")
	if _, _, err := c.Size(t.Context(), 1, fs, "/file.txt"); err != ErrNotDir {
		t.Errorf("want ErrNotDir for a file, got %v", err)
	}
}

func TestSizeCachesHit(t *testing.T) {
	c := New()
	defer c.Close()
	fs := afero.NewMemMapFs()
	seed(t, fs, "/d/a.txt", "12345") // 5

	if _, _, err := c.Size(t.Context(), 1, fs, "/d"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.lru.Get(cacheKey(1, "/d")); !ok {
		t.Fatal("expected /d cached after first Size")
	}
}

func TestEventInvalidatesAncestorsForUserOnly(t *testing.T) {
	c := New()
	defer c.Close()
	fs := afero.NewMemMapFs()
	seed(t, fs, "/movies/a.txt", "12345")

	// Prime the cache for user 7 (the dir and its ancestor root) and user 8.
	if _, _, err := c.Size(t.Context(), 7, fs, "/movies"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Size(t.Context(), 7, fs, "/"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Size(t.Context(), 8, fs, "/movies"); err != nil {
		t.Fatal(err)
	}

	// A deep content change for user 7 must drop user 7's /movies AND / entries…
	events.Publish(events.FileModified{Base: events.NewBase(7, ""), Path: "/movies/a.txt"})

	if _, ok := c.lru.Get(cacheKey(7, "/movies")); ok {
		t.Error("/movies should be invalidated for user 7")
	}
	if _, ok := c.lru.Get(cacheKey(7, "/")); ok {
		t.Error("ancestor / should be invalidated for user 7")
	}
	// …but leave a different user's identically-pathed entry intact.
	if _, ok := c.lru.Get(cacheKey(8, "/movies")); !ok {
		t.Error("user 8's /movies must NOT be invalidated by user 7's event")
	}
}

func TestStaleMtimeRecomputes(t *testing.T) {
	now := time.Now()
	c := newWith(16, time.Hour, func() time.Time { return now })
	defer c.Close()
	fs := afero.NewMemMapFs()
	seed(t, fs, "/d/a.txt", "12345") // 5

	first, _, err := c.Size(t.Context(), 2, fs, "/d")
	if err != nil || first != 5 {
		t.Fatalf("first size = %d, err %v", first, err)
	}

	// Forge a cached entry with a DIFFERENT mtime than the dir's current one, so
	// the mtime guard forces a recompute even though TTL hasn't elapsed.
	k := cacheKey(2, "/d")
	e, _ := c.lru.Get(k)
	e.mtime = e.mtime.Add(-time.Hour)
	e.size = 999 // a stale value the recompute must replace
	c.lru.Add(k, e)

	got, _, err := c.Size(t.Context(), 2, fs, "/d")
	if err != nil {
		t.Fatal(err)
	}
	if got != 5 {
		t.Errorf("stale mtime should recompute to 5, got %d", got)
	}
}

func TestWatcherChangeInvalidatesFolderAndAncestors(t *testing.T) {
	c := New()
	defer c.Close()
	fs := afero.NewMemMapFs()
	seed(t, fs, "/tv/show/s01/e01.mkv", "12345")
	for _, p := range []string{"/tv/show/s01", "/tv/show", "/tv", "/"} {
		if _, _, err := c.Size(t.Context(), 3, fs, p); err != nil {
			t.Fatal(err)
		}
	}

	// A named change in /tv/show drops the named subfolder, the folder and
	// every ancestor.
	events.Publish(events.FilesChanged{Base: events.NewBase(3, ""), Dir: "/tv/show", Names: []string{"s01"}})
	for _, p := range []string{"/tv/show/s01", "/tv/show", "/tv", "/"} {
		if _, ok := c.lru.Get(cacheKey(3, p)); ok {
			t.Errorf("%s should be invalidated", p)
		}
	}

	// An unnamed (polled) change drops the folder and its ancestors.
	if _, _, err := c.Size(t.Context(), 3, fs, "/tv/show"); err != nil {
		t.Fatal(err)
	}
	events.Publish(events.FilesChanged{Base: events.NewBase(3, ""), Dir: "/tv/show"})
	if _, ok := c.lru.Get(cacheKey(3, "/tv/show")); ok {
		t.Error("/tv/show should be invalidated by an unnamed change")
	}
}

// slowFs waits before opening a folder, and counts the folders it opened.
type slowFs struct {
	afero.Fs
	opened atomic.Int64
	gate   chan struct{}
}

func (f *slowFs) Open(name string) (afero.File, error) {
	f.opened.Add(1)
	<-f.gate
	return f.Fs.Open(name)
}

// A browser that leaves a folder must not leave its walks running behind.
func TestSizeStopsWhenNobodyWaits(t *testing.T) {
	c := New()
	defer c.Close()
	fs := &slowFs{Fs: afero.NewMemMapFs(), gate: make(chan struct{})}
	for _, d := range []string{"/a", "/a/b", "/a/c", "/a/d"} {
		seed(t, fs.Fs, d+"/f", "x")
	}

	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { _, _, err := c.Size(ctx, 1, fs, "/a"); first <- err }()
	for fs.opened.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	close(fs.gate)

	// Asking again measures it from the start.
	if got, _, err := c.Size(t.Context(), 1, fs, "/a"); err != nil || got != 4 {
		t.Errorf("second ask: %d, %v", got, err)
	}
	// The first walk got no further than the folder it was opening.
	if n := fs.opened.Load(); n != 5 {
		t.Errorf("opened %d folders, want 1 + 4", n)
	}
}

func TestSizeWalksAFewFoldersAtATime(t *testing.T) {
	c := New()
	defer c.Close()
	fs := &slowFs{Fs: afero.NewMemMapFs(), gate: make(chan struct{})}
	var wg sync.WaitGroup
	for i := range 6 {
		dir := "/" + string(rune('a'+i))
		seed(t, fs.Fs, dir+"/f", "xy")
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, _, err := c.Size(t.Context(), 1, fs, dir); err != nil || got != 2 {
				t.Errorf("%s: %d, %v", dir, got, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	if n := fs.opened.Load(); n != maxWalks {
		t.Errorf("%d walks at once, want %d", n, maxWalks)
	}
	close(fs.gate)
	wg.Wait()
}

// Past its time limit a size is still shown at once, and measured again.
func TestOldSizeIsReturnedAndRefreshed(t *testing.T) {
	var clock atomic.Int64
	c := newWith(10, time.Minute, func() time.Time { return time.Unix(clock.Load(), 0) })
	defer c.Close()
	fs := &slowFs{Fs: afero.NewMemMapFs(), gate: make(chan struct{}, 10)}
	seed(t, fs.Fs, "/d/sub/f", "123")
	for range 4 {
		fs.gate <- struct{}{}
	}
	if got, _, err := c.Size(t.Context(), 1, fs, "/d"); err != nil || got != 3 {
		t.Fatalf("%d, %v", got, err)
	}
	for len(fs.gate) > 0 {
		<-fs.gate
	}

	seed(t, fs.Fs, "/d/sub/f", "12345") // deep down: /d's own time stays
	clock.Store(120)
	if got, _, err := c.Size(t.Context(), 1, fs, "/d"); err != nil || got != 3 {
		t.Errorf("old size: %d, %v", got, err)
	}
	close(fs.gate)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if got, _, _ := c.Size(t.Context(), 1, fs, "/d"); got == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never measured again")
		}
	}
}
