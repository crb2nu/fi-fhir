//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"strings"
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/storage"
)

// TestIntegration_StorageProvider_MinIOFailures is the failure half of
// TestIntegration_StorageProvider_MinIO: missing objects, a wrong secret key,
// a bucket that was never created, and a canceled context, all against the
// real service container. The one object it writes lives under a per-run
// prefix that t.Cleanup empties, so `-count=2` starts from a clean prefix.
func TestIntegration_StorageProvider_MinIOFailures(t *testing.T) {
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

	runID := randomHex(t, 8)
	runPrefix := "TestIntegration_StorageProviderFailures/" + runID + "/"
	base := "s3://" + cfg.DefaultBucket + "/" + runPrefix

	if leftover, err := provider.ListRecursive(ctx, base); err != nil {
		t.Fatalf("ListRecursive: pre-run listing of %s: %v", base, err)
	} else if len(leftover) != 0 {
		t.Fatalf("ListRecursive: pre-run prefix %s already holds %d objects", base, len(leftover))
	}

	t.Cleanup(func() {
		// The test context is cancelled by the time cleanups run.
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()

		objs, err := provider.ListRecursive(cctx, base)
		if err != nil {
			t.Errorf("ListRecursive: cleanup listing of %s: %v", base, err)
			return
		}
		for _, obj := range objs {
			if err := provider.Delete(cctx, "s3://"+obj.Path); err != nil {
				t.Errorf("Delete: cleanup of s3://%s: %v", obj.Path, err)
			}
		}
		left, err := provider.ListRecursive(cctx, base)
		if err != nil {
			t.Errorf("ListRecursive: post-cleanup listing of %s: %v", base, err)
			return
		}
		if len(left) != 0 {
			t.Errorf("ListRecursive: %d objects left under %s after cleanup: %v", len(left), base, fileInfoPaths(left))
		}
	})

	// A real object, so the wrong-credential and canceled-context cases fail
	// on something other than absence.
	present := base + "present.txt"
	body := []byte("storage provider failure paths\n")
	if err := provider.Put(ctx, present, bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatalf("Put: %s: %v", present, err)
	}

	t.Run("missing_object", func(t *testing.T) {
		missing := base + "missing.txt"
		wantPath := "s3://" + cfg.DefaultBucket + "/" + runPrefix + "missing.txt"

		if _, err := provider.Stat(ctx, missing); err == nil {
			t.Errorf("Stat(%s): want error, got nil", missing)
		} else if !strings.Contains(err.Error(), wantPath) {
			t.Errorf("Stat(%s): error %q does not name %s", missing, err, wantPath)
		}

		if ok, err := provider.Exists(ctx, missing); ok || err != nil {
			t.Errorf("Exists(%s) = %v, %v; want false, nil", missing, ok, err)
		}

		if err := provider.Delete(ctx, missing); err != nil {
			t.Errorf("Delete(%s): want nil for a missing object, got %v", missing, err)
		}

		for _, path := range []string{missing, base + "missing.ndjson.gz"} {
			rc, err := provider.Open(ctx, path)
			// Logged before the assertion: this line is the observed
			// behaviour the MR description reports.
			t.Logf("Open(%s): reader=%v err=%v", path, rc != nil, err)
			if err == nil {
				readErr := drainAndClose(rc)
				t.Errorf("Open(%s): want error at Open for a missing object, got nil (first Read error: %v)", path, readErr)
				continue
			}
			if rc != nil {
				t.Errorf("Open(%s): returned a non-nil reader alongside error %v", path, err)
			}
			if want := "object not found: " + path; !strings.Contains(err.Error(), want) {
				t.Errorf("Open(%s): error %q; want the Stat shape %q", path, err, want)
			}
		}
	})

	t.Run("wrong_secret_key", func(t *testing.T) {
		badCfg := cfg
		badCfg.SecretAccessKey = cfg.SecretAccessKey + "-wrong-" + runID
		bad, err := storage.NewMinIOProvider(badCfg)
		if err != nil {
			t.Fatalf("NewMinIOProvider(wrong secret): %v", err)
		}

		for _, path := range []string{present, base + "missing.txt"} {
			if _, err := bad.Stat(ctx, path); err == nil {
				t.Errorf("Stat(%s) with wrong secret: want error, got nil", path)
			} else if strings.Contains(err.Error(), "object not found") {
				t.Errorf("Stat(%s) with wrong secret reported absence: %v", path, err)
			}

			if ok, err := bad.Exists(ctx, path); err == nil {
				t.Errorf("Exists(%s) with wrong secret = %v, nil; want an error, never a clean answer", path, ok)
			}

			rc, err := bad.Open(ctx, path)
			if err == nil {
				readErr := drainAndClose(rc)
				t.Errorf("Open(%s) with wrong secret: want error at Open, got nil (first Read error: %v)", path, readErr)
			} else if strings.Contains(err.Error(), "object not found") {
				t.Errorf("Open(%s) with wrong secret reported absence: %v", path, err)
			}
		}

		if files, err := bad.List(ctx, base); err == nil {
			t.Errorf("List(%s) with wrong secret: want error, got %d entries", base, len(files))
		}

		put := base + "wrong-secret.txt"
		if err := bad.Put(ctx, put, bytes.NewReader(body), int64(len(body))); err == nil {
			t.Errorf("Put(%s) with wrong secret: want error, got nil", put)
		}
		if ok, err := provider.Exists(ctx, put); err != nil || ok {
			t.Errorf("Exists(%s) after rejected Put = %v, %v; want false, nil", put, ok, err)
		}
	})

	t.Run("missing_bucket", func(t *testing.T) {
		// Put is deliberately absent: it creates a missing bucket.
		bucket := "fi-fhir-missing-" + randomHex(t, 6)
		if ok, err := provider.BucketExists(ctx, bucket); err != nil || ok {
			t.Fatalf("BucketExists(%s) = %v, %v; want false, nil", bucket, ok, err)
		}

		// parsePath reads s3://<other>/key as a key under the default bucket,
		// so the missing bucket has to be this provider's default to be addressed.
		missingCfg := cfg
		missingCfg.DefaultBucket = bucket
		missingProvider, err := storage.NewMinIOProvider(missingCfg)
		if err != nil {
			t.Fatalf("NewMinIOProvider(bucket %s): %v", bucket, err)
		}

		prefix := "s3://" + bucket + "/" + runPrefix
		if files, err := missingProvider.List(ctx, prefix); err == nil {
			t.Errorf("List(%s): want error for a bucket that was never created, got %d entries", prefix, len(files))
		}

		path := prefix + "object.txt"
		if _, err := missingProvider.Stat(ctx, path); err == nil {
			t.Errorf("Stat(%s): want error for a bucket that was never created, got nil", path)
		}

		if ok, err := provider.BucketExists(ctx, bucket); err != nil || ok {
			t.Errorf("BucketExists(%s) after List/Stat = %v, %v; want false, nil", bucket, ok, err)
		}
	})

	t.Run("canceled_context", func(t *testing.T) {
		cctx, ccancel := context.WithCancel(context.Background())
		ccancel()

		rc, err := provider.Open(cctx, present)
		if err == nil {
			readErr := drainAndClose(rc)
			t.Errorf("Open(%s) with canceled context: want error, got nil (first Read error: %v)", present, readErr)
		}

		put := base + "canceled.txt"
		if err := provider.Put(cctx, put, bytes.NewReader(body), int64(len(body))); err == nil {
			t.Errorf("Put(%s) with canceled context: want error, got nil", put)
		}
	})
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(b)
}

// drainAndClose reports the error a caller would only have seen on Read.
func drainAndClose(rc io.ReadCloser) error {
	_, err := io.Copy(io.Discard, rc)
	_ = rc.Close()
	return err
}
