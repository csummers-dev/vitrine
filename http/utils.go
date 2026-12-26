package fbhttp

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	libErrors "github.com/csummers-dev/vitrine/v4/errors"
	imgErrors "github.com/csummers-dev/vitrine/v4/img"
)

// minGzipJSON is the size from which a JSON answer is compressed. A listing
// shrinks to about a tenth; below this there's nothing to gain.
const minGzipJSON = 4 << 10

var gzipWriters = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return zw
}}

func renderJSON(w http.ResponseWriter, r *http.Request, data interface{}) (int, error) {
	marsh, err := json.Marshal(data)

	if err != nil {
		return http.StatusInternalServerError, err
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if len(marsh) >= minGzipJSON {
		w.Header().Add("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			w.Header().Set("Content-Encoding", "gzip")
			zw := gzipWriters.Get().(*gzip.Writer)
			defer gzipWriters.Put(zw)
			zw.Reset(w)
			// The status line has gone out by now, so an error (the browser
			// left) can't change the answer.
			if _, err := zw.Write(marsh); err == nil {
				_ = zw.Close()
			}
			return 0, nil
		}
	}
	if _, err := w.Write(marsh); err != nil {
		return http.StatusInternalServerError, err
	}

	return 0, nil
}

// acceptsGzip reports whether the client takes gzip ("gzip;q=0" says no).
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(part, ";")
		if strings.TrimSpace(name) != "gzip" {
			continue
		}
		q, ok := strings.CutPrefix(strings.TrimSpace(params), "q=")
		if !ok {
			return true
		}
		v, err := strconv.ParseFloat(q, 64)
		return err != nil || v > 0
	}
	return false
}

func errToStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	// errors.Is (not os.IsPermission/IsNotExist/IsExist) so wrapped errors
	// classify correctly — fileutils now wraps copy/move failures with
	// context (RC-15), and os.Is* don't traverse %w chains.
	case errors.Is(err, fs.ErrPermission):
		return http.StatusForbidden
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, libErrors.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, fs.ErrExist), errors.Is(err, libErrors.ErrExist):
		return http.StatusConflict
	case errors.Is(err, libErrors.ErrPermissionDenied):
		return http.StatusForbidden
	case errors.Is(err, libErrors.ErrInvalidRequestParams):
		return http.StatusBadRequest
	case errors.Is(err, libErrors.ErrUnsupportedArchive),
		errors.Is(err, libErrors.ErrMultiVolumeUnsupported),
		errors.Is(err, libErrors.ErrEncryptedArchiveUnsupported):
		return http.StatusBadRequest
	// A (correct) password is needed — 422 (NOT 401, which the frontend's
	// fetchURL treats as session-expiry and force-logs-out on).
	case errors.Is(err, libErrors.ErrArchivePasswordRequired),
		errors.Is(err, libErrors.ErrArchivePasswordIncorrect):
		return http.StatusUnprocessableEntity
	case errors.As(err, new(*libErrors.InsufficientSpaceError)):
		return http.StatusInsufficientStorage
	case errors.As(err, new(*libErrors.UnsafeArchiveError)),
		errors.Is(err, libErrors.ErrInvalidZipFilePath),
		errors.Is(err, libErrors.ErrInvalidZipEntry),
		errors.Is(err, libErrors.ErrCompressionRateIsTooLarge),
		errors.Is(err, libErrors.ErrUncompressSizeIsTooLarge),
		errors.Is(err, libErrors.ErrZipFileIsTooLarge):
		return http.StatusUnprocessableEntity
	case errors.Is(err, libErrors.ErrRootUserDeletion):
		return http.StatusForbidden
	case errors.Is(err, imgErrors.ErrImageTooLarge):
		return http.StatusRequestEntityTooLarge
	default:
		return http.StatusInternalServerError
	}
}

// This is an adaptation if http.StripPrefix in which we don't
// return 404 if the page doesn't have the needed prefix.
func stripPrefix(prefix string, h http.Handler) http.Handler {
	if prefix == "" || prefix == "/" {
		return h
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, prefix)
		rp := strings.TrimPrefix(r.URL.RawPath, prefix)

		// If the path is exactly the prefix (no trailing slash), redirect to
		// the prefix with a trailing slash so the router receives "/" instead
		// of "", which would otherwise cause a redirect to the site root.
		if p == "" {
			http.Redirect(w, r, prefix+"/", http.StatusMovedPermanently)
			return
		}

		r2 := new(http.Request)
		*r2 = *r
		r2.URL = new(url.URL)
		*r2.URL = *r.URL
		r2.URL.Path = p
		r2.URL.RawPath = rp
		h.ServeHTTP(w, r2)
	})
}
