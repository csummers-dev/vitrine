package fbhttp

import (
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/csummers-dev/vitrine/v4/events"
	"github.com/csummers-dev/vitrine/v4/usagetree"
)

const (
	usageTreeTTL        = 2 * time.Minute
	usageTreeMaxEntries = 32
)

type usageTreeEntry struct {
	res *usagetree.Result
	at  time.Time
	// stale is set once a file has changed since the walk began.
	stale bool
}

// usageTreeCache keeps recent trees so moving around the Storage view
// doesn't re-walk the disk. A file change, or the TTL running out (for changes
// nobody reported), marks a tree stale rather than dropping it: measuring a big
// library takes minutes, and on a server that is always downloading something
// it would never be there to show. The client shows the stale tree and asks for
// a fresh one.
type usageTreeCache struct {
	mu      sync.Mutex
	entries map[string]usageTreeEntry
	sf      singleflight.Group
	now     func() time.Time
	// changes counts file changes, to notice one that happens during a walk.
	changes uint64
}

func newUsageTreeCache(subscribe func(func(events.Event)) func()) *usageTreeCache {
	c := &usageTreeCache{entries: map[string]usageTreeEntry{}, now: time.Now}
	if subscribe != nil {
		subscribe(c.onEvent) // server lifetime: never unsubscribed
	}
	return c
}

func (c *usageTreeCache) onEvent(e events.Event) {
	switch e.(type) {
	case events.FileCreated, events.FileDeleted, events.FileUploaded,
		events.FileModified, events.FileRenamed, events.FileMoved,
		events.FileCopied, events.FilesChanged:
		c.mu.Lock()
		c.changes++
		for k, e := range c.entries {
			e.stale = true
			c.entries[k] = e
		}
		c.mu.Unlock()
	}
}

// get returns the tree for key: from the cache (possibly stale) or, with fresh
// set or nothing cached, from build. Callers that need the same build share it.
func (c *usageTreeCache) get(key string, fresh bool, build func() (*usagetree.Result, error)) (usageTreeEntry, error) {
	if !fresh {
		c.mu.Lock()
		e, ok := c.entries[key]
		c.mu.Unlock()
		if ok {
			e.stale = e.stale || c.now().Sub(e.at) >= usageTreeTTL
			return e, nil
		}
	}
	v, err, _ := c.sf.Do(key, func() (any, error) {
		c.mu.Lock()
		before := c.changes
		c.mu.Unlock()
		res, err := build()
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		e := usageTreeEntry{res: res, at: c.now(), stale: c.changes != before}
		if _, ok := c.entries[key]; !ok && len(c.entries) >= usageTreeMaxEntries {
			c.evictOldest()
		}
		c.entries[key] = e
		return e, nil
	})
	if err != nil {
		return usageTreeEntry{}, err
	}
	return v.(usageTreeEntry), nil
}

func (c *usageTreeCache) evictOldest() {
	var oldest string
	var at time.Time
	for k, e := range c.entries {
		if oldest == "" || e.at.Before(at) {
			oldest, at = k, e.at
		}
	}
	delete(c.entries, oldest)
}
