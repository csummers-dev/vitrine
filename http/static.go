package fbhttp

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/csummers-dev/vitrine/v4/auth"
	"github.com/csummers-dev/vitrine/v4/settings"
	"github.com/csummers-dev/vitrine/v4/storage"
	"github.com/csummers-dev/vitrine/v4/version"
)

func handleWithStaticData(w http.ResponseWriter, _ *http.Request, d *data, fSys fs.FS, file, contentType string) (int, error) {
	w.Header().Set("Content-Type", contentType)

	auther, err := d.store.Auth.Get(d.settings.AuthMethod)
	if err != nil {
		return http.StatusInternalServerError, err
	}

	data := map[string]interface{}{
		"Name":                  d.settings.Branding.Name,
		"DisableExternal":       d.settings.Branding.DisableExternal,
		"DisableUsedPercentage": d.settings.Branding.DisableUsedPercentage,
		"Color":                 d.settings.Branding.Color,
		"BaseURL":               d.server.BaseURL,
		"Version":               version.Version,
		"StaticURL":             path.Join(d.server.BaseURL, "/static"),
		"Signup":                d.settings.Signup,
		"NoAuth":                d.settings.AuthMethod == auth.MethodNoAuth,
		"AuthMethod":            d.settings.AuthMethod,
		"LogoutPage":            d.settings.LogoutPage,
		"LoginPage":             auther.LoginPage(),
		"CSS":                   false,
		"ReCaptcha":             false,
		"Theme":                 d.settings.Branding.Theme,
		"EnableThumbs":          d.server.EnableThumbnails,
		// S6-2: only advertise video thumbnails when the global thumbnail
		// setting is on AND ffmpeg is actually available, so the frontend
		// requests them only when they can be served.
		"EnableVideoThumbnails": d.server.EnableThumbnails && videoThumbnailsEnabled(),
		// Cover-art thumbnails: audio (album art) + epub (OPF cover) need no
		// external binary, so they ride EnableThumbs directly. PDF needs
		// pdftoppm (poppler) — advertise only when it's actually present.
		"EnablePdfThumbnails": d.server.EnableThumbnails && pdfThumbnailsEnabled(),
		"ResizePreview":       d.server.ResizePreview,
		// #3: advertise on-demand transcoding only when ffmpeg is available,
		// so the player attempts the transcode fallback only when it can be
		// served (otherwise it goes straight to the download card).
		"TranscodeEnabled": videoTranscodeEnabled(),
		"EnableExec":       d.server.EnableExec,
		"TusSettings":      d.settings.Tus,
		"HideLoginButton":  d.settings.HideLoginButton,
		"UnzipEnabled":     d.server.UnzipEnabled,
		// 4.0 3.6: the photo map needs a tile source (--mapTiles).
		"MapEnabled":   d.server.MapTileURL() != "",
		"UploadShares": d.settings.UploadSharesEnabled,
		// 5.4: admin cap on simultaneous uploads (0 = no cap beyond 10).
		"UploadConcurrencyMax": d.settings.UploadConcurrencyMax,
		// Ask which archive format to use for folder and multi-item
		// downloads (off: zip straight away). Share pages read it too.
		"AskArchiveFormat": d.settings.AskArchiveFormat,
		"MapAttribution":   mapAttribution(d.server.MapTileURL()),
	}

	if d.settings.Branding.Files != "" {
		fPath := filepath.Join(d.settings.Branding.Files, "custom.css")
		_, err := os.Stat(fPath)

		if err != nil && !os.IsNotExist(err) {
			log.Printf("couldn't load custom styles: %v", err)
		}

		if err == nil {
			data["CSS"] = true
		}
	}

	// 4.5: single sign-on button, and whether the password form stays.
	if d.settings.AuthMethod == auth.MethodOIDCAuth {
		if raw, err := d.store.Auth.Get(d.settings.AuthMethod); err == nil {
			if a, ok := raw.(*auth.OIDCAuth); ok {
				data["SSOName"] = a.Name()
				data["PasswordLogin"] = a.PasswordLogin
			}
		}
	}

	if d.settings.AuthMethod == auth.MethodJSONAuth {
		raw, err := d.store.Auth.Get(d.settings.AuthMethod)
		if err != nil {
			return http.StatusInternalServerError, err
		}

		auther := raw.(*auth.JSONAuth)

		if auther.ReCaptcha != nil {
			data["ReCaptcha"] = auther.ReCaptcha.Key != "" && auther.ReCaptcha.Secret != ""
			data["ReCaptchaHost"] = auther.ReCaptcha.Host
			data["ReCaptchaKey"] = auther.ReCaptcha.Key
		}
	}

	b, err := json.Marshal(data)
	if err != nil {
		return http.StatusInternalServerError, err
	}

	data["Json"] = template.JS(strings.ReplaceAll(string(b), `'`, `\'`))

	fileContents, err := fs.ReadFile(fSys, file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return http.StatusNotFound, err
		}
		return http.StatusInternalServerError, err
	}
	index := template.Must(template.New("index").Delims("[{[", "]}]").Parse(string(fileContents)))
	err = index.Execute(w, data)
	if err != nil {
		return http.StatusInternalServerError, err
	}

	return 0, nil
}

// serviceWorkerHandler serves the offline-shell service worker (v1.3
// S6-4) from the embedded assets at the application root. Serving it at
// the root (rather than under /static) is what gives its scope authority
// over the whole SPA — navigations AND /static assets — so the app can
// cold-boot offline. `no-cache` ensures a new build's worker is picked up
// promptly instead of being pinned by the HTTP cache.
func serviceWorkerHandler(assetsFs fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "", http.StatusNotFound)
			return
		}
		f, err := assetsFs.Open("service-worker.js")
		if err != nil {
			http.Error(w, "", http.StatusNotFound)
			return
		}
		defer f.Close()

		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if _, err := io.Copy(w, f); err != nil {
			log.Printf("could not serve service worker: %v", err)
		}
	})
}

func getStaticHandlers(store *storage.Storage, server *settings.Server, assetsFs fs.FS) (index, static http.Handler) {
	index = handle(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if r.Method != http.MethodGet {
			return http.StatusNotFound, nil
		}

		w.Header().Set("x-xss-protection", "1; mode=block")
		return handleWithStaticData(w, r, d, assetsFs, "public/index.html", "text/html; charset=utf-8")
	}, "", store, nil, nil, server)

	static = handle(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if r.Method != http.MethodGet {
			return http.StatusNotFound, nil
		}

		if strings.HasSuffix(r.URL.Path, "/") {
			return http.StatusNotFound, nil
		}

		w.Header().Set("Cache-Control", staticCacheControl(r.URL.Path))

		if d.settings.Branding.Files != "" {
			if strings.HasPrefix(r.URL.Path, "img/") {
				fPath := filepath.Join(d.settings.Branding.Files, r.URL.Path)
				// SEC-006: confine to the branding dir. filepath.Join cleans away
				// `..`, so an `img/../..` path could resolve outside the dir;
				// reject any escape (http.ServeFile only guards the request URL's
				// "..", not the resolved filesystem path).
				if rel, rErr := filepath.Rel(d.settings.Branding.Files, fPath); rErr != nil ||
					rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return http.StatusNotFound, nil
				}
				_, err := os.Stat(fPath)
				if err != nil && !os.IsNotExist(err) {
					log.Printf("could not load branding file override: %v", err)
				} else if err == nil {
					http.ServeFile(w, r, fPath)
					return 0, nil
				}
			} else if r.URL.Path == "custom.css" && d.settings.Branding.Files != "" {
				http.ServeFile(w, r, filepath.Join(d.settings.Branding.Files, "custom.css"))
				return 0, nil
			}
		}

		if ctype := compressedAssets[path.Ext(r.URL.Path)]; ctype != "" {
			if f, err := assetsFs.Open(r.URL.Path + ".gz"); err == nil {
				defer f.Close()
				return serveGzipped(w, r, f, ctype)
			}
		}
		http.FileServer(http.FS(assetsFs)).ServeHTTP(w, r)
		return 0, nil
	}, "/static/", store, nil, nil, server)

	return index, static
}

// compressedAssets are the asset types the build also writes as .gz.
var compressedAssets = map[string]string{
	".js":  "application/javascript; charset=utf-8",
	".mjs": "application/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8",
}

// staticCacheControl: the build puts a hash of the contents in the name of
// everything under assets/, so those never change and needn't be asked for
// again. Icons and custom.css can.
func staticCacheControl(name string) string {
	if strings.HasPrefix(name, "assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "public, max-age=86400"
}

// serveGzipped sends a compressed asset, unpacked for a client that doesn't
// take gzip.
func serveGzipped(w http.ResponseWriter, r *http.Request, f io.Reader, ctype string) (int, error) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Add("Vary", "Accept-Encoding")
	if acceptsGzip(r) {
		w.Header().Set("Content-Encoding", "gzip")
	} else {
		zr, err := gzip.NewReader(f)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		defer zr.Close()
		f = zr
	}
	_, err := io.Copy(w, f) //nolint:gosec // our own embedded asset
	return 0, err
}
