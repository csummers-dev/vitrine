package fbhttp

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/afero"

	"github.com/csummers-dev/vitrine/v4/files"
)

func gunzip(t *testing.T, r io.Reader) string {
	t.Helper()
	zr, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLargeJSONIsCompressed(t *testing.T) {
	big := strings.Repeat("a folder full of files ", 1000)
	for _, c := range []struct {
		name, accept, data string
		want               bool
	}{
		{"large", "gzip, deflate, br", big, true},
		{"large, no gzip", "br", big, false},
		{"large, gzip refused", "gzip;q=0, br", big, false},
		{"small", "gzip", "hello", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			r.Header.Set("Accept-Encoding", c.accept)
			w := httptest.NewRecorder()
			if status, err := renderJSON(w, r, c.data); status != 0 || err != nil {
				t.Fatal(status, err)
			}
			if got := w.Header().Get("Content-Encoding") == "gzip"; got != c.want {
				t.Fatalf("compressed: %v, want %v", got, c.want)
			}
			body := w.Body.String()
			if c.want {
				if len(body) > len(c.data)/5 {
					t.Errorf("%d bytes for %d", len(body), len(c.data))
				}
				body = gunzip(t, w.Body)
			}
			var got string
			if err := json.Unmarshal([]byte(body), &got); err != nil || got != c.data {
				t.Errorf("the answer changed: %v", err)
			}
		})
	}
}

func TestStaticCacheControl(t *testing.T) {
	for name, want := range map[string]string{
		"assets/index-BlGpSnBk.js": "public, max-age=31536000, immutable",
		"img/logo.svg":             "public, max-age=86400",
		"custom.css":               "public, max-age=86400",
	} {
		if got := staticCacheControl(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestServeGzippedAsset(t *testing.T) {
	const css = "body { color: teal }"
	for _, accept := range []string{"gzip", ""} {
		var zipped strings.Builder
		zw := gzip.NewWriter(&zipped)
		_, _ = zw.Write([]byte(css))
		_ = zw.Close()

		r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		r.Header.Set("Accept-Encoding", accept)
		w := httptest.NewRecorder()
		if _, err := serveGzipped(w, r, strings.NewReader(zipped.String()), compressedAssets[".css"]); err != nil {
			t.Fatal(err)
		}
		got := w.Body.String()
		if accept == "gzip" {
			got = gunzip(t, w.Body)
		}
		if got != css || w.Header().Get("Content-Type") != "text/css; charset=utf-8" {
			t.Errorf("accept %q: %q as %q", accept, got, w.Header().Get("Content-Type"))
		}
	}
}

// A preview may be kept for good only when its URL names this very version.
func TestPreviewCache(t *testing.T) {
	file := &files.FileInfo{ModTime: time.UnixMilli(1700000000123).Add(456 * time.Microsecond)}
	key := strconv.FormatInt(file.ModTime.UnixMilli(), 10)
	for query, want := range map[string]string{
		"?key=" + key:        "private, max-age=2592000, immutable",
		"?key=1600000000000": "private",
		"":                   "private",
	} {
		w := httptest.NewRecorder()
		setPreviewCache(w, httptest.NewRequest(http.MethodGet, "/x"+query, http.NoBody), file)
		if got := w.Header().Get("Cache-Control"); got != want {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
	}
}

// Previews that an older version made another way aren't used again; the rest
// are.
func TestPreviewCacheKeyLeavesOldOnesBehind(t *testing.T) {
	for _, c := range []struct {
		ext  string
		size PreviewSize
		want string
	}{
		{".tiff", PreviewSizeBig, "_v2"},
		{".TIF", PreviewSizeBig, "_v2"},
		{".tiff", PreviewSizeThumb, thumbVersion},
		{".JPG", PreviewSizeThumb, thumbVersion},
		{".jpg", PreviewSizeBig, ""},
		{".png", PreviewSizeThumb, thumbVersion},
	} {
		f := &files.FileInfo{Fs: afero.NewMemMapFs(), Path: "/p" + c.ext, Extension: c.ext}
		plain := fmt.Sprintf("%x%x%x", f.RealPath(), f.ModTime.Unix(), c.size)
		if got := previewCacheKey(f, c.size); got != plain+c.want {
			t.Errorf("%s %v: %q after the plain key, want %q", c.ext, c.size, strings.TrimPrefix(got, plain), c.want)
		}
	}
}
