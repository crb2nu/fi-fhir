package hl7v2

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/profile"
)

// Synthetic content planted in the ignored segments. NK1-2 and IN1-2 are
// single tokens on purpose: a leak through a diagnostic path survives the
// processor's path validation only if the value is path-safe, so the leak twin
// (ignored_segments_leak.go) can be seen to fail the processor-level proof too.
const (
	ignoredKinSentinel     = "KINSENTINEL4414"
	ignoredPlanSentinel    = "INPLANSENTINEL4414"
	ignoredInsuredSentinel = "Tallowby"
	ignoredZSentinel       = "ZSEGSENTINEL4414"
)

var ignoredSegmentSentinels = []string{ignoredKinSentinel, "Morvath", ignoredPlanSentinel, ignoredInsuredSentinel, ignoredZSentinel}

const (
	ignoredNK1 = "NK1|1|" + ignoredKinSentinel + "|SPO|1 Morvath Lane^^Kincity^ST^00000"
	ignoredIN1 = "IN1|1|" + ignoredPlanSentinel + "|PAYER-1|Synthetic Payer||||||||||||Zyxwins^" + ignoredInsuredSentinel
	ignoredZPI = "ZPI|1|" + ignoredZSentinel
)

func strictKinA01Message(t *testing.T) string {
	t.Helper()
	message := strictInsertAfter(t, strictA01Message(), "PID", ignoredNK1)
	return strictInsertAfter(t, message, "PV1", ignoredIN1)
}

func TestStrictValidationRefusesNK1AndIN1WithoutAnIgnoredList(t *testing.T) {
	_, err := newStrictA01Parser(profile.ToleranceConfig{}, "strict", true).ParseWithResult(strictKinA01Message(t))
	if !errors.Is(err, errStrictUnknownSegment) {
		t.Fatalf("ParseWithResult() error = %v, want %v", err, errStrictUnknownSegment)
	}
	for _, sentinel := range ignoredSegmentSentinels {
		if strings.Contains(err.Error(), sentinel) {
			t.Fatalf("refusal exposed source data %q: %v", sentinel, err)
		}
	}
}

func TestStrictValidationIgnoresOnlyNamedSegments(t *testing.T) {
	kin := strictKinA01Message(t)
	tests := []struct {
		name    string
		ignored []string
		message string
		wantErr error
		want    []string
	}{
		{name: "NK1 and IN1 listed", ignored: []string{"NK1", "IN1"}, message: kin, want: []string{"NK1", "IN1"}},
		{name: "IN1 not listed", ignored: []string{"NK1"}, message: kin, wantErr: errStrictUnknownSegment},
		{name: "list order is irrelevant", ignored: []string{"IN1", "GT1", "NK1"}, message: kin, want: []string{"NK1", "IN1"}},
		{name: "Z-segment listed by exact name", ignored: []string{"ZPI"}, message: strictInsertAfter(t, strictA01Message(), "PV1", ignoredZPI), want: []string{"ZPI"}},
		{name: "unlisted Z-segment", ignored: []string{"ZPD"}, message: strictInsertAfter(t, strictA01Message(), "PV1", ignoredZPI), wantErr: errStrictUnknownSegment},
		{name: "repeated listed segment warns per occurrence", ignored: []string{"NK1"}, message: strictInsertAfter(t, strictInsertAfter(t, strictA01Message(), "PID", ignoredNK1), "NK1", strings.Replace(ignoredNK1, "NK1|1|", "NK1|2|", 1)), want: []string{"NK1", "NK1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := newStrictA01Parser(profile.ToleranceConfig{IgnoredSegments: tt.ignored}, "strict", true).ParseWithResult(tt.message)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ParseWithResult() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseWithResult() error = %v", err)
			}
			assertNoIgnoredSegmentContent(t, result)
			var got, paths []string
			for _, warning := range result.Warnings {
				if warning.Code != "IGNORED_SEGMENT" {
					continue
				}
				if warning.Phase != "syntactic" || warning.Severity != "warning" {
					t.Errorf("warning = %+v, want a syntactic warning", warning)
				}
				got = append(got, warning.Path[strings.LastIndex(warning.Path, ".")+1:])
				paths = append(paths, warning.Path)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("IGNORED_SEGMENT warnings name %v, want one per ignored segment %v (all warnings %+v)", got, tt.want, result.Warnings)
			}
			if want := ignoredSegmentPaths(tt.message, tt.ignored); !reflect.DeepEqual(paths, want) {
				t.Fatalf("IGNORED_SEGMENT paths = %v, want the message positions %v", paths, want)
			}
		})
	}
}

// TestStrictValidationIgnoredSegmentsLeaveTheEventUnchanged is the parser half
// of "ignored means ignored": the event parsed from a frame with listed NK1 and
// IN1 equals the event parsed from the same frame without them, apart from the
// IGNORED_SEGMENT warnings.
func TestStrictValidationIgnoredSegmentsLeaveTheEventUnchanged(t *testing.T) {
	tolerance := profile.ToleranceConfig{IgnoredSegments: []string{"NK1", "IN1"}}
	with, err := newStrictA01Parser(tolerance, "strict", true).ParseWithResult(strictKinA01Message(t))
	if err != nil {
		t.Fatalf("ParseWithResult(with NK1, IN1) error = %v", err)
	}
	without, err := newStrictA01Parser(tolerance, "strict", true).ParseWithResult(strictA01Message())
	if err != nil {
		t.Fatalf("ParseWithResult(without) error = %v", err)
	}
	assertNoIgnoredSegmentContent(t, with)

	withEvent := comparableAdmitEvent(t, with)
	withoutEvent := comparableAdmitEvent(t, without)
	if !reflect.DeepEqual(withEvent, withoutEvent) {
		t.Fatalf("ignored segments changed the event:\n with:    %+v\n without: %+v", withEvent, withoutEvent)
	}
	if len(without.Warnings) != 0 || len(with.Warnings) != 2 {
		t.Fatalf("warnings with = %+v, without = %+v; want exactly the two IGNORED_SEGMENT warnings", with.Warnings, without.Warnings)
	}
}

// TestNonStrictParsingIgnoresTheIgnoredSegmentList pins that the list is a
// strict-kernel admission rule only: the non-strict parser (IDE preview, CLI)
// neither warns nor strips, exactly as before the list existed.
func TestNonStrictParsingIgnoresTheIgnoredSegmentList(t *testing.T) {
	message := strictKinA01Message(t)
	listed, err := newStrictA01Parser(profile.ToleranceConfig{IgnoredSegments: []string{"NK1", "IN1"}}, "strict", false).ParseWithResult(message)
	if err != nil {
		t.Fatalf("ParseWithResult(listed) error = %v", err)
	}
	unlisted, err := newStrictA01Parser(profile.ToleranceConfig{}, "strict", false).ParseWithResult(message)
	if err != nil {
		t.Fatalf("ParseWithResult(unlisted) error = %v", err)
	}
	if !reflect.DeepEqual(listed.Warnings, unlisted.Warnings) {
		t.Fatalf("non-strict warnings changed with the list: %+v vs %+v", listed.Warnings, unlisted.Warnings)
	}
}

func comparableAdmitEvent(t *testing.T, result *ParseResult) events.PatientAdmitEvent {
	t.Helper()
	event, ok := result.Event.(*events.PatientAdmitEvent)
	if !ok || event == nil {
		t.Fatalf("event = %T, want *events.PatientAdmitEvent", result.Event)
	}
	clone := *event
	if clone.Timestamp.IsZero() {
		t.Fatal("strict A01 event has no source timestamp")
	}
	// The event ID and the receive time are generated per parse.
	clone.ID = ""
	clone.ReceivedAt = time.Time{}
	clone.ParseWarnings = nil
	return clone
}

func assertNoIgnoredSegmentContent(t *testing.T, result *ParseResult) {
	t.Helper()
	encoded, err := json.Marshal(struct {
		Event    any                   `json:"event"`
		Warnings []events.ParseWarning `json:"warnings"`
	}{result.Event, result.Warnings})
	if err != nil {
		t.Fatalf("marshal parse result: %v", err)
	}
	for _, sentinel := range ignoredSegmentSentinels {
		if strings.Contains(string(encoded), sentinel) {
			t.Fatalf("ignored segment content %q reached the parse result: %s", sentinel, encoded)
		}
	}
}

// ignoredSegmentPaths is "segments[<0-based position>].<ID>" for every
// segment of message on the ignored list, in message order.
func ignoredSegmentPaths(message string, ignored []string) []string {
	var paths []string
	for index, segment := range strings.Split(message, strictLineSeparator(message)) {
		id, _, _ := strings.Cut(segment, "|")
		if slices.Contains(ignored, id) {
			paths = append(paths, "segments["+strconv.Itoa(index)+"]."+id)
		}
	}
	return paths
}

// TestStrictValidationNeverDropsKernelSegments covers a hand-built profile the
// compiler would refuse: listing PID or NTE neither drops them nor warns, so a
// bad list cannot strip what the kernel maps.
func TestStrictValidationNeverDropsKernelSegments(t *testing.T) {
	message := strictInsertAfter(t, strictA01Message(), "PID", "NTE|1||note")
	result, err := newStrictA01Parser(profile.ToleranceConfig{IgnoredSegments: []string{"PID", "NTE", "PV1"}}, "strict", true).ParseWithResult(message)
	if err != nil {
		t.Fatalf("ParseWithResult() error = %v", err)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %+v, want none for kernel segments", result.Warnings)
	}
	event, ok := result.Event.(*events.PatientAdmitEvent)
	if !ok || event.Patient.MRN == "" || event.Encounter.ID == "" {
		t.Fatalf("event lost PID or PV1 content: %+v", result.Event)
	}
}
