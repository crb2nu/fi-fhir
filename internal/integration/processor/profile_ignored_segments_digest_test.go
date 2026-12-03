package processor

import (
	"os"
	"path/filepath"
	"testing"
)

// TestStoredProfilesWithoutIgnoredSegmentsKeepDigestAndCompilation pins the
// digests the existing stored profile fixtures had before
// hl7v2.tolerance.ignored_segments existed (computed at f40c60b8e). A profile
// digest is the canonical JSON of the stored bytes, so an optional field the
// document does not carry cannot move it; this test proves that, and that
// each fixture still compiles to a profile that ignores no segment.
func TestStoredProfilesWithoutIgnoredSegmentsKeepDigestAndCompilation(t *testing.T) {
	t.Parallel()

	fixtures := []struct {
		path   string
		digest string
	}{
		{path: "testdata/golden/integration/adt-http/strict-profile.json", digest: "sha256:79c8f575ae135f6d6c10d46fcb57c75a6094ac65c8ab6d10912e5050b26315d3"},
		{path: "testdata/golden/integration/adt-http/tolerant-profile.json", digest: "sha256:cae28b3729b11e9ed68d14013ae7ee290e7287ab09f103d29d61d579edadda8b"},
	}
	for _, fixture := range fixtures {
		t.Run(filepath.Base(fixture.path), func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.Join("..", "..", "..", fixture.path))
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}
			ref, err := NewProfileRevisionReference("profile-adt", 7, raw)
			if err != nil {
				t.Fatalf("NewProfileRevisionReference: %v", err)
			}
			if ref.Digest != fixture.digest {
				t.Fatalf("digest = %s, want the pre-change %s", ref.Digest, fixture.digest)
			}
			compiled, _, err := CompileProfileRevision(ref, raw)
			if err != nil {
				t.Fatalf("CompileProfileRevision: %v", err)
			}
			if got := compiled.HL7v2.Tolerate.IgnoredSegments; got != nil {
				t.Fatalf("a profile without ignored_segments compiled to ignore %v", got)
			}
		})
	}
}
