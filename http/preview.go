//go:generate go-enum --sql --marshal --names --file $GOFILE
package fbhttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gorilla/mux"

	"github.com/csummers-dev/vitrine/v4/files"
	"github.com/csummers-dev/vitrine/v4/img"
)

/*
ENUM(
thumb
big
)
*/
type PreviewSize int

type ImgService interface {
	FormatFromExtension(ext string) (img.Format, error)
	Resize(ctx context.Context, in io.Reader, width, height int, out io.Writer, options ...img.Option) error
}

type FileCache interface {
	Store(ctx context.Context, key string, value []byte) error
	Load(ctx context.Context, key string) ([]byte, bool, error)
	Delete(ctx context.Context, key string) error
}

func previewHandler(imgSvc ImgService, fileCache FileCache, enableThumbnails, resizePreview bool) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if !d.user.Perm.Download {
			return http.StatusAccepted, nil
		}
		vars := mux.Vars(r)

		previewSize, err := ParsePreviewSize(vars["size"])
		if err != nil {
			return http.StatusBadRequest, err
		}

		// Stat first: a folder gets its cover art (4.0 3.2), and must not be
		// expanded into a full listing just to find that out.
		target := "/" + vars["path"]
		st, err := files.NewFileInfo(&files.FileOptions{
			Fs:      d.user.Fs,
			Path:    target,
			Modify:  d.user.Perm.Modify,
			Checker: d,
		})
		if err != nil {
			return errToStatus(err), err
		}
		if st.IsDir {
			return handleFolderCover(w, r, imgSvc, fileCache, d, st, previewSize, enableThumbnails)
		}

		file, err := files.NewFileInfo(&files.FileOptions{
			Fs:         d.user.Fs,
			Path:       target,
			Modify:     d.user.Perm.Modify,
			TypeOnly:   true,
			ReadHeader: true,
			Checker:    d,
		})
		if err != nil {
			return errToStatus(err), err
		}

		setContentDisposition(w, r, file)

		switch file.Type {
		case "image":
			// HEIC / HEIF / AVIF: converted to JPEG by an external tool
			// (4.0 3.1); browsers can't display the originals.
			if isConvertedImageExt(file.Extension) {
				return handleConvertedImagePreview(w, r, imgSvc, fileCache, file, previewSize, enableThumbnails)
			}
			return handleImagePreview(w, r, imgSvc, fileCache, file, previewSize, enableThumbnails, resizePreview)
		case "video":
			// S6-2: ffmpeg-generated poster frame, cached + served like an
			// image thumbnail. Falls back to 501 (→ generic icon) when
			// ffmpeg is absent or generation fails.
			return handleVideoPreview(w, r, fileCache, file, previewSize, enableThumbnails)
		case "audio":
			// Embedded album art (APIC / FLAC / MP4). 501 → generic icon
			// when the track has no cover.
			return handleAudioPreview(w, r, imgSvc, fileCache, file, previewSize, enableThumbnails)
		case "pdf":
			// First page rendered by pdftoppm (poppler). 501 → generic icon
			// when poppler is absent or rendering fails.
			return handlePdfPreview(w, r, imgSvc, fileCache, file, previewSize, enableThumbnails)
		default:
			// EPUB is detected as "blob" (its mime isn't media), so gate it
			// by extension — cover image pulled from the book's OPF.
			if strings.EqualFold(file.Extension, ".epub") {
				return handleEpubPreview(w, r, imgSvc, fileCache, file, previewSize, enableThumbnails)
			}
			// Comic cover = the archive's first image (natural-sort order).
			// V2 #6 originally shipped this for .cbr only, excluding .cbz;
			// that exclusion was reversed on request (v2.7, 2026-07-01) so
			// both real-world comic formats get covers.
			if isComicPreviewExt(file.Extension) {
				return handleComicPreview(w, r, imgSvc, fileCache, file, previewSize, enableThumbnails, d.server.MaxZipFileEntries)
			}
			return http.StatusNotImplemented, fmt.Errorf("can't create preview for %s type", file.Type)
		}
	})
}

func handleImagePreview(
	w http.ResponseWriter,
	r *http.Request,
	imgSvc ImgService,
	fileCache FileCache,
	file *files.FileInfo,
	previewSize PreviewSize,
	enableThumbnails, resizePreview bool,
) (int, error) {
	if (previewSize == PreviewSizeBig && !resizePreview && !isTIFF(file.Extension)) ||
		(previewSize == PreviewSizeThumb && !enableThumbnails) {
		return rawFileHandler(w, r, file)
	}
	// Browsers show WebP natively; only thumbnails are re-encoded.
	if previewSize == PreviewSizeBig && strings.EqualFold(file.Extension, ".webp") {
		return rawFileHandler(w, r, file)
	}

	format, err := imgSvc.FormatFromExtension(file.Extension)
	// Unsupported extensions directly return the raw data
	if errors.Is(err, img.ErrUnsupportedFormat) || format == img.FormatGif {
		return rawFileHandler(w, r, file)
	}
	if err != nil {
		return errToStatus(err), err
	}

	cacheKey := previewCacheKey(file, previewSize)
	resizedImage, ok, err := fileCache.Load(r.Context(), cacheKey)
	if err != nil {
		return errToStatus(err), err
	}
	if !ok {
		resizedImage, err = createPreview(imgSvc, fileCache, file, previewSize)
		if err != nil {
			return errToStatus(err), err
		}
	}

	setPreviewCache(w, r, file)
	if previewSize == PreviewSizeThumb || isTIFF(file.Extension) {
		w.Header().Set("Content-Type", "image/jpeg") // whatever the file's name says
	}
	http.ServeContent(w, r, file.Name, file.ModTime, bytes.NewReader(resizedImage))

	return 0, nil
}

// isTIFF: most browsers can't show a TIFF, so its preview is a JPEG.
func isTIFF(ext string) bool {
	return strings.EqualFold(ext, ".tif") || strings.EqualFold(ext, ".tiff")
}

// setPreviewCache lets the browser keep a preview without asking again when
// the URL names the version of the file it shows (?key=, its time in ms): a
// changed file gets another URL. A folder's cover comes from a file inside it,
// whose time isn't the folder's, so that one is still checked each time.
func setPreviewCache(w http.ResponseWriter, r *http.Request, file *files.FileInfo) {
	if r.URL.Query().Get("key") == strconv.FormatInt(file.ModTime.UnixMilli(), 10) {
		w.Header().Set("Cache-Control", "private, max-age=2592000, immutable")
		return
	}
	w.Header().Set("Cache-Control", "private")
}

func createPreview(imgSvc ImgService, fileCache FileCache,
	file *files.FileInfo, previewSize PreviewSize) ([]byte, error) {
	fd, err := file.Fs.Open(file.Path)
	if err != nil {
		return nil, err
	}
	defer fd.Close()

	var (
		width   int
		height  int
		options []img.Option
	)

	switch previewSize {
	case PreviewSizeBig:
		width = 1080
		height = 1080
		options = append(options, img.WithMode(img.ResizeModeFit), img.WithQuality(img.QualityMedium))
		if isTIFF(file.Extension) {
			options = append(options, img.WithFormat(img.FormatJpeg))
		}
	case PreviewSizeThumb:
		width = thumbSize
		height = thumbSize
		options = append(options, img.WithMode(img.ResizeModeFill), img.WithQuality(img.QualityLow), img.WithFormat(img.FormatJpeg))
	default:
		return nil, img.ErrUnsupportedFormat
	}

	buf := &bytes.Buffer{}
	if err := imgSvc.Resize(context.Background(), fd, width, height, buf, options...); err != nil {
		return nil, err
	}

	go func() {
		cacheKey := previewCacheKey(file, previewSize)
		if err := fileCache.Store(context.Background(), cacheKey, buf.Bytes()); err != nil {
			fmt.Printf("failed to cache resized image: %v", err)
		}
	}()

	return buf.Bytes(), nil
}

// thumbSize is the width and height of a thumbnail: enough for a gallery tile
// on a sharp screen. Change thumbVersion with anything about how they look.
const thumbSize = 384

// thumbVersion is part of the thumbnails' cache keys, so that those made
// another way aren't used again. The client's URLs have one as well
// (THUMB_VERSION in api/files.ts), for those the browser keeps.
const thumbVersion = "_v3"

func previewCacheKey(f *files.FileInfo, previewSize PreviewSize) string {
	key := fmt.Sprintf("%x%x%x", f.RealPath(), f.ModTime.Unix(), previewSize)
	if previewSize == PreviewSizeThumb {
		return key + thumbVersion
	}
	// TIFFs' big previews were kept as TIFF before 4.0.1.
	if previewSize == PreviewSizeBig && isTIFF(f.Extension) {
		key += "_v2"
	}
	return key
}

// isComicPreviewExt reports whether a file extension is a comic archive whose
// cover the preview endpoint serves. Matches the frontend's comic set
// (utils/archive.ts COMIC_SUFFIXES): .cbz (zip) + .cbr (rar) — the formats the
// in-app comic reader opens. Deliberately NOT plain .zip/.rar: an ordinary
// archive containing images is not a comic, and sweeping every zip's contents
// for a cover would turn folder listings into archive scans.
func isComicPreviewExt(ext string) bool {
	return strings.EqualFold(ext, ".cbz") || strings.EqualFold(ext, ".cbr")
}
