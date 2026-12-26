package files

import (
	"mime"
	"strings"
	"sync"
)

// Opening a folder used to read the start of every file whose kind its name
// doesn't settle (EPUBs, comics, archives, subtitles, .nfo …). On a hard disk
// that is a seek per file: a folder of 1,900 books took 15 seconds. A listing
// now goes by the name wherever it can, and remembers what it read elsewhere.
// Opening a file still reads the file itself (detectType).

// listedAsBlob are formats that are never text, whatever their MIME type.
var listedAsBlob = extSet(`
	.7z .ace .apk .appimage .arj .br .bz2 .cab .cb7 .cbr .cbt .cbz .cpio .deb
	.dmg .gz .iso .jar .lha .lz .lz4 .lzh .lzma .msi .pkg .rar .rpm .tar .tbz2
	.tgz .txz .war .xpi .xz .z01 .zip .zst
	.azw .azw3 .djvu .epub .kfx .lit .mobi
	.doc .docx .numbers .odg .odp .ods .odt .pages .ppt .pptx .xls .xlsb
	.xlsm .xlsx
	.class .dll .dylib .exe .o .pdb .pyc .so .wasm
	.eot .otf .ttf .woff .woff2
	.accdb .db .mdb .sqlite .sqlite3
	.3ds .chd .cia .cso .gba .gcm .n64 .nds .nes .nsp .nup .nsz .pbp .rvz .sfc
	.smc .vpk .wad .wbfs .wux .xci .z64
	.img .mdf .ova .qcow2 .vdi .vhd .vhdx .vmdk
	.blend .psd .torrent
`)

// listedAsText are text formats whose MIME type is missing or isn't "text/…".
var listedAsText = extSet(`
	.ass .bat .cfg .conf .cue .ini .js .json .jsonl .log .lrc .md .nfo .ps1 .sfv
	.sql .srt .ssa .toml .vtt .xml .yaml .yml
`)

func extSet(list string) map[string]bool {
	set := map[string]bool{}
	for _, ext := range strings.Fields(list) {
		set[ext] = true
	}
	return set
}

// maxTextSize is the largest file that opens as text.
const maxTextSize = 10 * 1024 * 1024 // 10 MB

// typeByName gives a file's type for a listing when its name is enough, or "".
func (i *FileInfo) typeByName() string {
	ext := strings.ToLower(i.Extension)
	switch {
	case IsNamedPipe(i.Mode), listedAsBlob[ext]:
		return "blob"
	case !listedAsText[ext]:
		return ""
	case i.Size > maxTextSize, i.Size == 0 && mime.TypeByExtension(i.Extension) == "":
		return "blob" // as detectType has it
	default:
		return "text"
	}
}

// detectListedType sets the type a file shows in a folder. Unlike detectType
// it reads the file only when nothing else settles it, and only once.
func (i *FileInfo) detectListedType(readHeader bool) error {
	if t := i.typeByName(); t != "" {
		i.Type = t
		return nil
	}
	i.inListing = true
	if !readHeader {
		return i.detectType(true, false, false, false)
	}

	key := typeKey{path: i.RealPath(), size: i.Size, modified: i.ModTime.UnixNano()}
	if t, ok := readTypes.get(key); ok {
		i.Type = t
		return nil
	}
	if err := i.detectType(true, false, true, false); err != nil {
		return err
	}
	if i.headerRead {
		readTypes.put(key, i.Type)
	}
	return nil
}

// typeKey names one version of a file: a change to it changes the key.
type typeKey struct {
	path     string
	size     int64
	modified int64
}

// typeCache remembers the types that took reading a file. It keeps two
// generations and drops the older one when the newer fills up.
type typeCache struct {
	mu       sync.Mutex
	max      int
	now, old map[typeKey]string
}

var readTypes = &typeCache{max: 50_000}

func (c *typeCache) get(k typeKey) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.now[k]; ok {
		return t, true
	}
	t, ok := c.old[k]
	if ok {
		c.add(k, t)
	}
	return t, ok
}

func (c *typeCache) put(k typeKey, t string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.add(k, t)
}

func (c *typeCache) add(k typeKey, t string) {
	if c.now == nil || len(c.now) >= c.max {
		c.old, c.now = c.now, map[typeKey]string{}
	}
	c.now[k] = t
}
