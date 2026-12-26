package fbhttp

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/afero"

	"github.com/csummers-dev/vitrine/v4/fileutils"
)

// tusRig uploads to a real folder the way tus-js-client does.
type tusRig struct {
	t     *testing.T
	fs    afero.Fs
	cache *memoryUploadCache
	serve func(h handleFunc, r *http.Request) *httptest.ResponseRecorder
}

func newTusRig(t *testing.T) *tusRig {
	t.Helper()
	fs := afero.NewBasePathFs(afero.NewOsFs(), t.TempDir())
	cache := newMemoryUploadCache()
	t.Cleanup(cache.Close)
	return &tusRig{t: t, fs: fs, cache: cache, serve: tusServe(t, fs)}
}

func (u *tusRig) call(h handleFunc, method, target, body string, headers map[string]string, want int) *httptest.ResponseRecorder {
	u.t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	rec := u.serve(h, r)
	if rec.Code != want {
		u.t.Fatalf("%s %s = %d (%s), want %d", method, target, rec.Code, strings.TrimSpace(rec.Body.String()), want)
	}
	return rec
}

func (u *tusRig) create(target string, size int) {
	u.t.Helper()
	u.call(tusPostHandler(u.cache), http.MethodPost, target, "",
		map[string]string{"Upload-Length": strconv.Itoa(size)}, http.StatusCreated)
}

func (u *tusRig) send(target, body string, offset int) {
	u.t.Helper()
	u.call(tusPatchHandler(u.cache), http.MethodPatch, target, body, map[string]string{
		"Content-Type":  "application/offset+octet-stream",
		"Upload-Offset": strconv.Itoa(offset),
	}, http.StatusNoContent)
}

func (u *tusRig) cancel(target string) {
	u.t.Helper()
	u.call(tusDeleteHandler(u.cache), http.MethodDelete, target, "", nil, http.StatusNoContent)
}

func (u *tusRig) want(content string) {
	u.t.Helper()
	got, err := afero.ReadFile(u.fs, "/a.txt")
	if err != nil || string(got) != content {
		u.t.Errorf("/a.txt = %q (err %v), want %q", got, err, content)
	}
	if left, _ := afero.Glob(u.fs, "/.vitrine-*"); len(left) > 0 {
		u.t.Errorf("left behind: %v", left)
	}
}

func (u *tusRig) seed(content string) {
	u.t.Helper()
	if err := afero.WriteFile(u.fs, "/a.txt", []byte(content), 0o644); err != nil {
		u.t.Fatal(err)
	}
}

func TestTusNewFile(t *testing.T) {
	u := newTusRig(t)
	u.create("/a.txt", 11)
	u.send("/a.txt", "hello ", 0)
	head := u.call(tusHeadHandler(u.cache), http.MethodHead, "/a.txt", "", nil, http.StatusOK)
	if head.Header().Get("Upload-Offset") != "6" || head.Header().Get("Upload-Length") != "11" {
		t.Errorf("resume at %v", head.Header())
	}
	u.send("/a.txt", "world", 6)
	u.want("hello world")
}

func TestTusCanceledNewFileIsRemoved(t *testing.T) {
	u := newTusRig(t)
	u.create("/a.txt", 11)
	u.send("/a.txt", "hello ", 0)
	u.cancel("/a.txt")
	if _, err := u.fs.Stat("/a.txt"); !os.IsNotExist(err) {
		t.Errorf("the unfinished file is still there (err %v)", err)
	}
}

// Replacing a file used to empty it at once; a cancel or a lost connection then
// removed what was left, so both versions were gone.
func TestTusReplaceKeepsTheOldFileUntilComplete(t *testing.T) {
	u := newTusRig(t)
	u.seed("old content")

	u.create("/a.txt?override=true", 6)
	u.send("/a.txt?override=true", "new", 0)
	if got, _ := afero.ReadFile(u.fs, "/a.txt"); string(got) != "old content" {
		t.Errorf("mid-upload the old file is %q", got)
	}
	u.cancel("/a.txt")
	u.want("old content")

	// The same when nobody comes back: the cache expires the partial file.
	u.create("/a.txt?override=true", 6)
	u.send("/a.txt?override=true", "new", 0)
	partial := fileutils.PartialPath("/a.txt")
	if _, err := u.cache.GetLength(realPath(u.fs, partial)); err != nil {
		t.Errorf("the partial file isn't the one that expires: %v", err)
	}
	if _, err := u.cache.GetLength(realPath(u.fs, "/a.txt")); err == nil {
		t.Error("the old file would expire with the upload")
	}

	// Started again and finished: replaced in full.
	u.create("/a.txt?override=true", 6)
	u.send("/a.txt?override=true", "new", 0)
	u.send("/a.txt?override=true", "est", 3)
	u.want("newest")
	if _, active := uploadTarget(u.cache, u.fs, "/a.txt"); active {
		t.Error("still registered after it finished")
	}
}

func TestTusWithoutOverrideDoesNotTouchTheFile(t *testing.T) {
	u := newTusRig(t)
	u.seed("old content")
	u.call(tusPostHandler(u.cache), http.MethodPost, "/a.txt", "",
		map[string]string{"Upload-Length": "3"}, http.StatusConflict)
	// Not an upload: there's nothing to cancel.
	u.call(tusDeleteHandler(u.cache), http.MethodDelete, "/a.txt", "", nil, http.StatusNotFound)
	u.want("old content")
}

// Starting over after a lost connection reuses the unfinished file.
func TestTusRestartOfAnUnfinishedUpload(t *testing.T) {
	u := newTusRig(t)
	u.create("/a.txt", 6)
	u.send("/a.txt", "abc", 0)
	u.create("/a.txt?override=true", 4)
	u.send("/a.txt?override=true", "wxyz", 0)
	u.want("wxyz")
}

// The client sends no data for an empty file, so it's complete right away.
// It used to be removed as unfinished three minutes later.
func TestTusEmptyFile(t *testing.T) {
	u := newTusRig(t)
	u.create("/a.txt", 0)
	u.want("")
	if _, active := uploadTarget(u.cache, u.fs, "/a.txt"); active {
		t.Error("an empty file must not be registered: it would expire")
	}

	u.seed("old content")
	u.create("/a.txt?override=true", 0)
	u.want("")
}
