package fbhttp

import (
	"testing"
	"time"

	"github.com/csummers-dev/vitrine/v4/events"
	"github.com/csummers-dev/vitrine/v4/usagetree"
)

func TestUsageTreeCache(t *testing.T) {
	var deliver func(events.Event)
	c := newUsageTreeCache(func(fn func(events.Event)) func() {
		deliver = fn
		return func() {}
	})
	clock := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return clock }
	builds := 0
	build := func() (*usagetree.Result, error) {
		builds++
		return &usagetree.Result{Root: &usagetree.Node{Size: int64(builds)}}, nil
	}

	get := func(key string, fresh bool) usageTreeEntry {
		t.Helper()
		e, err := c.get(key, fresh, build)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}

	get("k", false)
	if e := get("k", false); builds != 1 || e.stale {
		t.Fatalf("cached tree: %d builds, stale %v", builds, e.stale)
	}
	if e := get("k", true); builds != 2 || e.stale { // refresh=1
		t.Fatalf("refresh: %d builds, stale %v", builds, e.stale)
	}

	// Old, or changed since: still served at once, but marked.
	clock = clock.Add(usageTreeTTL + time.Second)
	if e := get("k", false); builds != 2 || !e.stale {
		t.Errorf("expired: %d builds, stale %v", builds, e.stale)
	}
	get("k", true)
	deliver(events.FilesChanged{Dir: "/x"})
	if e := get("k", false); builds != 3 || !e.stale || e.res.Root.Size != 3 {
		t.Errorf("after a change: %d builds, stale %v", builds, e.stale)
	}
	if e := get("k", true); builds != 4 || e.stale {
		t.Errorf("refreshed after a change: %d builds, stale %v", builds, e.stale)
	}

	// A change while measuring may or may not be in the result.
	e, err := c.get("busy", false, func() (*usagetree.Result, error) {
		deliver(events.FilesChanged{Dir: "/x"})
		return build()
	})
	if err != nil || !e.stale {
		t.Errorf("changed during the walk: stale %v, err %v", e.stale, err)
	}

	for i := range usageTreeMaxEntries + 5 {
		get(string(rune('a'+i)), false)
	}
	if len(c.entries) > usageTreeMaxEntries {
		t.Errorf("cache grew to %d entries", len(c.entries))
	}
}
