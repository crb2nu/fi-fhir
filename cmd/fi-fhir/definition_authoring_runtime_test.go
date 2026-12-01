package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	integrationbatch "gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/batch"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/lifecycle/authoring"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/integration"
)

func TestLifecycleValidationMaxAgeFromEnv(t *testing.T) {
	for _, test := range []struct {
		value string
		want  int64
		ok    bool
	}{
		{"", 300, true}, {"600", 600, true}, {"5", 5, true}, {"86400", 86400, true},
		{"4", 0, false}, {"86401", 0, false}, {"05", 0, false}, {"5m", 0, false}, {"-1", 0, false},
	} {
		t.Setenv(envLifecycleValidationMaxAge, test.value)
		got, err := lifecycleValidationMaxAgeFromEnv()
		if (err == nil) != test.ok || got != test.want {
			t.Errorf("%q = %d, %v; want %d ok=%v", test.value, got, err, test.want, test.ok)
		}
	}
}

func TestDefinitionAuthoringRuntimeLoadsRealCredentialsInBind(t *testing.T) {
	source := integrationbatch.SourceRevision{
		ArtifactID: "source-adt-batch", RevisionID: "1", SourceID: "adt-west", Provider: integrationbatch.ProviderS3,
		PollSeconds: 15, MaxMessageBytes: 1 << 20, Digest: "sha256:" + strings.Repeat("3", 64),
	}
	realCtx := authoring.WithMode(context.Background(), authoring.ModeReal)
	// A revision naming another source stops the batch validator before it
	// opens a connection, so its SOURCE_MISMATCH proves the call reached it.
	other := integration.IntegrationDefinitionRevision{}
	for _, test := range []struct {
		name        string
		batch       *batchFacts
		accessKey   string
		bindErr     string
		realReaches bool
	}{
		{name: "broken credentials fail bind", batch: &batchFacts{source: source}, bindErr: "configure definition authoring real validation"},
		{name: "valid credentials", batch: &batchFacts{source: source}, accessKey: "access", realReaches: true},
		{name: "no batch runner", batch: nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(envLifecycleValidationMaxAge, "")
			t.Setenv("FI_FHIR_BATCH_S3_ACCESS_KEY", test.accessKey)
			t.Setenv("FI_FHIR_BATCH_S3_ACCESS_KEY_FILE", "")
			t.Setenv("FI_FHIR_BATCH_S3_SECRET_KEY", "secret")
			t.Setenv("FI_FHIR_BATCH_S3_SECRET_KEY_FILE", "")
			runtime, err := newDefinitionAuthoringRuntime(runtimeComposition{batch: test.batch}, nil)
			if err != nil {
				t.Fatalf("newDefinitionAuthoringRuntime: %v", err)
			}
			if (runtime.realSource != nil) != (test.batch != nil) {
				t.Fatalf("realSource = %+v", runtime.realSource)
			}
			validate := runtime.validator()
			if _, err := validate(realCtx, other); !errors.Is(err, authoring.ErrModeUnavailable) {
				t.Fatalf("REAL before bind = %v; want ErrModeUnavailable", err)
			}
			err = runtime.bind(nil, nil)
			if test.bindErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.bindErr) {
					t.Fatalf("bind = %v; want %q", err, test.bindErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("bind: %v", err)
			}
			outcome, err := validate(realCtx, other)
			if !test.realReaches {
				if !errors.Is(err, authoring.ErrModeUnavailable) {
					t.Fatalf("REAL after bind = %+v, %v; want ErrModeUnavailable", outcome, err)
				}
				return
			}
			if err != nil || len(outcome.Codes) != 1 || outcome.Codes[0] != authoring.CodeSourceMismatch {
				t.Fatalf("REAL after bind = %+v, %v; want %s", outcome, err, authoring.CodeSourceMismatch)
			}
		})
	}
}
