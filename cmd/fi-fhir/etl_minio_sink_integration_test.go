//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/etl/sink"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/storage"
)

// TestIntegration_ETLMinIOSink drives every sink.MinIOSink operation against
// the real service container, once for each constructor. All objects live under
// a per-run prefix that t.Cleanup empties, so `-count=2` proves both cleanup and
// isolation: the second run must find nothing left by the first. Refs #18.
func TestIntegration_ETLMinIOSink(t *testing.T) {
	cfg := minioStorageConfig(t)

	provider, err := storage.NewMinIOProvider(cfg)
	if err != nil {
		t.Fatalf("NewMinIOProvider(%s): %v", cfg.Endpoint, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("random prefix: %v", err)
	}
	runPrefix := "TestIntegration_ETLMinIOSink/" + hex.EncodeToString(suffix) + "/"

	t.Cleanup(func() {
		// The test context is cancelled by the time cleanups run.
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()

		objs, err := provider.ListRecursive(cctx, runPrefix)
		if err != nil {
			t.Errorf("List: cleanup listing of %s: %v", runPrefix, err)
			return
		}
		for _, obj := range objs {
			if err := provider.Delete(cctx, "s3://"+obj.Path); err != nil {
				t.Errorf("Delete: cleanup of s3://%s: %v", obj.Path, err)
			}
		}
		left, err := provider.ListRecursive(cctx, runPrefix)
		if err != nil {
			t.Errorf("List: post-cleanup listing of %s: %v", runPrefix, err)
			return
		}
		if len(left) != 0 {
			t.Errorf("Delete: %d objects left under %s after cleanup: %v", len(left), runPrefix, fileInfoPaths(left))
		}
	})

	sinks := []struct {
		name string
		new  func(t *testing.T) *sink.MinIOSink
	}{
		{
			name: "NewMinIOSink",
			new: func(t *testing.T) *sink.MinIOSink {
				// Bucket is left empty so the sink must fall back to DefaultBucket.
				s, err := sink.NewMinIOSink(sink.MinIOSinkConfig{Name: "etl-minio-config", MinIOConfig: cfg})
				if err != nil {
					t.Fatalf("NewMinIOSink(%s): %v", cfg.Endpoint, err)
				}
				return s
			},
		},
		{
			name: "NewMinIOSinkFromProvider",
			new: func(t *testing.T) *sink.MinIOSink {
				return sink.NewMinIOSinkFromProvider("etl-minio-provider", provider, cfg.DefaultBucket)
			},
		},
	}

	for _, tc := range sinks {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.new(t)
			if s.Bucket() != cfg.DefaultBucket {
				t.Fatalf("Bucket() = %q, want %q", s.Bucket(), cfg.DefaultBucket)
			}
			exerciseMinIOSink(ctx, t, s, runPrefix+tc.name+"/")
		})
	}
}

func exerciseMinIOSink(ctx context.Context, t *testing.T, s *sink.MinIOSink, base string) {
	t.Helper()

	// Validate creates the bucket when it is missing, so it runs first.
	if err := s.Validate(ctx); err != nil {
		t.Fatalf("Validate: bucket %s: %v", s.Bucket(), err)
	}

	if leftover, err := s.List(ctx, base); err != nil {
		t.Fatalf("List: pre-run listing of %s: %v", base, err)
	} else if len(leftover) != 0 {
		t.Fatalf("List: pre-run prefix %s already holds %d objects", base, len(leftover))
	}

	// Avoid a .gz suffix: Provider().Open decompresses those transparently.
	payloads := map[string][]byte{
		"events.ndjson":           []byte(`{"type":"patient_admit"}` + "\n"),
		"2026/12/12/batch.ndjson": []byte(`{"type":"lab_result"}` + "\n" + `{"type":"lab_result"}` + "\n"),
	}
	names := []string{"2026/12/12/batch.ndjson", "events.ndjson"}

	for _, name := range names {
		body := payloads[name]
		if err := s.Write(ctx, base+name, bytes.NewReader(body), int64(len(body))); err != nil {
			t.Fatalf("Write: %s: %v", base+name, err)
		}
	}

	for _, name := range names {
		full := s.Bucket() + "/" + base + name
		rc, err := s.Provider().Open(ctx, full)
		if err != nil {
			t.Fatalf("Write: reading back %s through Provider(): %v", full, err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("Write: reading back %s: %v", full, err)
		}
		if !bytes.Equal(got, payloads[name]) {
			t.Errorf("Write: %s read back %q, want %q", full, got, payloads[name])
		}
	}

	for _, name := range names {
		if ok, err := s.Exists(ctx, base+name); err != nil {
			t.Fatalf("Exists: %s: %v", base+name, err)
		} else if !ok {
			t.Errorf("Exists: %s = false after Write, want true", base+name)
		}
	}
	if ok, err := s.Exists(ctx, base+"missing.ndjson"); err != nil {
		t.Fatalf("Exists: %s: %v", base+"missing.ndjson", err)
	} else if ok {
		t.Errorf("Exists: %s = true for an object never written, want false", base+"missing.ndjson")
	}

	listed, err := s.List(ctx, base)
	if err != nil {
		t.Fatalf("List: %s: %v", base, err)
	}
	wantList := make([]string, 0, len(names))
	for _, name := range names {
		wantList = append(wantList, s.Bucket()+"/"+base+name)
	}
	if got := fileInfoPaths(listed); !slices.Equal(got, wantList) {
		t.Errorf("List: %s = %v, want %v", base, got, wantList)
	}
	for _, info := range listed {
		name := strings.TrimPrefix(info.Path, s.Bucket()+"/"+base)
		if info.Size != int64(len(payloads[name])) {
			t.Errorf("List: %s size = %d, want %d", info.Path, info.Size, len(payloads[name]))
		}
	}

	for _, name := range names {
		if err := s.Delete(ctx, base+name); err != nil {
			t.Fatalf("Delete: %s: %v", base+name, err)
		}
		if ok, err := s.Exists(ctx, base+name); err != nil {
			t.Fatalf("Delete: Exists check for %s: %v", base+name, err)
		} else if ok {
			t.Errorf("Delete: %s still exists after Delete", base+name)
		}
	}

	if left, err := s.List(ctx, base); err != nil {
		t.Fatalf("List: %s after Delete: %v", base, err)
	} else if len(left) != 0 {
		t.Errorf("Delete: %d objects remain under %s: %v", len(left), base, fileInfoPaths(left))
	}
}
