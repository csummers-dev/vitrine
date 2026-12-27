//go:generate go-enum --sql --marshal --file $GOFILE
package img

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"

	"github.com/dsoprea/go-exif/v3"
	"github.com/marusama/semaphore/v2"

	exifcommon "github.com/dsoprea/go-exif/v3/common"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	// Registers the WebP decoder with image.Decode (4.0 Phase 3.1).
	_ "golang.org/x/image/webp"
)

// ErrUnsupportedFormat means the given image format is not supported.
var ErrUnsupportedFormat = errors.New("unsupported image format")

// ErrImageTooLarge means the image is too large to create a thumbnail.
var ErrImageTooLarge = errors.New("image too large for thumbnail generation")

// Maximum dimensions for thumbnail generation to prevent server crashes
const (
	MaxImageWidth  = 10000
	MaxImageHeight = 10000
)

// Service
type Service struct {
	sem semaphore.Semaphore
}

func New(workers int) *Service {
	return &Service{
		sem: semaphore.New(workers),
	}
}

// Format is an image file format.
/*
ENUM(
jpeg
png
gif
tiff
bmp
)
*/
type Format int

// The quality of JPEG previews, and of thumbnails: those are shown smaller than
// they are, and a folder has many of them.
const (
	jpegQuality      = 95
	jpegQualityThumb = 85
)

// encode writes a picture in this format. Only JPEG uses the quality.
func (x Format) encode(out io.Writer, src image.Image, quality int) error {
	switch x {
	case FormatPng:
		return png.Encode(out, src)
	case FormatGif:
		return gif.Encode(out, src, nil)
	case FormatTiff:
		return tiff.Encode(out, src, &tiff.Options{Compression: tiff.Deflate, Predictor: true})
	case FormatBmp:
		return bmp.Encode(out, src)
	default:
		return jpeg.Encode(out, src, &jpeg.Options{Quality: quality})
	}
}

/*
ENUM(
high
medium
low
)
*/
type Quality int

func (x Quality) resampleFilter() filter {
	switch x {
	case QualityHigh:
		return lanczosFilter
	default: // QualityLow differs in its JPEGs, and in using a camera's thumbnail
		return boxFilter
	}
}

/*
ENUM(
fit
fill
)
*/
type ResizeMode int

func (s *Service) FormatFromExtension(ext string) (Format, error) {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return FormatJpeg, nil
	// WebP decodes (x/image/webp) but can't be encoded, so resized WebP
	// comes out as PNG unless the caller asks for a format (thumbs: JPEG).
	case ".png", ".webp":
		return FormatPng, nil
	case ".gif":
		return FormatGif, nil
	case ".tif", ".tiff":
		return FormatTiff, nil
	case ".bmp":
		return FormatBmp, nil
	}
	return -1, ErrUnsupportedFormat
}

type resizeConfig struct {
	format     Format
	resizeMode ResizeMode
	quality    Quality
}

type Option func(*resizeConfig)

func WithFormat(format Format) Option {
	return func(config *resizeConfig) {
		config.format = format
	}
}

func WithMode(mode ResizeMode) Option {
	return func(config *resizeConfig) {
		config.resizeMode = mode
	}
}

func WithQuality(quality Quality) Option {
	return func(config *resizeConfig) {
		config.quality = quality
	}
}

func (s *Service) Resize(ctx context.Context, in io.Reader, width, height int, out io.Writer, options ...Option) error {
	if err := s.sem.Acquire(ctx, 1); err != nil {
		return err
	}
	defer s.sem.Release(1)

	format, wrappedReader, err := s.detectFormat(in)
	if err != nil {
		return err
	}

	config := resizeConfig{
		format:     format,
		resizeMode: ResizeModeFit,
		quality:    QualityMedium,
	}
	for _, option := range options {
		option(&config)
	}

	if config.quality == QualityLow && format == FormatJpeg {
		thm, orientation, newWrappedReader, errThm := getEmbeddedThumbnail(wrappedReader)
		wrappedReader = newWrappedReader
		if errThm == nil {
			thm, errThm = turnThumbnail(thm, orientation)
		}
		if errThm == nil {
			_, err = out.Write(thm)
			if err == nil {
				return nil
			}
		}
	}

	src, orientation, err := decode(wrappedReader)
	if err != nil {
		return err
	}

	resize := fit
	if config.resizeMode == ResizeModeFill {
		resize = fill
	}
	resized, err := resize(src, orientation, width, height, config.quality.resampleFilter())
	if err != nil {
		return err
	}
	quality := jpegQuality
	if config.quality == QualityLow {
		quality = jpegQualityThumb
	}
	return config.format.encode(out, resized, quality)
}

func (s *Service) detectFormat(in io.Reader) (Format, io.Reader, error) {
	buf := &bytes.Buffer{}
	r := io.TeeReader(in, buf)

	imgConfig, imgFormat, err := image.DecodeConfig(r)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", err.Error(), ErrUnsupportedFormat)
	}

	// Check if image dimensions exceed maximum allowed size
	if imgConfig.Width > MaxImageWidth || imgConfig.Height > MaxImageHeight {
		return 0, nil, fmt.Errorf("image dimensions %dx%d exceed maximum %dx%d: %w",
			imgConfig.Width, imgConfig.Height, MaxImageWidth, MaxImageHeight, ErrImageTooLarge)
	}

	if imgFormat == "webp" {
		return FormatPng, io.MultiReader(buf, in), nil
	}
	format, err := ParseFormat(imgFormat)
	if err != nil {
		return 0, nil, ErrUnsupportedFormat
	}

	return format, io.MultiReader(buf, in), nil
}

// getEmbeddedThumbnail returns the small JPEG a camera puts in its pictures, the
// orientation the picture (and so the thumbnail) should be shown in, and a
// reader that gives the whole picture again.
func getEmbeddedThumbnail(in io.Reader) ([]byte, int, io.Reader, error) {
	buf := &bytes.Buffer{}
	r := io.TeeReader(in, buf)
	wrappedReader := io.MultiReader(buf, in)

	offset := 0
	offsets := []int{12, 30}
	head := make([]byte, 0xffff)

	n, err := r.Read(head)
	if err != nil {
		return nil, 0, wrappedReader, err
	}

	for _, offset = range offsets {
		if _, err = exif.ParseExifHeader(head[offset:]); err == nil {
			break
		}
	}

	if err != nil {
		return nil, 0, wrappedReader, err
	}

	im, err := exifcommon.NewIfdMappingWithStandard()
	if err != nil {
		return nil, 0, wrappedReader, err
	}

	_, index, err := exif.Collect(im, exif.NewTagIndex(), head[offset:])
	if err != nil {
		return nil, 0, wrappedReader, err
	}

	ifd := index.RootIfd.NextIfd()
	if ifd == nil {
		return nil, 0, wrappedReader, exif.ErrNoThumbnail
	}

	thm, err := ifd.Thumbnail()
	return thm, jpegOrientation(head[:n]), wrappedReader, err
}
