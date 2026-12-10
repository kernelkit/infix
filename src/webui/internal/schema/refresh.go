package schema

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"infix/webui/internal/restconf"
)

// Cache holds a lazily-loaded schema Manager and refreshes it at startup.
// All methods are safe for concurrent use.
type Cache struct {
	mu      sync.RWMutex
	manager *Manager
	syncing bool      // guarded by mu
	stage   Stage     // guarded by mu, where the last refresh failed
	failed  time.Time // guarded by mu, when it did
	fails   int       // guarded by mu, how many in a row did, see refresh
	fixed   bool      // guarded by mu, the schema came from LoadFile
	gated   bool      // guarded by mu, a fixed schema has the device's features
	dir     string
	version string // image version the cached files belong to
	rc      restconf.Fetcher
}

// NewCache creates a Cache for the YANG files of the given image version,
// empty when unknown.
// Call LoadFromCacheBackground at startup, then RefreshBackground after login.
func NewCache(rc restconf.Fetcher, dir, version string) *Cache {
	return &Cache{rc: rc, dir: dir, version: version}
}

// dropStale empties the cache when another image version wrote it.  The
// YANG files ship with the image, and a module's revision does not always
// change when its text does, so the version is the only reliable key.
func (c *Cache) dropStale() error {
	if c.version == "" {
		return nil
	}
	stamp := filepath.Join(c.dir, ".version")
	if b, err := os.ReadFile(stamp); err == nil && strings.TrimSpace(string(b)) == c.version {
		return nil
	}
	log.Printf("schema: cache in %s is for another image, dropped", c.dir)
	return c.drop()
}

// drop empties the cache directory and stamps it for this image, so the
// next Refresh downloads every module again.
func (c *Cache) drop() error {
	if err := os.RemoveAll(c.dir); err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0750); err != nil {
		return err
	}
	if c.version == "" {
		return nil
	}
	stamp := filepath.Join(c.dir, ".version")
	return os.WriteFile(stamp, []byte(c.version+"\n"), 0640)
}

// LoadFile loads a schema compiled when the image was built.  It holds the
// modules the device has, so after this Refresh only asks for the features.
func (c *Cache) LoadFile(path string) error {
	mgr, err := Read(path)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.manager = mgr
	c.fixed = true
	c.mu.Unlock()
	return nil
}

// LoadFromCache parses whatever .yang files are already in the cache
// directory.  It makes no HTTP requests and needs no credentials.
// This is fast — suitable for server startup.  If the directory is empty
// or has too few files to form a useful schema, the Manager is left nil.
func (c *Cache) LoadFromCache() error {
	if err := c.dropStale(); err != nil {
		return fmt.Errorf("schema: cache version check: %w", err)
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // nothing cached yet — that is fine
		}
		return err
	}
	var count int
	for _, e := range entries {
		if !e.IsDir() && len(e.Name()) > 5 { // len(".yang") == 5
			if e.Name()[len(e.Name())-5:] == ".yang" {
				count++
			}
		}
	}
	if count == 0 {
		return nil // empty cache — wait for first Refresh
	}

	mgr, err := Load(c.dir)
	if err != nil {
		// A broken file would fail every start, drop the lot and let
		// the next Refresh fetch a fresh copy.
		if derr := c.drop(); derr != nil {
			return fmt.Errorf("schema: load from cache: %w (and dropping it: %v)", err, derr)
		}
		return fmt.Errorf("schema: load from cache: %w, cache dropped", err)
	}
	c.mu.Lock()
	c.manager = mgr
	c.mu.Unlock()
	log.Printf("schema: loaded %d cached YANG file(s) from %s", count, c.dir)
	return nil
}

// LoadFromCacheBackground calls LoadFromCache in a goroutine. Errors are logged.
func (c *Cache) LoadFromCacheBackground() {
	go func() {
		if err := c.LoadFromCache(); err != nil {
			log.Printf("schema: cache load failed: %v", err)
		}
	}()
}

// Stage is the step of a refresh that failed.
type Stage int

const (
	StageNone  Stage = iota // the last refresh worked, or none has finished
	StageStore              // the cache directory could not be made
	StageFetch              // the device did not hand out its modules
	StageLoad               // the modules did not compile
)

// Refresh downloads any missing YANG files from the device (credentials must
// be present in ctx) and then reloads the schema Manager.
// Only one refresh runs at a time; concurrent calls return immediately.
// Where a failure happened is kept for Failed until a refresh works, so
// that a page which waits for the schema shows it steadily across the
// retries.
func (c *Cache) Refresh(ctx context.Context) error {
	c.mu.Lock()
	if c.syncing || c.gated {
		c.mu.Unlock()
		return nil
	}
	c.syncing = true
	c.mu.Unlock()
	return c.refresh(ctx, false)
}

// refresh is Refresh for a caller that has set syncing.  A retry that
// fails lengthens the wait for the next one.  Any other refresh comes
// with a login and starts the count over, so that the failures of one
// user do not keep the next one waiting.
func (c *Cache) refresh(ctx context.Context, retry bool) (err error) {
	stage := StageNone
	defer func() {
		c.mu.Lock()
		c.syncing = false
		c.stage = stage
		switch {
		case err == nil:
			c.fails = 0
		case retry:
			c.fails++
		default:
			c.fails = 1
		}
		if err != nil {
			c.failed = time.Now()
		}
		c.mu.Unlock()
	}()
	stage, err = c.sync(ctx)
	return err
}

// sync does the work of a refresh and says where it failed.
func (c *Cache) sync(ctx context.Context) (Stage, error) {
	c.mu.RLock()
	fixed := c.fixed
	c.mu.RUnlock()

	// A compiled schema has the modules, only the features are missing
	if fixed {
		mods, err := listModules(ctx, c.rc)
		if err != nil {
			return StageFetch, fmt.Errorf("schema refresh: features: %w", err)
		}
		c.mu.Lock()
		c.manager = c.manager.WithFeatures(FeatureSet(mods))
		c.gated = true
		c.mu.Unlock()
		return StageNone, nil
	}

	// FetchModules makes the directory as well, this is to tell a
	// failure of the host from one of the device.
	if err := os.MkdirAll(c.dir, 0750); err != nil {
		return StageStore, fmt.Errorf("schema refresh: cache dir: %w", err)
	}
	if _, err := FetchModules(ctx, c.rc, c.dir); err != nil {
		return StageFetch, fmt.Errorf("schema refresh: fetch: %w", err)
	}

	mgr, err := Load(c.dir)
	if err != nil {
		if derr := c.drop(); derr != nil {
			return StageLoad, fmt.Errorf("schema refresh: load: %w (and dropping the cache: %v)", err, derr)
		}
		return StageLoad, fmt.Errorf("schema refresh: load: %w, cache dropped", err)
	}

	c.mu.Lock()
	c.manager = mgr
	c.mu.Unlock()

	log.Printf("schema: refreshed successfully from %s", c.dir)
	return StageNone, nil
}

// RefreshBackground calls Refresh in a goroutine. Errors are logged.
// The context's values (credentials) are preserved but its cancellation is
// detached so the goroutine is not killed when the originating HTTP request
// completes.
func (c *Cache) RefreshBackground(ctx context.Context) {
	detached := context.WithoutCancel(ctx)
	go func() {
		if err := c.Refresh(detached); err != nil {
			log.Printf("schema: background refresh failed: %v", err)
		}
	}()
}

// Manager returns the current Manager, or nil if not yet loaded.
func (c *Cache) Manager() *Manager {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.manager
}

// A refresh that failed is left alone for retryInterval, twice as long
// for each further retry that fails, up to retryMax.
const (
	retryInterval = 15 * time.Second
	retryMax      = 4 * time.Minute
)

// Retry starts a refresh in the background when the last one failed, not
// too recently, and none is on its way.  The schema pages call it on each
// request, so a failure that passes, such as a device that was still
// starting, heals without a new login.  The first refresh is still the
// one the login starts.
func (c *Cache) Retry(ctx context.Context) {
	// Taken here, under the lock, so that two requests which come at
	// the same time start one refresh between them.
	c.mu.Lock()
	due := c.retryDue(time.Now())
	if due {
		c.syncing = true
	}
	c.mu.Unlock()
	if !due {
		return
	}
	detached := context.WithoutCancel(ctx)
	go func() {
		if err := c.refresh(detached, true); err != nil {
			log.Printf("schema: retry failed: %v", err)
		}
	}()
}

// retryDue is for a caller that holds mu.  Modules that do not compile
// are not asked for again: the cache is empty after that, every retry
// would download them all to fail the same way.  The next login tries.
func (c *Cache) retryDue(now time.Time) bool {
	if c.stage == StageNone || c.stage == StageLoad || c.syncing {
		return false
	}
	wait := retryMax
	if c.fails <= 5 { // 15 s << 4 is retryMax
		wait = retryInterval << (c.fails - 1)
	}
	return now.Sub(c.failed) >= wait
}

// Failed returns where the last refresh failed, StageNone when it worked
// or none has finished.  The reason is in the log.
func (c *Cache) Failed() Stage {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.stage
}
