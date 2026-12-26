package fbhttp

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/spf13/afero"

	"github.com/csummers-dev/vitrine/v4/files"
	"github.com/csummers-dev/vitrine/v4/trash"
	"github.com/csummers-dev/vitrine/v4/usagetree"
)

// usageTreeResponse is GET /api/usage/tree{path} (4.0 Phase 5.1): what uses
// space under a folder, for the Storage view's treemap and largest-files list.
type usageTreeResponse struct {
	*usagetree.Result
	ComputedAt time.Time `json:"computedAt"`
	// Stale means files have changed since, or it's been a while. The client
	// shows this result and asks again with refresh=1.
	Stale bool `json:"stale,omitempty"`
	// Disk is the volume holding the folder; omitted when unknown.
	Disk *DiskUsageResponse `json:"disk,omitempty"`
}

// usageTreeWorkers is how many folders are read at once. Enough to keep several
// disks busy, few enough to leave room for everything else reading from them.
const usageTreeWorkers = 8

// buildUsageTree measures root in the user's filesystem, honoring their
// rules and leaving out the hidden recycle bin.
func buildUsageTree(afs afero.Fs, root string, depth int, allowed func(string) bool) (*usagetree.Result, error) {
	return usagetree.Build(
		usagetree.ParallelWalk(func(dir string) ([]fs.FileInfo, error) {
			f, err := afs.Open(dir)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			return f.Readdir(-1)
		}, usageTreeWorkers),
		root,
		usagetree.Options{
			Depth:   depth,
			Allowed: allowed,
			SkipDir: func(name string) bool { return name == trash.Dirname },
			Kind:    searchKind,
		},
	)
}

// usageTreeHandler serves the size tree under a folder. depth (1–4,
// default 2) picks how many levels get their own blocks. A result from the
// cache can be marked stale; refresh=1 measures again and waits for that.
func usageTreeHandler(cache *usageTreeCache) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		root := path.Clean("/" + r.URL.Path)
		if !d.Check(root) {
			return http.StatusForbidden, nil
		}
		info, err := d.user.Fs.Stat(root)
		if err != nil {
			return errToStatus(err), err
		}
		if !info.IsDir() {
			return http.StatusBadRequest, errors.New("usage tree: not a folder")
		}
		depth, _ := strconv.Atoi(r.URL.Query().Get("depth"))
		depth = min(max(depth, 1), 4)
		if r.URL.Query().Get("depth") == "" {
			depth = 2
		}

		key := strconv.FormatUint(uint64(d.user.ID), 10) + "\x00" + root + "\x00" + strconv.Itoa(depth)
		e, err := cache.get(key, r.URL.Query().Get("refresh") == "1", func() (*usagetree.Result, error) {
			return buildUsageTree(d.user.Fs, root, depth, d.Check)
		})
		if err != nil {
			return http.StatusInternalServerError, err
		}

		out := usageTreeResponse{Result: e.res, ComputedAt: e.at, Stale: e.stale}
		if fi, ferr := files.NewFileInfo(&files.FileOptions{
			Fs: d.user.Fs, Path: root, Checker: d,
		}); ferr == nil {
			if u, uerr := disk.UsageWithContext(r.Context(), fi.RealPath()); uerr == nil {
				out.Disk = &DiskUsageResponse{Total: u.Total, Used: u.Used}
			}
		}
		return renderJSON(w, r, out)
	})
}
