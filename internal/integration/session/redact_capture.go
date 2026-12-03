package session

import (
	"fmt"
	"slices"
	"strings"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
)

// SampleRedaction selects the redactor AddSample applies under PHIPolicyRedact.
//
// The default is the pasted-sample redactor, redactHL7v2, whose behaviour is
// pinned and unchanged. SampleRedactionCapture selects RedactCapturedHL7v2 for
// messages captured from a live source or peeked from a batch object
// (.loom/38 Decision 6): a live feed carries PHI an engineer's synthetic sample
// does not, so its copy is masked more aggressively.
type SampleRedaction string

const (
	// SampleRedactionDefault is the pasted-sample redactor.
	SampleRedactionDefault SampleRedaction = ""
	// SampleRedactionCapture is the capture redactor. It is redact-only: a
	// captured sample is never retained, so it cannot be combined with
	// PHIPolicyRetain.
	SampleRedactionCapture SampleRedaction = "capture"
)

// redactedValue replaces a masked field, exactly as redactHL7v2 does. An empty
// field stays empty, so the message keeps its shape and a reader can still see
// which fields the sender populated.
const redactedValue = "REDACTED"

// CaptureRedactedFields is the capture redactor's field table: for each
// segment, the HL7 v2.5.1 field numbers whose whole value — every repetition
// and component — is replaced. Field numbers are the standard's, MSH included
// (MSH-1 is the field separator itself, so MSH-7 is the sixth value after the
// segment name). docs/operations/PHI-RETENTION.md ("Captured and peeked
// samples") publishes the same table with each field's name;
// TestCaptureRedactedFieldsMatchesThePublishedTable reads that table out of the
// document and holds the two equal, and
// TestRedactCapturedHL7v2_MasksEveryTableField pins that every field listed
// here is masked and every field not listed survives.
//
// The rule it encodes: every field that names, locates, contacts, dates, or
// numbers a person — the patient, the next of kin and associated parties, the
// insured, the guarantor, and their employers and household — and every person
// name whoever it belongs to (clinicians, operators, contacts); the whole of
// MRG, which is the patient's prior identity; every date or time of the
// patient's care, the message and event timestamps of an ADT message included,
// because they are the admission or discharge time; every location of the
// patient inside a facility; and clinical free text and result values (OBX-5,
// NTE-3, AL1-5, DG1-4, PR1-4, and PV2's reasons and descriptions), which can
// name anyone. Fields whose content the standard leaves to the site (MSH-8,
// OBX-13, OBX-20 to OBX-22) are masked too. Dates are masked whole, year
// included: stricter than Safe Harbor's year exception, and required for the
// superset, because redactHL7v2 already masks PID-7 whole. Codes, organisations
// (the payer's organisation and product: IN1-2 through IN1-5, IN1-7, IN2-25,
// IN2-58; facilities and applications), amounts, and flags are kept: they name
// no person, and a profile maps them.
//
// Every field past a table segment's v2.5.1 field count is masked as well
// (captureSegmentFieldCounts): a later HL7 version appends person fields to
// these segments (PID-40, Patient Telecommunication Information, in v2.7), and
// this table cannot have judged them.
var CaptureRedactedFields = map[string][]int{
	"MSH": {7, 8},
	"EVN": {2, 3, 5, 6},
	"PID": {2, 3, 4, 5, 6, 7, 9, 11, 12, 13, 14, 18, 19, 20, 21, 23, 29, 33},
	"PD1": {4, 10, 13, 14, 17, 18},
	"ROL": {4, 5, 6, 11, 12},
	"NK1": {2, 4, 5, 6, 8, 9, 12, 13, 16, 26, 30, 31, 32, 33, 37, 38},
	"PV1": {3, 5, 6, 7, 8, 9, 11, 17, 19, 20, 25, 30, 35, 37, 42, 43, 44, 45, 50, 52},
	"PV2": {1, 3, 4, 5, 6, 8, 9, 12, 13, 14, 17, 26, 28, 29, 33, 46, 47, 48},
	"DB1": {3, 5, 6, 7, 8},
	"OBX": {5, 13, 14, 16, 19, 20, 21, 22, 25},
	"AL1": {5, 6},
	"DG1": {4, 5, 16, 19},
	"DRG": {2},
	"PR1": {4, 5, 8, 11, 12},
	"GT1": {2, 3, 4, 5, 6, 7, 8, 12, 13, 14, 16, 17, 18, 19, 21, 24, 29, 31, 32, 42, 45, 46, 51, 56},
	"IN1": {6, 8, 9, 10, 11, 12, 13, 14, 16, 18, 19, 24, 26, 28, 29, 30, 36, 44, 49, 51, 52},
	"IN2": {1, 2, 3, 6, 7, 8, 9, 10, 12, 13, 17, 22, 26, 40, 44, 45, 49, 50, 52, 53, 55, 56, 61, 63, 64, 69, 70},
	"ACC": {1, 3, 7, 8, 9, 11},
	"MRG": {1, 2, 3, 4, 5, 6, 7},
	"NTE": {3},
}

// captureSegmentFieldCounts is each table segment's field count in HL7
// v2.5.1. A field past it is masked whatever it holds.
var captureSegmentFieldCounts = map[string]int{
	"MSH": 21, "EVN": 7, "PID": 39, "PD1": 21, "ROL": 12, "NK1": 39, "PV1": 52,
	"PV2": 49, "DB1": 8, "OBX": 25, "AL1": 6, "DG1": 21, "DRG": 11, "PR1": 20,
	"GT1": 57, "IN1": 53, "IN2": 72, "ACC": 11, "MRG": 7, "NTE": 4,
}

// CapturePassThroughSegments are the segments the capture redactor leaves
// untouched. A segment belongs here only if the standard defines it to carry no
// person data at all. SFT describes the sending software (vendor organisation,
// version, product name, binary ID, product information, install date).
var CapturePassThroughSegments = []string{"SFT"}

// RedactCapturedHL7v2 masks one HL7v2 message for a captured or peeked
// sample. A segment in CaptureRedactedFields has its listed fields masked,
// and every field past its v2.5.1 field count. A segment in
// CapturePassThroughSegments is left alone. Every other segment — a
// Z-segment, ORC, OBR, IN3, UB1, UB2, PDA, IAM, a vendor's invention — is
// denied by default: every non-empty field after the segment name is masked
// and every empty field stays empty, so the message keeps its shape. A line
// that is not a segment at all (no field separator after a three-character
// name) is masked whole. It is a superset of redactHL7v2: every PID field that
// redactor masks is in the table, and every line that redactor masks this one
// masks too.
//
// A segment is split on the field separator MSH-1 declares, because a message
// that declares another one would otherwise pass through with nothing masked,
// and also on '|', because redactHL7v2 masks a literal "PID|" line whatever
// MSH-1 says and the superset must hold for that line too. Segments are
// normalised to LF-separated lines, as redactHL7v2 normalises them. Codes,
// organisations, and MSH's routing and control fields survive, so a captured
// sample still parses, classifies, and runs in Preview; it is minimised, not
// de-identified, and stays PHI governed by the session's retention.
func RedactCapturedHL7v2(raw string) string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	declared := hl7FieldSeparator(lines)
	for index, line := range lines {
		lines[index] = redactCapturedSegment(line, declared)
	}
	return strings.Join(lines, "\n")
}

// redactCapturedSegment applies the table, the pass-through list, or default
// deny to one line.
func redactCapturedSegment(line string, declared byte) string {
	if line == "" || (len(line) == 3 && isSegmentName(line)) {
		return line
	}
	if len(line) < 4 || (line[3] != declared && line[3] != '|') {
		if !captureDefaultDeny {
			return line
		}
		return redactedValue
	}
	name := line[:3]
	if slices.Contains(CapturePassThroughSegments, name) {
		return line
	}
	separator := string(line[3])
	fields := strings.Split(line, separator)
	// fields[0] is the segment name and fields[i] is field i, except in MSH,
	// whose first field is the separator itself: there fields[i] is MSH-(i+1).
	offset := 0
	if name == "MSH" {
		offset = 1
	}
	masked, listed := CaptureRedactedFields[name]
	if !listed {
		if !captureDefaultDeny {
			return line
		}
		for index := 1; index < len(fields); index++ {
			maskField(fields, index)
		}
		return strings.Join(fields, separator)
	}
	for _, field := range masked {
		maskField(fields, field-offset)
	}
	for index := captureSegmentFieldCounts[name] - offset + 1; index < len(fields); index++ {
		maskField(fields, index)
	}
	return strings.Join(fields, separator)
}

// maskField replaces fields[index] when it exists and is not empty.
func maskField(fields []string, index int) {
	if index > 0 && index < len(fields) && fields[index] != "" {
		fields[index] = redactedValue
	}
}

// isSegmentName reports whether name is three upper-case letters or digits,
// the shape of an HL7 segment ID.
func isSegmentName(name string) bool {
	for index := 0; index < len(name); index++ {
		character := name[index]
		if (character < 'A' || character > 'Z') && (character < '0' || character > '9') {
			return false
		}
	}
	return true
}

// hl7FieldSeparator is MSH-1, the character that follows the segment name of
// the first MSH segment, or '|' when there is none.
func hl7FieldSeparator(lines []string) byte {
	for _, line := range lines {
		if len(line) >= 4 && strings.HasPrefix(line, "MSH") {
			return line[3]
		}
	}
	return '|'
}

// redactSampleWith applies the requested redactor. An unknown redaction is
// refused rather than defaulted, so a caller can never silently get the weaker
// one.
func redactSampleWith(redaction SampleRedaction, format events.SourceFormat, raw string) (string, error) {
	switch redaction {
	case SampleRedactionDefault:
		return redactSample(format, raw), nil
	case SampleRedactionCapture:
		if format != events.FormatHL7v2 {
			return "[redacted]", nil
		}
		return RedactCapturedHL7v2(raw), nil
	default:
		return "", fmt.Errorf("%w: unsupported sample redaction %q", ErrInvalid, redaction)
	}
}

// validateSampleRedaction refuses a redaction the policy cannot honour: the
// capture redactor is redact-only.
func validateSampleRedaction(redaction SampleRedaction, policy PHIPolicy) error {
	switch redaction {
	case SampleRedactionDefault:
		return nil
	case SampleRedactionCapture:
		if policy != PHIPolicyRedact {
			return fmt.Errorf("%w: a captured sample is never retained", ErrInvalid)
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported sample redaction %q", ErrInvalid, redaction)
	}
}
