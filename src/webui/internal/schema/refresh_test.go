package schema

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadFromCacheDropsOtherImage(t *testing.T) {
	dir := t.TempDir()
	module := filepath.Join(dir, "example@2026-01-01.yang")
	if err := os.WriteFile(module, []byte("module example { namespace x; prefix x; }"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte("v1\n"), 0640); err != nil {
		t.Fatal(err)
	}

	// Same image: the file stays.
	if err := NewCache(nil, dir, "v1").LoadFromCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(module); err != nil {
		t.Fatalf("file dropped for the same image: %v", err)
	}

	// New image: the cache is emptied and re-stamped.
	if err := NewCache(nil, dir, "v2").LoadFromCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(module); !os.IsNotExist(err) {
		t.Fatalf("file kept across images: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".version")); string(b) != "v2\n" {
		t.Errorf("stamp = %q", b)
	}

	// Unknown version: nothing is touched.
	if err := NewCache(nil, dir, "").LoadFromCache(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".version")); string(b) != "v2\n" {
		t.Errorf("stamp changed with unknown version: %q", b)
	}
}

func TestRefreshKeepsFailure(t *testing.T) {
	// A cache directory that cannot be made fails before any request
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0640); err != nil {
		t.Fatal(err)
	}
	c := NewCache(nil, filepath.Join(file, "yang"), "")
	if c.Failed() != StageNone {
		t.Fatalf("Failed before a refresh: %v", c.Failed())
	}
	if c.retryDue(time.Now()) {
		t.Error("retry due before any refresh failed")
	}
	if c.Refresh(context.Background()) == nil {
		t.Fatal("Refresh worked without a cache directory")
	}
	if c.Failed() != StageStore {
		t.Errorf("Failed = %v, want StageStore", c.Failed())
	}

	// A retry waits out the interval, then is due
	at := c.failed
	if c.retryDue(at.Add(retryInterval - time.Second)) {
		t.Error("retry due before the interval")
	}
	if !c.retryDue(at.Add(retryInterval)) {
		t.Error("retry not due after the interval")
	}

	// Each retry that fails doubles the wait, up to retryMax
	c.syncing = true
	if c.refresh(context.Background(), true) == nil {
		t.Fatal("retry worked")
	}
	at = c.failed
	if c.retryDue(at.Add(retryInterval)) {
		t.Error("retry due after one interval, on the second failure")
	}
	if !c.retryDue(at.Add(2 * retryInterval)) {
		t.Error("retry not due after two intervals, on the second failure")
	}
	c.fails = 100
	if c.retryDue(at.Add(retryMax - time.Second)) {
		t.Error("retry due before retryMax")
	}
	if !c.retryDue(at.Add(retryMax)) {
		t.Error("retry not due at retryMax")
	}

	// A login starts the count over
	if c.Refresh(context.Background()) == nil {
		t.Fatal("Refresh worked")
	}
	if !c.retryDue(c.failed.Add(retryInterval)) {
		t.Error("retry not due one interval after a login that failed")
	}

	// One refresh at a time, and none for modules that do not compile
	c.syncing = true
	if c.retryDue(c.failed.Add(retryMax)) {
		t.Error("retry due during a refresh")
	}
	c.syncing = false
	c.stage = StageLoad
	if c.retryDue(c.failed.Add(retryMax)) {
		t.Error("retry due for modules that do not compile")
	}
}
