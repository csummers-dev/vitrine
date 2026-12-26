package files

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/spf13/afero"
)

// readCounter counts the files (not folders) that are opened.
type readCounter struct {
	afero.Fs
	mu     *sync.Mutex
	opened map[string]int
}

func (c readCounter) Open(name string) (afero.File, error) {
	if info, err := c.Stat(name); err == nil && !info.IsDir() {
		c.mu.Lock()
		c.opened[name]++
		c.mu.Unlock()
	}
	return c.Fs.Open(name)
}

func list(t *testing.T, fs afero.Fs) map[string]string {
	t.Helper()
	dir, err := NewFileInfo(&FileOptions{
		Fs: fs, Path: "/", Expand: true, ReadHeader: true, Checker: allowAllChecker{},
	})
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, item := range dir.Items {
		types[item.Name] = item.Type
	}
	return types
}

func TestListingReadsOnlyWhatItMust(t *testing.T) {
	binary, text := []byte("PK\x03\x04\x00\x01"), []byte("plain words\n")
	cases := map[string]struct {
		content []byte
		want    string
		read    bool
	}{
		"book.epub":    {binary, "blob", false},
		"comic.CBZ":    {binary, "blob", false},
		"backup.tar":   {binary, "blob", false},
		"empty.zip":    {nil, "blob", false},
		"movie.nfo":    {text, "text", false},
		"movie.srt":    {text, "text", false},
		"data.json":    {[]byte("{}"), "text", false},
		"film.mp4":     {binary, "video", false},
		"photo.jpg":    {binary, "image", false},
		"notes.txt":    {text, "text", false},
		"words.qqq":    {text, "text", true},
		"machine.qqq2": {binary, "blob", true},
	}
	fs := readCounter{Fs: afero.NewMemMapFs(), mu: &sync.Mutex{}, opened: map[string]int{}}
	for name, c := range cases {
		if err := afero.WriteFile(fs.Fs, "/"+name, c.content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for range 2 { // the second time, nothing is read again
		types := list(t, fs)
		for name, c := range cases {
			if types[name] != c.want {
				t.Errorf("%s: type %q, want %q", name, types[name], c.want)
			}
			if got := fs.opened["/"+name]; (got == 1) != c.read || got > 1 {
				t.Errorf("%s: read %d times, want read: %v", name, got, c.read)
			}
		}
	}

	// A changed file is read again.
	if err := afero.WriteFile(fs.Fs, "/words.qqq", append(binary, binary...), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := fs.Chtimes("/words.qqq", later, later); err != nil {
		t.Fatal(err)
	}
	if got := list(t, fs)["words.qqq"]; got != "blob" {
		t.Errorf("after a change: %q", got)
	}
}

// Opening a file still goes by what's in it.
func TestOpenedFileIsStillRead(t *testing.T) {
	fs := afero.NewMemMapFs()
	if err := afero.WriteFile(fs, "/really-text.epub", []byte("just words\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := NewFileInfo(&FileOptions{
		Fs: fs, Path: "/really-text.epub", Expand: true, ReadHeader: true, Modify: true, Checker: allowAllChecker{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if file.Type != "text" {
		t.Errorf("type %q", file.Type)
	}
}

func TestListingIsCompleteAndSorted(t *testing.T) {
	fs := afero.NewMemMapFs()
	for n := range 300 {
		if err := afero.WriteFile(fs, fmt.Sprintf("/f%03d.txt", n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	infos, err := readDir(fs, "/")
	if err != nil || len(infos) != 300 {
		t.Fatalf("%d files, %v", len(infos), err)
	}
	for n, info := range infos {
		if want := fmt.Sprintf("f%03d.txt", n); info.Name() != want {
			t.Fatalf("position %d: %s", n, info.Name())
		}
	}
}

func TestTypeOnlySkipsSubtitles(t *testing.T) {
	fs := afero.NewMemMapFs()
	for _, name := range []string{"/film.mp4", "/film.srt"} {
		if err := afero.WriteFile(fs, name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opts := FileOptions{Fs: fs, Path: "/film.mp4", Expand: true, Checker: allowAllChecker{}}
	if full, err := NewFileInfo(&opts); err != nil || len(full.Subtitles) != 1 {
		t.Errorf("the player's file: %v, %v", full.Subtitles, err)
	}
	opts.TypeOnly = true
	if short, err := NewFileInfo(&opts); err != nil || short.Type != "video" || len(short.Subtitles) != 0 {
		t.Errorf("type only: %q %v, %v", short.Type, short.Subtitles, err)
	}
}

func TestTypeCacheForgetsTheOldest(t *testing.T) {
	c := &typeCache{max: 2}
	key := func(p string) typeKey { return typeKey{path: p} }
	for _, p := range []string{"a", "b", "c"} {
		c.put(key(p), "text")
	}
	if _, ok := c.get(key("a")); !ok { // one generation back; now recent again
		t.Error("a: forgotten too soon")
	}
	c.put(key("d"), "text")
	c.put(key("e"), "text")
	if _, ok := c.get(key("b")); ok {
		t.Error("b: kept too long")
	}
	if _, ok := c.get(key("a")); !ok {
		t.Error("a: used recently, forgotten")
	}
}
