package processor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/fhirout"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/integration"
)

// Synthetic content planted only in the ignored segments. NK1-2 and IN1-2 are
// single path-safe tokens so the ignoredsegmentleak twin, which names them in
// the warning path, is seen to fail this proof through the diagnostics.
var ignoredSegmentProofSentinels = []string{"KINSENTINEL4414", "Morvath", "INPLANSENTINEL4414", "Tallowby", "ZSEGSENTINEL4414"}

const (
	ignoredProofNK1 = "NK1|1|KINSENTINEL4414|SPO|1 Morvath Lane^^Kincity^ST^00000"
	ignoredProofIN1 = "IN1|1|INPLANSENTINEL4414|PAYER-1|Synthetic Payer||||||||||||Zyxwins^Tallowby"
	ignoredProofZPI = "ZPI|1|ZSEGSENTINEL4414"
)

// ignoringProfileJSON is strictExecutableProfileJSON with
// hl7v2.tolerance.ignored_segments set to the given JSON array.
func ignoringProfileJSON(list string) string {
	return strings.Replace(
		strictExecutableProfileJSON(false),
		`"timezone":"UTC"`,
		`"timezone":"UTC","tolerance":{"ignored_segments":`+list+`}`,
		1,
	)
}

// processorA01WithSegments inserts extra segments into processorA01Message:
// afterPID right after PID, afterPV1 at the end.
func processorA01WithSegments(afterPID, afterPV1 []string) []byte {
	segments := strings.Split(string(processorA01Message(true)), "\r")
	out := make([]string, 0, len(segments)+len(afterPID)+len(afterPV1))
	for _, segment := range segments {
		out = append(out, segment)
		if strings.HasPrefix(segment, "PID|") {
			out = append(out, afterPID...)
		}
	}
	out = append(out, afterPV1...)
	return []byte(strings.Join(out, "\r"))
}

func kinProcessorMessage() []byte {
	return processorA01WithSegments([]string{ignoredProofNK1}, []string{ignoredProofIN1})
}

// TestMessageProcessorRefusesNK1AndIN1UnderTheDefaultProfile pins today's
// behaviour: a profile that does not list a segment refuses a frame carrying
// it, which every ingress answers AR (CR in commit mode), 422, or quarantine.
func TestMessageProcessorRefusesNK1AndIN1UnderTheDefaultProfile(t *testing.T) {
	t.Parallel()

	for name, profileJSON := range map[string]string{
		"no tolerance":   strictExecutableProfileJSON(false),
		"PV1 tolerance":  strictExecutableProfileJSON(true),
		"empty list":     ignoringProfileJSON(`[]`),
		"null list":      ignoringProfileJSON(`null`),
		"other segments": ignoringProfileJSON(`["GT1","PD1"]`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := newMessageProcessorFixture(t, profileJSON, processorPublishedWorkflow, kinProcessorMessage())
			if _, err := fixture.processor.Process(context.Background(), fixture.request); !errors.Is(err, ErrInvalidSourceMessage) {
				t.Fatalf("Process error = %v, want %v", err, ErrInvalidSourceMessage)
			}
		})
	}
}

func TestMessageProcessorAdmitsOnlyNamedIgnoredSegments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		list    string
		message []byte
		want    []string
	}{
		{name: "NK1 and IN1 listed", list: `["NK1","IN1"]`, message: kinProcessorMessage(), want: []string{"segments[3].NK1", "segments[5].IN1"}},
		{name: "IN1 not listed", list: `["NK1"]`, message: kinProcessorMessage()},
		{name: "Z-segment listed by exact name", list: `["ZPI"]`, message: processorA01WithSegments(nil, []string{ignoredProofZPI}), want: []string{"segments[4].ZPI"}},
		{name: "Z-segment not listed", list: `["ZPD"]`, message: processorA01WithSegments(nil, []string{ignoredProofZPI})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fixture := newMessageProcessorFixture(t, ignoringProfileJSON(tt.list), processorPublishedWorkflow, tt.message)
			result, err := fixture.processor.Process(context.Background(), fixture.request)
			if tt.want == nil {
				if !errors.Is(err, ErrInvalidSourceMessage) {
					t.Fatalf("Process error = %v, want %v for an unlisted segment", err, ErrInvalidSourceMessage)
				}
				return
			}
			if err != nil {
				t.Fatalf("Process: %v", err)
			}
			assertNoIgnoredSegmentContentInResult(t, result)
			if got := ignoredSegmentDiagnosticPaths(t, result.Diagnostics); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("IGNORED_SEGMENT diagnostics at %v, want one per ignored segment at %v", got, tt.want)
			}
		})
	}
}

// TestMessageProcessorIgnoredSegmentsNeverReachEventOrDelivery is the
// processor half of "ignored means ignored": with NK1 and IN1 listed, the
// canonical event equals the event of the same frame without them (apart
// from the event ID, which binds the payload digest), the only added
// diagnostics are the two IGNORED_SEGMENT warnings, and no planted value
// appears in the result, the stored payload, or the FHIR transaction Bundle a
// `fhir` destination builds from it.
func TestMessageProcessorIgnoredSegmentsNeverReachEventOrDelivery(t *testing.T) {
	t.Parallel()

	profileJSON := ignoringProfileJSON(`["NK1","IN1"]`)
	withFixture := newMessageProcessorFixture(t, profileJSON, processorPublishedWorkflow, kinProcessorMessage())
	with, err := withFixture.processor.Process(context.Background(), withFixture.request)
	if err != nil {
		t.Fatalf("Process(with NK1, IN1): %v", err)
	}
	withoutFixture := newMessageProcessorFixture(t, profileJSON, processorPublishedWorkflow, processorA01Message(true))
	without, err := withoutFixture.processor.Process(context.Background(), withoutFixture.request)
	if err != nil {
		t.Fatalf("Process(without): %v", err)
	}

	assertNoIgnoredSegmentContentInResult(t, with)
	if len(with.Events) != 1 || len(without.Events) != 1 {
		t.Fatalf("events with = %d, without = %d, want one each", len(with.Events), len(without.Events))
	}
	withEvent := eventPayloadWithoutID(t, with.Events[0])
	withoutEvent := eventPayloadWithoutID(t, without.Events[0])
	if !reflect.DeepEqual(withEvent, withoutEvent) {
		t.Fatalf("ignored segments changed the canonical event:\n with:    %v\n without: %v", withEvent, withoutEvent)
	}
	if got := ignoredSegmentDiagnosticPaths(t, with.Diagnostics); !reflect.DeepEqual(got, []string{"segments[3].NK1", "segments[5].IN1"}) {
		t.Fatalf("IGNORED_SEGMENT diagnostics at %v", got)
	}
	if len(with.Diagnostics) != len(without.Diagnostics)+2 {
		t.Fatalf("diagnostics with = %+v, without = %+v; want exactly two more", with.Diagnostics, without.Diagnostics)
	}
	for _, diagnostic := range with.Diagnostics {
		if diagnostic.Code == "IGNORED_SEGMENT" && (diagnostic.Stage != "syntactic" || diagnostic.Severity != integration.DiagnosticSeverityWarning) {
			t.Fatalf("IGNORED_SEGMENT diagnostic = %+v, want a syntactic warning", diagnostic)
		}
	}
	if len(with.Deliveries) == 0 || !reflect.DeepEqual(with.Routes, rebindRoutes(without.Routes, with.Events[0].ID)) {
		t.Fatalf("ignored segments changed the plan: routes %+v vs %+v, deliveries %d", with.Routes, without.Routes, len(with.Deliveries))
	}

	projection, err := fhirout.Project(with.Events[0].Type, with.Events[0].PayloadJSON())
	if err != nil {
		t.Fatalf("fhirout.Project: %v", err)
	}
	bundle, err := fhirout.CreateConditionalTransactionBundle(projection)
	if err != nil {
		t.Fatalf("CreateConditionalTransactionBundle: %v", err)
	}
	encodedBundle, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	assertNoIgnoredSegmentSentinel(t, "the FHIR delivery Bundle", encodedBundle)
	assertNoIgnoredSegmentSentinel(t, "the stored canonical payload", with.Events[0].PayloadJSON())
}

func TestCompileSourceProfileValidatesIgnoredSegments(t *testing.T) {
	t.Parallel()

	tooLong := make([]string, maxIgnoredSegments+1)
	for index := range tooLong {
		tooLong[index] = fmt.Sprintf(`"Z%02d"`, index)
	}
	tests := []struct {
		name string
		list string
		kind error
	}{
		{name: "lowercase", list: `["nk1"]`, kind: ErrInvalidSourceProfile},
		{name: "two characters", list: `["NK"]`, kind: ErrInvalidSourceProfile},
		{name: "four characters", list: `["NK11"]`, kind: ErrInvalidSourceProfile},
		{name: "leading digit", list: `["1NK"]`, kind: ErrInvalidSourceProfile},
		{name: "padded", list: `[" NK1"]`, kind: ErrInvalidSourceProfile},
		{name: "empty name", list: `[""]`, kind: ErrInvalidSourceProfile},
		{name: "duplicate", list: `["NK1","IN1","NK1"]`, kind: ErrInvalidSourceProfile},
		{name: "too long", list: `[` + strings.Join(tooLong, ",") + `]`, kind: ErrInvalidSourceProfile},
		{name: "not a list", list: `"NK1"`, kind: ErrInvalidSourceProfile},
		{name: "MSH is consumed", list: `["NK1","MSH"]`, kind: ErrUnsupportedSourceProfile},
		{name: "EVN is consumed", list: `["EVN"]`, kind: ErrUnsupportedSourceProfile},
		{name: "PID is consumed", list: `["PID"]`, kind: ErrUnsupportedSourceProfile},
		{name: "PV1 is consumed", list: `["PV1"]`, kind: ErrUnsupportedSourceProfile},
		{name: "NTE is admitted", list: `["NTE"]`, kind: ErrUnsupportedSourceProfile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := compileSourceProfile(resolvedProfileForCompile(t, validProfileJSONWith(`"tolerance":{"ignored_segments":`+tt.list+`}`)))
			if !errors.Is(err, tt.kind) {
				t.Fatalf("compileSourceProfile error = %v, want errors.Is(%v)", err, tt.kind)
			}
			if tt.name != "not a list" && !strings.HasSuffix(err.Error(), ": hl7v2.tolerance.ignored_segments") {
				t.Fatalf("compile error %q does not name hl7v2.tolerance.ignored_segments", err)
			}
		})
	}

	blanket := validProfileJSONWith(`"tolerance":{"ignored_segments":["NK1"],"unknown_segments":true}`)
	if _, err := compileSourceProfile(resolvedProfileForCompile(t, blanket)); !errors.Is(err, ErrUnsupportedSourceProfile) || !strings.HasSuffix(err.Error(), ": hl7v2.tolerance") {
		t.Fatalf("a list does not make the blanket tolerance compile: %v", err)
	}

	compiled, err := compileSourceProfile(resolvedProfileForCompile(t, validProfileJSONWith(`"tolerance":{"ignored_segments":["NK1","IN1","IN2","GT1","PD1","AL1","DG1","OBX","ROL","ZPI"]}`)))
	if err != nil {
		t.Fatalf("compileSourceProfile(valid list): %v", err)
	}
	if got := compiled.source.HL7v2.Tolerate.IgnoredSegments; !reflect.DeepEqual(got, []string{"NK1", "IN1", "IN2", "GT1", "PD1", "AL1", "DG1", "OBX", "ROL", "ZPI"}) {
		t.Fatalf("compiled ignored segments = %v", got)
	}
}

func ignoredSegmentDiagnosticPaths(t *testing.T, diagnostics []integration.Diagnostic) []string {
	t.Helper()
	var paths []string
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == "IGNORED_SEGMENT" {
			paths = append(paths, diagnostic.Path)
		}
	}
	return paths
}

func eventPayloadWithoutID(t *testing.T, event integration.ProcessedEvent) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(event.PayloadJSON(), &payload); err != nil {
		t.Fatalf("decode event payload: %v", err)
	}
	if payload["id"] == "" || payload["id"] == nil {
		t.Fatalf("event payload has no id: %v", payload)
	}
	delete(payload, "id")
	return payload
}

func rebindRoutes(routes []integration.RouteResult, eventID string) []integration.RouteResult {
	rebound := make([]integration.RouteResult, len(routes))
	for index, route := range routes {
		rebound[index] = route
		if route.EventID != "" {
			rebound[index].EventID = eventID
		}
	}
	return rebound
}

func assertNoIgnoredSegmentContentInResult(t *testing.T, result integration.ProcessResult) {
	t.Helper()
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal process result: %v", err)
	}
	assertNoIgnoredSegmentSentinel(t, "the process result (event, diagnostics, routes, deliveries)", encoded)
}

func assertNoIgnoredSegmentSentinel(t *testing.T, where string, encoded []byte) {
	t.Helper()
	for _, sentinel := range ignoredSegmentProofSentinels {
		if strings.Contains(string(encoded), sentinel) {
			t.Fatalf("ignored segment content %q reached %s: %s", sentinel, where, encoded)
		}
	}
}
