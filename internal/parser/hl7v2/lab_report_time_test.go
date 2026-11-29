package hl7v2

import (
	"strings"
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
)

// oruWithReportTimes builds an ORU^R01 whose MSH-7 and OBR-22 are the given
// values. OBR-7 is field 7, so fifteen separators after it reach OBR-22.
func oruWithReportTimes(msh7, obr22 string) string {
	return strings.Join([]string{
		`MSH|^~\&|LAB|LAB_FAC|EHR|HOSPITAL|` + msh7 + `||ORU^R01|LAB001|P|2.5`,
		`PID|1||987654321^^^HOSPITAL^MRN||SMITH^JANE|||F`,
		`OBR|1||12345|CBC^Complete Blood Count|||20240115142000` + strings.Repeat("|", 15) + obr22,
		`OBX|1|NM|WBC^WHITE BLOOD CELL COUNT^L^6690-2^WBC^LN||12.5|10*3/uL|4.5-11.0|H|||F|||20240115142500`,
	}, "\n")
}

func parseLabResult(t *testing.T, message string) (*events.LabResultEvent, []events.ParseWarning) {
	t.Helper()
	result, err := NewParser("lab_system", ParserConfig{}).ParseWithResult(message)
	if err != nil {
		t.Fatalf("ParseWithResult: %v", err)
	}
	event, ok := result.Event.(*events.LabResultEvent)
	if !ok {
		t.Fatalf("event is %T, want *events.LabResultEvent", result.Event)
	}
	return event, result.Warnings
}

// The report time is OBR-22, else MSH-7, and absent when neither is stated to
// the minute. It feeds DiagnosticReport.issued (us-core-9).
func TestLabResultReportedAt(t *testing.T) {
	tests := []struct {
		name        string
		msh7, obr22 string
		want        time.Time
		wantWarning bool
	}{
		{
			name: "OBR-22 wins over MSH-7",
			msh7: "20240115143000", obr22: "20240115144500",
			want: time.Date(2024, 1, 15, 14, 45, 0, 0, time.UTC),
		},
		{
			name: "MSH-7 when OBR-22 is empty",
			msh7: "20240115143000", obr22: "",
			want: time.Date(2024, 1, 15, 14, 30, 0, 0, time.UTC),
		},
		{
			name: "OBR-22 without an offset takes the message's explicit offset",
			msh7: "20240115143000-0500", obr22: "202401151445",
			want: time.Date(2024, 1, 15, 19, 45, 0, 0, time.UTC),
		},
		{
			name: "OBR-22 with its own offset keeps it",
			msh7: "20240115143000-0500", obr22: "20240115144500+0100",
			want: time.Date(2024, 1, 15, 13, 45, 0, 0, time.UTC),
		},
		{
			name: "a date-only OBR-22 is too imprecise and MSH-7 is used",
			msh7: "20240115143000", obr22: "20240115",
			want: time.Date(2024, 1, 15, 14, 30, 0, 0, time.UTC),
		},
		{
			name: "an invalid OBR-22 warns and MSH-7 is used",
			msh7: "20240115143000", obr22: "not-a-date",
			want:        time.Date(2024, 1, 15, 14, 30, 0, 0, time.UTC),
			wantWarning: true,
		},
		{
			name: "neither stated to the minute leaves it absent",
			msh7: "20240115", obr22: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			event, warnings := parseLabResult(t, oruWithReportTimes(tc.msh7, tc.obr22))
			if !event.ReportedAt.Equal(tc.want) || event.ReportedAt.IsZero() != tc.want.IsZero() {
				t.Errorf("ReportedAt = %v, want %v", event.ReportedAt, tc.want)
			}
			warned := false
			for _, warning := range warnings {
				if warning.Code == "INVALID_DTM" {
					warned = true
				}
			}
			if warned != tc.wantWarning {
				t.Errorf("INVALID_DTM warning = %v, want %v (%+v)", warned, tc.wantWarning, warnings)
			}
		})
	}
}

// ReportedAt comes from the message, so two parses of the same bytes agree on
// it even though EventMeta.Timestamp, the processing time, need not.
func TestLabResultReportedAtIsTheSameOnEveryParse(t *testing.T) {
	message := oruWithReportTimes("20240115143000", "20240115144500")
	first, _ := parseLabResult(t, message)
	time.Sleep(2 * time.Millisecond)
	second, _ := parseLabResult(t, message)
	if !first.ReportedAt.Equal(second.ReportedAt) {
		t.Fatalf("ReportedAt differs between parses: %v, %v", first.ReportedAt, second.ReportedAt)
	}
	if first.ReportedAt.Equal(first.Timestamp) {
		t.Fatalf("ReportedAt equals the processing timestamp %v; it must come from the message", first.Timestamp)
	}
}
