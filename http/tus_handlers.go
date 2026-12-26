package fbhttp

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/afero"

	"github.com/csummers-dev/vitrine/v4/events"
	"github.com/csummers-dev/vitrine/v4/files"
	"github.com/csummers-dev/vitrine/v4/fileutils"
)

// keepUploadActive periodically touches the cache entry to prevent eviction during transfer
func keepUploadActive(cache UploadCache, filePath string) func() {
	stop := make(chan bool)

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				cache.Touch(filePath)
			}
		}
	}()

	return func() {
		close(stop)
	}
}

// An upload that replaces a file is written beside it and takes its place once
// it's complete. The old file used to be emptied when the upload began, and was
// then removed with it when the upload was canceled or the connection dropped.
//
// uploadTarget returns the path the bytes of the active upload to p go to: p
// itself for a new file, the partial file for a replacement. active is false
// when there is no upload to p.
func uploadTarget(cache UploadCache, afs afero.Fs, p string) (target string, active bool) {
	for _, c := range []string{fileutils.PartialPath(p), p} {
		if _, err := cache.GetLength(realPath(afs, c)); err == nil {
			return c, true
		}
	}
	return p, false
}

// realPath is files.FileInfo.RealPath for a path that need not exist, and
// without a check against the user's rules (the partial file is a dotfile,
// which "hide dotfiles" would refuse).
func realPath(afs afero.Fs, p string) string {
	if fs, ok := afs.(interface {
		RealPath(name string) (string, error)
	}); ok {
		if full, err := fs.RealPath(p); err == nil {
			return full
		}
	}
	return p
}

// finishUpload puts a completed replacement in place, with the permissions of
// the file it replaces.
func finishUpload(afs afero.Fs, target, p string) error {
	if target == p {
		return nil
	}
	if old, err := afs.Stat(p); err == nil {
		_ = afs.Chmod(target, old.Mode().Perm()) // best effort, as for copies
	}
	return afs.Rename(target, p)
}

func tusPostHandler(cache UploadCache) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if !d.user.Perm.Create || !d.Check(r.URL.Path) {
			return http.StatusForbidden, nil
		}
		file, err := files.NewFileInfo(&files.FileOptions{
			Fs:         d.user.Fs,
			Path:       r.URL.Path,
			Modify:     d.user.Perm.Modify,
			Expand:     false,
			ReadHeader: d.server.TypeDetectionByHeader,
			Checker:    d,
		})
		switch {
		case errors.Is(err, afero.ErrFileNotFound):
			dirPath := filepath.Dir(r.URL.Path)
			if _, statErr := d.user.Fs.Stat(dirPath); os.IsNotExist(statErr) {
				if mkdirErr := d.user.Fs.MkdirAll(dirPath, d.settings.DirMode); mkdirErr != nil {
					return http.StatusInternalServerError, err
				}
			}
		case err != nil:
			return errToStatus(err), err
		}

		uploadLength, err := getUploadLength(r)
		if err != nil || uploadLength < 0 {
			return http.StatusBadRequest, fmt.Errorf("invalid upload length: %w", err)
		}

		target := r.URL.Path
		earlier, unfinished := uploadTarget(cache, d.user.Fs, r.URL.Path)
		// if file exists
		if file != nil {
			if file.IsDir {
				return http.StatusBadRequest, fmt.Errorf("cannot upload to a directory %s", file.RealPath())
			}

			// Existing files will remain untouched unless explicitly instructed to override
			if r.URL.Query().Get("override") != "true" {
				return http.StatusConflict, nil
			}

			// Permission for overwriting the file
			if !d.user.Perm.Modify {
				return http.StatusForbidden, nil
			}

			// What's there is a file worth keeping until the new one is
			// complete, unless it's itself the start of an upload.
			if !unfinished || earlier != r.URL.Path {
				target = fileutils.PartialPath(r.URL.Path)
			}
		}
		if unfinished {
			cache.Complete(realPath(d.user.Fs, earlier))
		}

		openFile, err := d.user.Fs.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, d.settings.FileMode)
		if err != nil {
			return errToStatus(err), err
		}
		if err := openFile.Close(); err != nil {
			return http.StatusInternalServerError, fmt.Errorf("could not create file: %w", err)
		}

		if uploadLength == 0 {
			// Complete already: the client sends no PATCH for an empty file.
			// Registering it had the cache remove it as unfinished later on.
			if err := finishUpload(d.user.Fs, target, r.URL.Path); err != nil {
				_ = d.user.Fs.Remove(target)
				return errToStatus(err), err
			}
			uploadDone(r, d, 0)
		} else {
			// Enables the user to utilize the PATCH endpoint for uploading file data
			cache.Register(realPath(d.user.Fs, target), uploadLength)
		}

		basePath := "/" + strings.Trim(strings.TrimSpace(d.server.BaseURL), "/")
		if basePath == "/" {
			basePath = ""
		}

		w.Header().Set("Location", basePath+"/api/tus"+r.URL.EscapedPath())
		return http.StatusCreated, nil
	})
}

func tusHeadHandler(cache UploadCache) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		w.Header().Set("Cache-Control", "no-store")
		if !d.user.Perm.Create || !d.Check(r.URL.Path) {
			return http.StatusForbidden, nil
		}

		target, _ := uploadTarget(cache, d.user.Fs, r.URL.Path)
		info, err := d.user.Fs.Stat(target)
		if err != nil {
			return errToStatus(err), err
		}

		uploadLength, err := cache.GetLength(realPath(d.user.Fs, target))
		if err != nil {
			return http.StatusNotFound, err
		}

		w.Header().Set("Upload-Offset", strconv.FormatInt(info.Size(), 10))
		w.Header().Set("Upload-Length", strconv.FormatInt(uploadLength, 10))

		return http.StatusOK, nil
	})
}

func tusPatchHandler(cache UploadCache) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if !d.user.Perm.Create || !d.Check(r.URL.Path) {
			return http.StatusForbidden, nil
		}
		if r.Header.Get("Content-Type") != "application/offset+octet-stream" {
			return http.StatusUnsupportedMediaType, nil
		}

		uploadOffset, err := getUploadOffset(r)
		if err != nil {
			return http.StatusBadRequest, fmt.Errorf("invalid upload offset")
		}

		target, _ := uploadTarget(cache, d.user.Fs, r.URL.Path)
		info, err := d.user.Fs.Stat(target)
		if err != nil {
			return errToStatus(err), err
		}

		key := realPath(d.user.Fs, target)
		uploadLength, err := cache.GetLength(key)
		if err != nil {
			return http.StatusNotFound, err
		}

		// Prevent the upload from being evicted during the transfer
		stop := keepUploadActive(cache, key)
		defer stop()

		switch {
		case info.IsDir():
			return http.StatusBadRequest, fmt.Errorf("cannot upload to a directory %s", key)
		case info.Size() != uploadOffset:
			return http.StatusConflict, fmt.Errorf(
				"%s file size doesn't match the provided offset: %d",
				key,
				uploadOffset,
			)
		}

		openFile, err := d.user.Fs.OpenFile(target, os.O_WRONLY|os.O_APPEND, d.settings.FileMode)
		if err != nil {
			return http.StatusInternalServerError, fmt.Errorf("could not open file: %w", err)
		}
		defer openFile.Close()

		_, err = openFile.Seek(uploadOffset, 0)
		if err != nil {
			return http.StatusInternalServerError, fmt.Errorf("could not seek file: %w", err)
		}

		defer r.Body.Close()
		bytesWritten, err := io.Copy(openFile, r.Body)
		if err != nil {
			return http.StatusInternalServerError, fmt.Errorf("could not write to file: %w", err)
		}

		// Sync the file to ensure all data is written to storage
		// to prevent file corruption.
		if err := openFile.Sync(); err != nil {
			return http.StatusInternalServerError, fmt.Errorf("could not sync file: %w", err)
		}

		newOffset := uploadOffset + bytesWritten
		w.Header().Set("Upload-Offset", strconv.FormatInt(newOffset, 10))

		if newOffset >= uploadLength {
			if err := openFile.Close(); err != nil {
				return http.StatusInternalServerError, fmt.Errorf("could not finish file: %w", err)
			}
			if err := finishUpload(d.user.Fs, target, r.URL.Path); err != nil {
				return http.StatusInternalServerError, fmt.Errorf("could not replace %s: %w", r.URL.Path, err)
			}
			cache.Complete(key)
			uploadDone(r, d, uploadLength)
		}

		return http.StatusNoContent, nil
	})
}

// uploadDone runs the upload hook and tells everyone about the new file.
func uploadDone(r *http.Request, d *data, size int64) {
	_ = d.RunHook(func() error { return nil }, "upload", r.URL.Path, "", d.user)
	events.Publish(events.FileUploaded{
		Base: eventBase(r, d),
		Path: r.URL.Path,
		Size: size,
	})
}

func tusDeleteHandler(cache UploadCache) handleFunc {
	return withUser(func(_ http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if r.URL.Path == "/" || !d.user.Perm.Delete {
			return http.StatusForbidden, nil
		}

		// Only ever the unfinished upload, never a file it was to replace.
		target, active := uploadTarget(cache, d.user.Fs, r.URL.Path)
		if !active {
			return http.StatusNotFound, nil
		}
		if err := d.user.Fs.Remove(target); err != nil {
			return errToStatus(err), err
		}
		cache.Complete(realPath(d.user.Fs, target))

		return http.StatusNoContent, nil
	})
}

func getUploadLength(r *http.Request) (int64, error) {
	uploadOffset, err := strconv.ParseInt(r.Header.Get("Upload-Length"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid upload length: %w", err)
	}
	return uploadOffset, nil
}

func getUploadOffset(r *http.Request) (int64, error) {
	uploadOffset, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid upload offset: %w", err)
	}
	return uploadOffset, nil
}
