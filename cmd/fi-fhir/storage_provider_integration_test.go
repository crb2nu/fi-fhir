//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"slices"
	"sort"
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/storage"
)

// TestIntegration_StorageProvider_MinIO drives every storage.Provider operation
// on a MinIOProvider against the real service container. All objects live under
// a per-run prefix that t.Cleanup empties, so `-count=2` proves both cleanup and
// isolation: the second run must find nothing left by the first.
func TestIntegration_StorageProvider_MinIO(t *testing.T) {
	cfg := minioStorageConfig(t)

	provider, err := storage.NewMinIOProvider(cfg)
	if err != nil {
		t.Fatalf("NewMinIOProvider(%s): %v", cfg.Endpoint, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	exists, err := provider.BucketExists(ctx, cfg.DefaultBucket)
	if err != nil {
		t.Fatalf("BucketExists(%s): %v", cfg.DefaultBucket, err)
	}
	if !exists {
		if err := provider.CreateBucket(ctx, cfg.DefaultBucket); err != nil {
			t.Fatalf("CreateBucket(%s): %v", cfg.DefaultBucket, err)
		}
	}

	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("random prefix: %v", err)
	}
	runPrefix := "TestIntegration_StorageProvider/" + hex.EncodeToString(suffix) + "/"

	// Before anything is written the prefix must be empty; a collision here
	// would make every later assertion meaningless.
	if leftover, err := provider.ListRecursive(ctx, runPrefix); err != nil {
		t.Fatalf("ListRecursive: pre-run listing of %s: %v", runPrefix, err)
	} else if len(leftover) != 0 {
		t.Fatalf("ListRecursive: pre-run prefix %s already holds %d objects", runPrefix, len(leftover))
	}

	t.Cleanup(func() {
		// The test context is cancelled by the time cleanups run.
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()

		objs, err := provider.ListRecursive(cctx, runPrefix)
		if err != nil {
			t.Errorf("ListRecursive: cleanup listing of %s: %v", runPrefix, err)
			return
		}
		for _, obj := range objs {
			if err := provider.Delete(cctx, "s3://"+obj.Path); err != nil {
				t.Errorf("Delete: cleanup of s3://%s: %v", obj.Path, err)
			}
		}
		left, err := provider.ListRecursive(cctx, runPrefix)
		if err != nil {
			t.Errorf("ListRecursive: post-cleanup listing of %s: %v", runPrefix, err)
			return
		}
		if len(left) != 0 {
			t.Errorf("ListRecursive: %d objects left under %s after cleanup: %v", len(left), runPrefix, fileInfoPaths(left))
		}
	})

	forms := []struct {
		name string
		// base is the path prefix handed to the provider; key is the object key
		// it must resolve to inside the default bucket.
		base string
		key  string
	}{
		{name: "s3_url", base: "s3://" + cfg.DefaultBucket + "/" + runPrefix + "s3/", key: runPrefix + "s3/"},
		{name: "default_bucket", base: runPrefix + "default/", key: runPrefix + "default/"},
	}

	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			exercisePathForm(ctx, t, provider, cfg.DefaultBucket, form.base, form.key)
		})
	}
}

func exercisePathForm(ctx context.Context, t *testing.T, provider *storage.MinIOProvider, bucket, base, key string) {
	t.Helper()

	payloads := map[string][]byte{
		"a.txt":     []byte("storage provider integration: a\n"),
		"sub/b.txt": []byte("storage provider integration: nested b, longer payload\n"),
	}
	names := []string{"a.txt", "sub/b.txt"}

	for _, name := range names {
		body := payloads[name]
		if err := provider.Put(ctx, base+name, bytes.NewReader(body), int64(len(body))); err != nil {
			t.Fatalf("Put: %s: %v", base+name, err)
		}
	}

	for _, name := range names {
		rc, err := provider.Open(ctx, base+name)
		if err != nil {
			t.Fatalf("Open: %s: %v", base+name, err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("Open: reading %s: %v", base+name, err)
		}
		if !bytes.Equal(got, payloads[name]) {
			t.Errorf("Open: %s returned %q, want %q", base+name, got, payloads[name])
		}
	}

	for _, name := range names {
		info, err := provider.Stat(ctx, base+name)
		if err != nil {
			t.Fatalf("Stat: %s: %v", base+name, err)
		}
		if info.Size != int64(len(payloads[name])) {
			t.Errorf("Stat: %s size = %d, want %d", base+name, info.Size, len(payloads[name]))
		}
		if info.IsDir {
			t.Errorf("Stat: %s reported IsDir", base+name)
		}
	}

	listed, err := provider.List(ctx, base)
	if err != nil {
		t.Fatalf("List: %s: %v", base, err)
	}
	wantList := []string{bucket + "/" + key + "a.txt", bucket + "/" + key + "sub/"}
	if got := fileInfoPaths(listed); !slices.Equal(got, wantList) {
		t.Errorf("List: %s = %v, want %v (immediate children only, not sub/b.txt)", base, got, wantList)
	}
	for _, info := range listed {
		wantDir := info.Path == bucket+"/"+key+"sub/"
		if info.IsDir != wantDir {
			t.Errorf("List: %s IsDir = %v, want %v", info.Path, info.IsDir, wantDir)
		}
	}

	recursive, err := provider.ListRecursive(ctx, base)
	if err != nil {
		t.Fatalf("ListRecursive: %s: %v", base, err)
	}
	wantRecursive := []string{bucket + "/" + key + "a.txt", bucket + "/" + key + "sub/b.txt"}
	if got := fileInfoPaths(recursive); !slices.Equal(got, wantRecursive) {
		t.Errorf("ListRecursive: %s = %v, want %v", base, got, wantRecursive)
	}

	if ok, err := provider.Exists(ctx, base+"a.txt"); err != nil {
		t.Fatalf("Exists: %s: %v", base+"a.txt", err)
	} else if !ok {
		t.Errorf("Exists: %s = false after Put, want true", base+"a.txt")
	}
	if ok, err := provider.Exists(ctx, base+"missing.txt"); err != nil {
		t.Fatalf("Exists: %s: %v", base+"missing.txt", err)
	} else if ok {
		t.Errorf("Exists: %s = true for an object never written, want false", base+"missing.txt")
	}

	for _, name := range names {
		if err := provider.Delete(ctx, base+name); err != nil {
			t.Fatalf("Delete: %s: %v", base+name, err)
		}
		if ok, err := provider.Exists(ctx, base+name); err != nil {
			t.Fatalf("Delete: Exists check for %s: %v", base+name, err)
		} else if ok {
			t.Errorf("Delete: %s still exists after Delete", base+name)
		}
	}
	if err := provider.Delete(ctx, base+"a.txt"); err != nil {
		t.Errorf("Delete: second delete of %s = %v, want nil", base+"a.txt", err)
	}

	if left, err := provider.ListRecursive(ctx, base); err != nil {
		t.Fatalf("ListRecursive: %s after Delete: %v", base, err)
	} else if len(left) != 0 {
		t.Errorf("Delete: %d objects remain under %s: %v", len(left), base, fileInfoPaths(left))
	}
}

func fileInfoPaths(infos []storage.FileInfo) []string {
	paths := make([]string, 0, len(infos))
	for _, info := range infos {
		paths = append(paths, info.Path)
	}
	sort.Strings(paths)
	return paths
}
