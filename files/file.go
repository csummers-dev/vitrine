package files

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"image"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/afero"

	fberrors "github.com/csummers-dev/vitrine/v4/errors"
	"github.com/csummers-dev/vitrine/v4/rules"
)

var (
	reSubDirs = regexp.MustCompile("(?i)^sub(s|titles)$")
	reSubExts = regexp.MustCompile("(?i)(.vtt|.srt|.ass|.ssa)$")
)

// FileInfo describes a file.
type FileInfo struct {
	*Listing
	Fs         afero.Fs          `json:"-"`
	Path       string            `json:"path"`
	Name       string            `json:"name"`
	Size       int64             `json:"size"`
	Extension  string            `json:"extension"`
	ModTime    time.Time         `json:"modified"`
	Mode       os.FileMode       `json:"mode"`
	IsDir      bool              `json:"isDir"`
	IsSymlink  bool              `json:"isSymlink"`
	Type       string            `json:"type"`
	Subtitles  []string          `json:"subtitles,omitempty"`
	Content    string            `json:"content,omitempty"`
	Checksums  map[string]string `json:"checksums,omitempty"`
	Token      string            `json:"token,omitempty"`
	Resolution *ImageResolution  `json:"resolution,omitempty"`

	inListing  bool // one of a folder's files, not a file that was opened
	headerRead bool // its type took reading the file
}

// FileOptions are the options when getting a file info.
type FileOptions struct {
	Fs         afero.Fs
	Path       string
	Modify     bool
	Expand     bool
	ReadHeader bool
	CalcImgRes bool
	Token      string
	Checker    rules.Checker
	Content    bool
	// TypeOnly skips what only the file's own page needs (a video's
	// subtitles), for a caller that has to know no more than its type.
	TypeOnly bool
}

type ImageResolution struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// NewFileInfo creates a File object from a path and a given user. This File
// object will be automatically filled depending on if it is a directory
// or a file. If it's a video file, it will also detect any subtitles.
func NewFileInfo(opts *FileOptions) (*FileInfo, error) {
	if !opts.Checker.Check(opts.Path) {
		return nil, os.ErrPermission
	}

	file, err := stat(opts)
	if err != nil {
		return nil, err
	}

	// Do not expose the name of root directory.
	if file.Path == "/" {
		file.Name = ""
	}

	if opts.TypeOnly && !file.IsDir {
		return file, file.detectListedType(opts.ReadHeader)
	}

	if opts.Expand {
		if file.IsDir {
			if err := file.readListing(opts.Checker, opts.ReadHeader, opts.CalcImgRes); err != nil {
				return nil, err
			}
			return file, nil
		}

		err = file.detectType(opts.Modify, opts.Content, true, opts.CalcImgRes)
		if err != nil {
			return nil, err
		}
	}

	return file, err
}

func stat(opts *FileOptions) (*FileInfo, error) {
	var file *FileInfo

	if lstaterFs, ok := opts.Fs.(afero.Lstater); ok {
		info, _, err := lstaterFs.LstatIfPossible(opts.Path)
		if err != nil {
			return nil, err
		}
		file = &FileInfo{
			Fs:        opts.Fs,
			Path:      opts.Path,
			Name:      info.Name(),
			ModTime:   info.ModTime(),
			Mode:      info.Mode(),
			IsDir:     info.IsDir(),
			IsSymlink: IsSymlink(info.Mode()),
			Size:      info.Size(),
			Extension: filepath.Ext(info.Name()),
			Token:     opts.Token,
		}
	}

	// regular file
	if file != nil && !file.IsSymlink {
		return file, nil
	}

	// fs doesn't support afero.Lstater interface or the file is a symlink
	info, err := opts.Fs.Stat(opts.Path)
	if err != nil {
		// can't follow symlink
		if file != nil && file.IsSymlink {
			return file, nil
		}
		return nil, err
	}

	// set correct file size in case of symlink
	if file != nil && file.IsSymlink {
		file.Size = info.Size()
		file.IsDir = info.IsDir()
		return file, nil
	}

	file = &FileInfo{
		Fs:        opts.Fs,
		Path:      opts.Path,
		Name:      info.Name(),
		ModTime:   info.ModTime(),
		Mode:      info.Mode(),
		IsDir:     info.IsDir(),
		Size:      info.Size(),
		Extension: filepath.Ext(info.Name()),
		Token:     opts.Token,
	}

	return file, nil
}

// Checksum checksums a given File for a given User, using a specific
// algorithm. The checksums data is saved on File object.
func (i *FileInfo) Checksum(algo string) error {
	if i.IsDir {
		return fberrors.ErrIsDirectory
	}

	if i.Checksums == nil {
		i.Checksums = map[string]string{}
	}

	reader, err := i.Fs.Open(i.Path)
	if err != nil {
		return err
	}
	defer reader.Close()

	var h hash.Hash

	switch algo {
	case "md5":
		h = md5.New()
	case "sha1":
		h = sha1.New()
	case "sha256":
		h = sha256.New()
	case "sha512":
		h = sha512.New()
	default:
		return fberrors.ErrInvalidOption
	}

	_, err = io.Copy(h, reader)
	if err != nil {
		return err
	}

	i.Checksums[algo] = hex.EncodeToString(h.Sum(nil))
	return nil
}

func (i *FileInfo) RealPath() string {
	if realPathFs, ok := i.Fs.(interface {
		RealPath(name string) (fPath string, err error)
	}); ok {
		realPath, err := realPathFs.RealPath(i.Path)
		if err == nil {
			return realPath
		}
	}

	return i.Path
}

func (i *FileInfo) detectType(modify, saveContent, readHeader bool, calcImgRes bool) error {
	if IsNamedPipe(i.Mode) {
		i.Type = "blob"
		return nil
	}
	// failing to detect the type should not return error.
	// imagine the situation where a file in a dir with thousands
	// of files couldn't be opened: we'd have immediately
	// a 500 even though it doesn't matter. So we just log it.

	extMime := mime.TypeByExtension(i.Extension)
	mimetype := extMime

	// The header buffer is read LAZILY — only when a classification branch
	// actually needs it. For files whose extension already yields a definitive
	// type (image / video / audio / pdf / text-*), we never open the file at
	// all. That's the difference between a fast listing and one that opens
	// every single file in the directory just to sniff its type — painfully
	// slow on network/NAS mounts, where each open is a round-trip. Behavior is
	// unchanged: the buffer is still only consulted in the exact same spots,
	// and still only when `readHeader` is set.
	var buffer []byte
	var bufferRead bool
	header := func() []byte {
		if !bufferRead && readHeader {
			buffer = i.readFirstBytes()
			i.headerRead = buffer != nil
			bufferRead = true
		}
		return buffer
	}

	if readHeader && mimetype == "" {
		mimetype = http.DetectContentType(header())
	}

	// A playlist has an audio MIME type but it's a text file: there is no sound
	// or cover in it. As text it can be read, and it stays out of play queues.
	if isPlaylist(i.Name) {
		mimetype = "text/plain"
	}

	switch {
	case strings.HasPrefix(mimetype, "video"):
		i.Type = "video"
		if !i.inListing { // the player asks for one file's; a listing for none
			i.detectSubtitles()
		}
		return nil
	case strings.HasPrefix(mimetype, "audio"):
		i.Type = "audio"
		return nil
	case strings.HasPrefix(mimetype, "image"):
		i.Type = "image"
		if calcImgRes {
			resolution, err := calculateImageResolution(i.Fs, i.Path)
			if err != nil {
				log.Printf("Error calculating image resolution: %v", err)
			} else {
				i.Resolution = resolution
			}
		}
		return nil
	case strings.HasSuffix(mimetype, "pdf"):
		i.Type = "pdf"
		return nil
	// Text classification. The `!isBinary(header())` clause is a fallback that
	// rescues text files whose MIME isn't `text/*` (e.g. application/json).
	// It MUST call `header()` (the lazy reader), not the bare `buffer` var:
	// `buffer` is only populated when `header()` was already invoked, and that
	// only happens above when `mimetype == ""` (the DetectContentType branch).
	// A registered non-text `application/*` MIME (zip, 7z, tar, gzip, rar…)
	// skips that branch, so `buffer` would still be nil here and `isBinary(nil)`
	// returns false — which previously mis-classified every such archive as
	// "text" and dumped raw bytes into the text viewer (WS3). `header()` reads
	// the real first bytes (when readHeader is set) so archives fall through to
	// the blob/no-preview card instead.
	// But when the content sniff returned "application/octet-stream" — Go's
	// explicit "this is unknown/binary" verdict — trust it and fall through
	// to the blob (download) card instead of letting the heuristic force a
	// text preview on an unknown file. `text/*` MIMEs (incl. extensionless
	// files DetectContentType reads as text/plain) still preview as text.
	// An empty file with an UNKNOWN extension otherwise sniffs as text/plain
	// (Go's DetectContentType verdict for empty input) and wrongly opens the
	// text editor — `file.nothing` / `file.fjksf` are blobs, not text. Empty
	// files with a known text extension (e.g. a fresh `.txt`) stay editable.
	case extMime == "" && i.Size == 0:
		i.Type = "blob"
	case mimetype != "application/octet-stream" &&
		(strings.HasPrefix(mimetype, "text") || !isBinary(header())) &&
		i.Size <= maxTextSize:
		i.Type = "text"

		if !modify {
			i.Type = "textImmutable"
		}

		if saveContent {
			afs := &afero.Afero{Fs: i.Fs}
			content, err := afs.ReadFile(i.Path)
			if err != nil {
				return err
			}

			i.Content = string(content)
		}
		return nil
	default:
		i.Type = "blob"
	}

	return nil
}

func isPlaylist(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".m3u", ".m3u8", ".pls":
		return true
	}
	return false
}

func calculateImageResolution(fSys afero.Fs, filePath string) (*ImageResolution, error) {
	file, err := fSys.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cErr := file.Close(); cErr != nil {
			log.Printf("Failed to close file: %v", cErr)
		}
	}()

	config, _, err := image.DecodeConfig(file)
	if err != nil {
		return nil, err
	}

	return &ImageResolution{
		Width:  config.Width,
		Height: config.Height,
	}, nil
}

func (i *FileInfo) readFirstBytes() []byte {
	reader, err := i.Fs.Open(i.Path)
	if err != nil {
		log.Print(err)
		i.Type = "blob"
		return nil
	}
	defer reader.Close()

	buffer := make([]byte, 512)
	n, err := reader.Read(buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		log.Print(err)
		i.Type = "blob"
		return nil
	}

	return buffer[:n]
}

func (i *FileInfo) detectSubtitles() {
	if i.Type != "video" {
		return
	}

	i.Subtitles = []string{}
	ext := filepath.Ext(i.Path)

	// detect multiple languages. Base*.vtt
	parentDir := strings.TrimRight(i.Path, i.Name)
	dir, err := readDir(i.Fs, parentDir)
	if err != nil {
		return
	}

	base := strings.TrimSuffix(i.Name, ext)
	for _, f := range dir {
		// load all supported subtitles from subs directories
		// should cover all instances of subtitle distributions
		// like tv-shows with multiple episodes in single dir
		if f.IsDir() && reSubDirs.MatchString(f.Name()) {
			subsDir := path.Join(parentDir, f.Name())
			i.loadSubtitles(subsDir, base, true)
		} else if isSubtitleMatch(f, base) {
			i.addSubtitle(path.Join(parentDir, f.Name()))
		}
	}
}

func (i *FileInfo) loadSubtitles(subsPath, baseName string, recursive bool) {
	dir, err := afero.ReadDir(i.Fs, subsPath)
	if err == nil {
		for _, f := range dir {
			if isSubtitleMatch(f, "") {
				i.addSubtitle(path.Join(subsPath, f.Name()))
			} else if f.IsDir() && recursive && strings.HasPrefix(f.Name(), baseName) {
				subsDir := path.Join(subsPath, f.Name())
				i.loadSubtitles(subsDir, baseName, false)
			}
		}
	}
}

func IsSupportedSubtitle(fileName string) bool {
	return reSubExts.MatchString(fileName)
}

func isSubtitleMatch(f fs.FileInfo, baseName string) bool {
	return !f.IsDir() && strings.HasPrefix(f.Name(), baseName) &&
		IsSupportedSubtitle(f.Name())
}

func (i *FileInfo) addSubtitle(fPath string) {
	i.Subtitles = append(i.Subtitles, fPath)
}

func (i *FileInfo) readListing(checker rules.Checker, readHeader bool, calcImgRes bool) error {
	dir, err := readDir(i.Fs, i.Path)
	if err != nil {
		return err
	}

	listing := &Listing{
		Items:    []*FileInfo{},
		NumDirs:  0,
		NumFiles: 0,
	}

	// Phase 1 — build the FileInfo entries (cheap: ReadDir already stat'd
	// them; this loop does no per-file I/O beyond resolving symlinks).
	type entry struct {
		file          *FileInfo
		isInvalidLink bool
	}
	entries := make([]entry, 0, len(dir))
	for _, f := range dir {
		name := f.Name()
		fPath := path.Join(i.Path, name)

		// 2.4.0 Stage 2: trash directories never appear in listings — the
		// recycle bin has its own view backed by the trash index, and showing
		// the raw payload dir would invite people to "delete" it (which would
		// orphan the index). Name kept in sync with trash.Dirname.
		if name == ".trash" && f.IsDir() {
			continue
		}

		if !checker.Check(fPath) {
			continue
		}

		isSymlink, isInvalidLink := false, false
		if IsSymlink(f.Mode()) {
			isSymlink = true
			// It's a symbolic link. We try to follow it. If it doesn't work,
			// we stay with the link information instead of the target's.
			info, err := i.Fs.Stat(fPath)
			if err == nil {
				f = info
			} else {
				isInvalidLink = true
			}
		}

		file := &FileInfo{
			Fs:        i.Fs,
			Name:      name,
			Size:      f.Size(),
			ModTime:   f.ModTime(),
			Mode:      f.Mode(),
			IsDir:     f.IsDir(),
			IsSymlink: isSymlink,
			Extension: filepath.Ext(name),
			Path:      fPath,
		}

		if !file.IsDir && strings.HasPrefix(mime.TypeByExtension(file.Extension), "image/") && calcImgRes &&
			!noGoDecoder[strings.ToLower(file.Extension)] {
			resolution, err := calculateImageResolution(file.Fs, file.Path)
			if err != nil {
				log.Printf("Error calculating resolution for image %s: %v", file.Path, err)
			} else {
				file.Resolution = resolution
			}
		}

		entries = append(entries, entry{file: file, isInvalidLink: isInvalidLink})
	}

	// Phase 2 — detect file types, several at a time: a file whose type its
	// name doesn't settle has to be read (see detectListedType). Each call
	// touches only its own file and its own slot in `dropped`.
	dropped := make([]bool, len(entries))
	forEach(len(entries), func(idx int) {
		file := entries[idx].file
		switch {
		case file.IsDir:
			return
		case entries[idx].isInvalidLink:
			file.Type = "invalid_link"
			return
		}
		if err := file.detectListedType(readHeader); err != nil {
			// RC-17: a single file failing type detection must NOT 500
			// the whole listing. The common trigger is the file being
			// moved/deleted between readdir and now (detectType opens
			// it to sniff the MIME type). Drop a vanished file; keep
			// any other failure in the listing with no detected type.
			if errors.Is(err, fs.ErrNotExist) {
				dropped[idx] = true
				return
			}
			log.Printf("Skipping type detection for %s: %v", file.Path, err)
		}
	})

	// Phase 3 — assemble the listing in the original (deterministic) order;
	// ApplySort orders it afterward.
	for idx := range entries {
		if dropped[idx] {
			continue
		}
		file := entries[idx].file
		if file.IsDir {
			listing.NumDirs++
		} else {
			listing.NumFiles++
		}
		listing.Items = append(listing.Items, file)
	}

	i.Listing = listing
	return nil
}

// readDir lists a folder, sorted by name. The files are examined several at a
// time: on a disk each one may be a seek. One that can't be read is left out.
func readDir(afs afero.Fs, dirname string) ([]os.FileInfo, error) {
	file, err := afs.Open(dirname)
	if err != nil {
		return nil, err
	}
	names, err := file.Readdirnames(-1)
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	sort.Strings(names)

	infos := make([]os.FileInfo, len(names))
	forEach(len(names), func(n int) {
		fPath := path.Join(dirname, names[n])
		info, err := lstatIfPossible(afs, fPath)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) { // gone since: nothing to say
				log.Printf("Skipping inaccessible file %s: %v", fPath, err)
			}
			return
		}
		infos[n] = info
	})
	return slices.DeleteFunc(infos, func(f os.FileInfo) bool { return f == nil }), nil
}

// listWorkers is how many files of a folder are examined at a time.
const listWorkers = 16

// forEach calls fn for 0 to n-1, several at a time.
func forEach(n int, fn func(int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(n, listWorkers) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				fn(i)
			}
		}()
	}
	wg.Wait()
}

func lstatIfPossible(afs afero.Fs, name string) (os.FileInfo, error) {
	if lstaterFs, ok := afs.(afero.Lstater); ok {
		info, _, err := lstaterFs.LstatIfPossible(name)
		return info, err
	}

	return afs.Stat(name)
}

// noGoDecoder lists image types Go can't read the dimensions of (they're
// converted by an external tool for previews), so the listing doesn't try.
var noGoDecoder = map[string]bool{".heic": true, ".heif": true, ".avif": true}
