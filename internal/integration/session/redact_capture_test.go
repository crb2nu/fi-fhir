package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
)

// captureRedactionTable is this test's own copy of the published table in
// docs/operations/PHI-RETENTION.md ("Captured and peeked samples"). It is
// written out rather than read from CaptureRedactedFields so that shrinking the
// production table fails here instead of quietly shrinking the proof with it.
// MSH's field numbers are the standard's: MSH-1 is the separator itself.
var captureRedactionTable = []struct {
	segment string
	fields  int // the segment's field count in HL7 v2.5.1
	masked  []int
}{
	{segment: "MSH", fields: 21, masked: []int{7, 8}},
	{segment: "EVN", fields: 7, masked: []int{2, 3, 5, 6}},
	{segment: "PID", fields: 39, masked: []int{2, 3, 4, 5, 6, 7, 9, 11, 12, 13, 14, 18, 19, 20, 21, 23, 29, 33}},
	{segment: "PD1", fields: 21, masked: []int{4, 10, 13, 14, 17, 18}},
	{segment: "ROL", fields: 12, masked: []int{4, 5, 6, 11, 12}},
	{segment: "NK1", fields: 39, masked: []int{2, 4, 5, 6, 8, 9, 12, 13, 16, 26, 30, 31, 32, 33, 37, 38}},
	{segment: "PV1", fields: 52, masked: []int{3, 5, 6, 7, 8, 9, 11, 17, 19, 20, 25, 30, 35, 37, 42, 43, 44, 45, 50, 52}},
	{segment: "PV2", fields: 49, masked: []int{1, 3, 4, 5, 6, 8, 9, 12, 13, 14, 17, 26, 28, 29, 33, 46, 47, 48}},
	{segment: "DB1", fields: 8, masked: []int{3, 5, 6, 7, 8}},
	{segment: "OBX", fields: 25, masked: []int{5, 13, 14, 16, 19, 20, 21, 22, 25}},
	{segment: "AL1", fields: 6, masked: []int{5, 6}},
	{segment: "DG1", fields: 21, masked: []int{4, 5, 16, 19}},
	{segment: "DRG", fields: 11, masked: []int{2}},
	{segment: "PR1", fields: 20, masked: []int{4, 5, 8, 11, 12}},
	{segment: "GT1", fields: 57, masked: []int{2, 3, 4, 5, 6, 7, 8, 12, 13, 14, 16, 17, 18, 19, 21, 24, 29, 31, 32, 42, 45, 46, 51, 56}},
	{segment: "IN1", fields: 53, masked: []int{6, 8, 9, 10, 11, 12, 13, 14, 16, 18, 19, 24, 26, 28, 29, 30, 36, 44, 49, 51, 52}},
	{segment: "IN2", fields: 72, masked: []int{1, 2, 3, 6, 7, 8, 9, 10, 12, 13, 17, 22, 26, 40, 44, 45, 49, 50, 52, 53, 55, 56, 61, 63, 64, 69, 70}},
	{segment: "ACC", fields: 11, masked: []int{1, 3, 7, 8, 9, 11}},
	{segment: "MRG", fields: 7, masked: []int{1, 2, 3, 4, 5, 6, 7}},
	{segment: "NTE", fields: 4, masked: []int{3}},
}

// capturePassThrough is this test's own copy of the published pass-through
// list: SFT and its v2.5.1 field count.
var capturePassThrough = map[string]int{"SFT": 6}

// denySentinel is planted in every field of every default-deny segment. It is
// distinct from the SYN- values the table proofs plant, so a failure under the
// capturedenyleak tag is the default deny's and no other proof's.
const denySentinel = "DENYSENTINEL4413"

// syntheticField is a unique, obviously synthetic value for one field. It has a
// repetition and components so a test can tell "the whole field was masked"
// from "the first component was masked".
func syntheticField(segment string, field int) string {
	stem := fmt.Sprintf("SYN-%s%02d", segment, field)
	return stem + "-A^" + stem + "-B~" + stem + "-C"
}

// syntheticSegment populates every field of one segment, numbered as the
// standard numbers them; MSH-1 is the separator and MSH-2 the encoding
// characters.
func syntheticSegment(segment string, fields int, separator string) string {
	values := make([]string, 0, fields+1)
	values = append(values, segment)
	first := 1
	if segment == "MSH" {
		values[0] = "MSH" + separator + `^~\&`
		first = 3
	}
	for field := first; field <= fields; field++ {
		values = append(values, syntheticField(segment, field))
	}
	return strings.Join(values, separator)
}

// syntheticMSH is an MSH segment declaring separator as its field separator.
func syntheticMSH(separator string) string {
	return "MSH" + separator + `^~\&` + separator + "SENDER" + separator + "FAC" + separator + "FI-FHIR" + separator + "FAC" +
		separator + "20260926120000" + separator + separator + "ADT^A01^ADT_A01" + separator + "control-1" +
		separator + "P" + separator + "2.5.1"
}

// syntheticCaptureMessage is one message whose table segments carry a
// synthetic value in every field and one field past the segment's v2.5.1
// field count, so the "past the count" rule is exercised on every segment.
func syntheticCaptureMessage(separator string) string {
	segments := make([]string, 0, len(captureRedactionTable)+1)
	for _, row := range captureRedactionTable {
		segments = append(segments, syntheticSegment(row.segment, row.fields+1, separator))
	}
	segments = append(segments, syntheticSegment("SFT", capturePassThrough["SFT"]+1, separator))
	return strings.Join(segments, "\r") + "\r"
}

// fieldValue is field n of a split segment, numbered as the standard numbers
// it: in MSH, split[i] is MSH-(i+1).
func fieldValue(fields []string, segment string, field int) string {
	index := field
	if segment == "MSH" {
		index = field - 1
	}
	if index < 1 || index >= len(fields) {
		return ""
	}
	return fields[index]
}

// segmentFields splits the redacted output's line for one segment.
func segmentFields(t *testing.T, redacted, segment, separator string) []string {
	t.Helper()
	for _, line := range strings.Split(redacted, "\n") {
		if strings.HasPrefix(line, segment+separator) {
			return strings.Split(line, separator)
		}
	}
	t.Fatalf("segment %s is missing from the redacted output:\n%s", segment, redacted)
	return nil
}

// publishedCaptureTable reads the table and the pass-through list out of
// docs/operations/PHI-RETENTION.md.
func publishedCaptureTable(t *testing.T) (map[string][]int, []string) {
	t.Helper()
	document, err := os.ReadFile(filepath.Clean("../../../docs/operations/PHI-RETENTION.md"))
	if err != nil {
		t.Fatalf("read PHI-RETENTION.md: %v", err)
	}
	lines := strings.Split(string(document), "\n")
	table := map[string][]int{}
	var passThrough []string
	declaredTotal, total := -1, 0
	for index, line := range lines {
		if strings.HasPrefix(line, "**Pass-through:**") {
			for _, part := range strings.Split(line, "`")[1:] {
				if len(part) == 3 && isSegmentName(part) {
					passThrough = append(passThrough, part)
				}
			}
		}
		if !strings.HasPrefix(line, "The table, HL7 v2.5.1 field numbers and names (") {
			continue
		}
		if _, err := fmt.Sscanf(strings.TrimPrefix(line, "The table, HL7 v2.5.1 field numbers and names ("), "%d fields):", &declaredTotal); err != nil {
			t.Fatalf("the table's heading %q does not state its field total: %v", line, err)
		}
		for _, row := range lines[index+1:] {
			if row == "" && len(table) > 0 {
				break
			}
			if !strings.HasPrefix(row, "| ") || strings.HasPrefix(row, "| Segment") {
				continue
			}
			cells := strings.Split(row, "|")
			var segment string
			var count int
			if _, err := fmt.Sscanf(strings.TrimSpace(cells[1]), "%s (%d)", &segment, &count); err != nil {
				t.Fatalf("published row %q: %v", row, err)
			}
			for _, entry := range strings.Split(strings.TrimSpace(cells[2]), " · ") {
				number, err := strconv.Atoi(strings.Fields(entry)[0])
				if err != nil {
					t.Fatalf("published row %s entry %q has no field number", segment, entry)
				}
				table[segment] = append(table[segment], number)
			}
			if len(table[segment]) != count {
				t.Errorf("published row %s says (%d) and lists %d fields", segment, count, len(table[segment]))
			}
			total += count
		}
	}
	if declaredTotal != total {
		t.Errorf("the published table's heading says %d fields; its rows hold %d", declaredTotal, total)
	}
	return table, passThrough
}

func TestCaptureRedactedFieldsMatchesThePublishedTable(t *testing.T) {
	copied := make(map[string][]int, len(captureRedactionTable))
	counts := make(map[string]int, len(captureRedactionTable))
	for _, row := range captureRedactionTable {
		copied[row.segment] = append([]int(nil), row.masked...)
		counts[row.segment] = row.fields
	}
	production := make(map[string][]int, len(CaptureRedactedFields))
	for segment, fields := range CaptureRedactedFields {
		sorted := append([]int(nil), fields...)
		sort.Ints(sorted)
		production[segment] = sorted
	}
	if !reflect.DeepEqual(production, copied) {
		t.Fatalf("CaptureRedactedFields = %v\nthis test's copy of the published table = %v", production, copied)
	}
	if !reflect.DeepEqual(captureSegmentFieldCounts, counts) {
		t.Fatalf("captureSegmentFieldCounts = %v\nthe v2.5.1 field counts = %v", captureSegmentFieldCounts, counts)
	}
	published, passThrough := publishedCaptureTable(t)
	if !reflect.DeepEqual(published, copied) {
		t.Fatalf("docs/operations/PHI-RETENTION.md publishes %v\nthe code's table is %v", published, copied)
	}
	if !reflect.DeepEqual(passThrough, CapturePassThroughSegments) || len(capturePassThrough) != len(CapturePassThroughSegments) {
		t.Fatalf("published pass-through %v, code %v, this test's copy %v", passThrough, CapturePassThroughSegments, capturePassThrough)
	}
	for _, segment := range CapturePassThroughSegments {
		if _, listed := CaptureRedactedFields[segment]; listed {
			t.Fatalf("%s is both in the table and on the pass-through list", segment)
		}
	}
}

// TestRedactCapturedHL7v2_MasksEveryTableField is the capture redactor's pin:
// with a synthetic value in every field of the table's segments, every table
// field is replaced whole and no fragment of its value survives anywhere in the
// output, every field the table does not list survives byte for byte, and the
// field past each segment's v2.5.1 field count is masked.
func TestRedactCapturedHL7v2_MasksEveryTableField(t *testing.T) {
	message := syntheticCaptureMessage("|")
	redacted := RedactCapturedHL7v2(message)
	for _, row := range captureRedactionTable {
		t.Run(row.segment, func(t *testing.T) {
			fields := segmentFields(t, redacted, row.segment, "|")
			wantLength := row.fields + 2
			if row.segment == "MSH" {
				wantLength = row.fields + 1
			}
			if len(fields) != wantLength {
				t.Fatalf("%s has %d values after redaction, want %d", row.segment, len(fields), wantLength)
			}
			masked := make(map[int]bool, len(row.masked)+1)
			for _, field := range row.masked {
				masked[field] = true
			}
			masked[row.fields+1] = true
			first := 1
			if row.segment == "MSH" {
				first = 3
				if fields[1] != `^~\&` {
					t.Fatalf("MSH-2 = %q, want the encoding characters unchanged", fields[1])
				}
			}
			for field := first; field <= row.fields+1; field++ {
				got := fieldValue(fields, row.segment, field)
				stem := fmt.Sprintf("SYN-%s%02d", row.segment, field)
				switch {
				case masked[field]:
					if got != redactedValue {
						t.Errorf("%s-%d = %q, want %q", row.segment, field, got, redactedValue)
					}
					if strings.Contains(redacted, stem) {
						t.Errorf("%s-%d: a fragment of the masked value (%s) survived", row.segment, field, stem)
					}
				case got != syntheticField(row.segment, field):
					t.Errorf("%s-%d = %q; a field outside the table must survive unchanged", row.segment, field, got)
				}
			}
		})
	}
	if strings.Contains(redacted, "\r") {
		t.Fatal("the redacted output kept a carriage return; segments are LF-separated like redactHL7v2's")
	}
}

// TestRedactCapturedHL7v2_PassThroughSegmentsAreUntouched: a pass-through
// segment survives byte for byte, the field past its count included.
func TestRedactCapturedHL7v2_PassThroughSegmentsAreUntouched(t *testing.T) {
	for _, separator := range []string{"|", "#"} {
		for segment, count := range capturePassThrough {
			line := syntheticSegment(segment, count+1, separator)
			redacted := RedactCapturedHL7v2(syntheticMSH(separator) + "\r" + line + "\r")
			if !strings.Contains(redacted, "\n"+line+"\n") {
				t.Fatalf("pass-through %s changed under separator %q:\n%s", segment, separator, redacted)
			}
		}
	}
}

// denySegments are default-deny segments a real ADT feed carries or a vendor
// invents: a Z-segment, an unknown name, the ADT segments left to default deny
// on purpose, and order segments.
var denySegments = []string{"ZPI", "ZZ9", "XYZ", "IN3", "UB1", "UB2", "PDA", "IAM", "CON", "ARV", "ORC", "OBR"}

// TestRedactCapturedHL7v2_DefaultDenyMasksEveryUnlistedSegment is the default
// deny's proof: every non-empty field of a segment outside the table and the
// pass-through list is masked, every empty one stays empty, and the sentinel
// planted in each survives nowhere. The capturedenyleak build tag turns default
// deny off, and this test must then fail on the sentinel
// (make capture-redactor-negative-control).
func TestRedactCapturedHL7v2_DefaultDenyMasksEveryUnlistedSegment(t *testing.T) {
	for _, separator := range []string{"|", "#"} {
		lines := []string{syntheticMSH(separator)}
		for _, segment := range denySegments {
			lines = append(lines, strings.Join([]string{
				segment, "1", "", denySentinel + "-" + segment + "^Name~Alias", "", "555-0100", denySentinel + "-" + segment + "-tail",
			}, separator))
		}
		lines = append(lines, "free text "+denySentinel+" wrapped onto its own line", "NTE")
		redacted := RedactCapturedHL7v2(strings.Join(lines, "\r"))
		if strings.Contains(redacted, denySentinel) {
			t.Fatalf("default deny let a sentinel through under separator %q:\n%s", separator, redacted)
		}
		output := strings.Split(redacted, "\n")
		for index, segment := range denySegments {
			want := strings.Join([]string{segment, redactedValue, "", redactedValue, "", redactedValue, redactedValue}, separator)
			if output[index+1] != want {
				t.Errorf("%s = %q, want %q", segment, output[index+1], want)
			}
		}
		if output[len(output)-2] != redactedValue || output[len(output)-1] != "NTE" {
			t.Errorf("a non-segment line became %q and a bare segment name %q; want %q and NTE",
				output[len(output)-2], output[len(output)-1], redactedValue)
		}
	}
}

// TestRedactCapturedHL7v2_NoFieldOfADefaultDenySegmentSurvives is the
// property: over many generated segments with names outside the table and the
// pass-through list, random field counts, random empty fields, components,
// repetitions, and separators, every output field is either empty (and was
// empty) or the redaction marker, and the segment keeps its field count.
func TestRedactCapturedHL7v2_NoFieldOfADefaultDenySegmentSurvives(t *testing.T) {
	random := rand.New(rand.NewPCG(4413, 2026))
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	checked := 0
	for iteration := 0; iteration < 2000; iteration++ {
		name := string([]byte{alphabet[random.IntN(26)], alphabet[random.IntN(len(alphabet))], alphabet[random.IntN(len(alphabet))]})
		if _, listed := CaptureRedactedFields[name]; listed || slices.Contains(CapturePassThroughSegments, name) {
			continue
		}
		separator := []string{"|", "#", "!"}[random.IntN(3)]
		fields := []string{name}
		for field := 0; field < 1+random.IntN(40); field++ {
			value := ""
			if random.IntN(3) > 0 {
				value = fmt.Sprintf("v%d^c%d&s~r%d", random.Uint32(), field, iteration)
			}
			fields = append(fields, value)
		}
		line := strings.Join(fields, separator)
		redacted := strings.Split(RedactCapturedHL7v2(syntheticMSH(separator)+"\r"+line), "\n")
		got := strings.Split(redacted[1], separator)
		if len(got) != len(fields) || got[0] != name {
			t.Fatalf("%s lost its shape: %q became %q", name, line, redacted[1])
		}
		for index := 1; index < len(fields); index++ {
			want := ""
			if fields[index] != "" {
				want = redactedValue
			}
			if got[index] != want {
				t.Fatalf("%s-%d = %q from %q, want %q", name, index, got[index], fields[index], want)
			}
		}
		checked++
	}
	if checked < 1000 {
		t.Fatalf("only %d generated segments fell outside the table; the property checked too little", checked)
	}
}

// TestRedactCapturedHL7v2_IsASupersetOfTheLegacyRedactor: every field the
// pasted-sample redactor masks, the capture redactor masks too — including on
// a literal "PID|" line of a message whose MSH-1 declares another separator,
// which redactHL7v2 masks because it never reads MSH-1 — over a corpus that
// carries every table segment, the pass-through segment, and default-deny
// segments.
func TestRedactCapturedHL7v2_IsASupersetOfTheLegacyRedactor(t *testing.T) {
	withDeny := syntheticCaptureMessage("|")
	for _, segment := range denySegments {
		withDeny += syntheticSegment(segment, 12, "|") + "\r"
	}
	for name, message := range map[string]string{
		"every table segment populated":     syntheticCaptureMessage("|"),
		"table, pass-through and deny":      withDeny,
		"under an MSH-1 of '#'":             syntheticCaptureMessage("#"),
		"a PID| line under an MSH-1 of '#'": syntheticMSH("#") + "\r" + syntheticSegment("PID", 39, "|") + "\r" + syntheticSegment("NK1", 39, "#") + "\r" + syntheticSegment("ZPI", 9, "#") + "\r",
	} {
		t.Run(name, func(t *testing.T) {
			legacy := strings.Split(redactHL7v2(message), "\n")
			captured := RedactCapturedHL7v2(message)
			capture := strings.Split(captured, "\n")
			if len(legacy) != len(capture) {
				t.Fatalf("line counts differ: legacy %d, capture %d", len(legacy), len(capture))
			}
			checked := 0
			for line := range legacy {
				legacyFields := strings.Split(legacy[line], "|")
				captureFields := strings.Split(capture[line], "|")
				for field, value := range legacyFields {
					if value != redactedValue {
						continue
					}
					checked++
					if field >= len(captureFields) || captureFields[field] != redactedValue {
						t.Errorf("%s-%d is masked by redactHL7v2 but not by RedactCapturedHL7v2", legacyFields[0], field)
					}
				}
			}
			if strings.HasPrefix(message, "MSH|") || strings.Contains(message, "\rPID|") {
				if checked != 6 {
					t.Fatalf("the legacy redactor masked %d fields of the fixture, want its six PID fields", checked)
				}
			}
			for _, field := range CaptureRedactedFields["PID"] {
				if stem := fmt.Sprintf("SYN-PID%02d", field); strings.Contains(captured, stem) {
					t.Errorf("PID-%d survived the capture redactor (%s)", field, stem)
				}
			}
		})
	}
}

// TestRedactCapturedHL7v2_ReadsTheFieldSeparatorFromMSH: a message declaring
// '#' is masked by field exactly as one declaring '|' is.
func TestRedactCapturedHL7v2_ReadsTheFieldSeparatorFromMSH(t *testing.T) {
	pipe := RedactCapturedHL7v2(syntheticCaptureMessage("|"))
	hash := RedactCapturedHL7v2(syntheticCaptureMessage("#"))
	if strings.ReplaceAll(hash, "#", "|") != pipe {
		t.Fatalf("a message declaring '#' was masked differently from one declaring '|':\n%s\n---\n%s", hash, pipe)
	}
	fields := segmentFields(t, hash, "PID", "#")
	if fields[5] != redactedValue || fields[3] != redactedValue || fields[8] != syntheticField("PID", 8) {
		t.Fatalf("a message declaring '#' as its field separator was not masked by field: %q", fields[:9])
	}
	for _, row := range captureRedactionTable {
		for _, field := range row.masked {
			if stem := fmt.Sprintf("SYN-%s%02d", row.segment, field); strings.Contains(hash, stem) {
				t.Fatalf("%s survived under a non-default field separator", stem)
			}
		}
	}
}

func TestRedactCapturedHL7v2_KeepsEmptyFieldsEmpty(t *testing.T) {
	message := "MSH|^~\\&|S|F|R|F|20260926||ADT^A01|c|P|2.5.1\rPID|1||||Synthetic^Name\rNK1|1\rZPI|||x||\r"
	redacted := RedactCapturedHL7v2(message)
	want := "MSH|^~\\&|S|F|R|F|REDACTED||ADT^A01|c|P|2.5.1\nPID|1||||REDACTED\nNK1|1\nZPI|||REDACTED||\n"
	if redacted != want {
		t.Fatalf("RedactCapturedHL7v2 = %q, want %q", redacted, want)
	}
}

// redactedRunMessage is an ADT^A01 as a real feed sends it: PD1, NK1, OBX,
// AL1, DG1, IN1, a Z-segment, and NTE besides MSH, EVN, PID, and PV1, with a
// sentinel in every person field the capture redactor masks.
const redactedRunMessage = "MSH|^~\\&|SENDER|FAC|FI-FHIR|FAC|20260926120000-0400||ADT^A01^ADT_A01|ctl-1|P|2.5.1\r" +
	"EVN|A01|20260926120000|||RUNSENT-OP^Opname|20260926115900-0400\r" +
	"PID|1||RUNSENT-MRN^^^HOSP^MR||RUNSENT-NAME^Pat||19800101|F|||1 Way^^Town^ST^00000||555-0199\r" +
	"PD1|||Clinic^^1|RUNSENT-PCP^Pcpname\r" +
	"NK1|1|RUNSENT-KIN^Kin|SPO|2 Side St^^Town|555-0102\r" +
	"PV1|1|I|UNIT^101^A^FAC||||RUNSENT-ATT^Attname^Doc|||MED|||||||||RUNSENT-VISIT|||||||||||||||||||||||||20260926120000\r" +
	"OBX|1|NM|8302-2^Height^LN||RUNSENT-VALUE|cm|||||F\r" +
	"AL1|1|DA|PCN^Penicillin|SV|RUNSENT-REACTION\r" +
	"DG1|1||I10^Hypertension^I10|RUNSENT-DX\r" +
	"IN1|1|PLAN|COMPANY|Payer||||||||||||RUNSENT-INSURED\r" +
	"ZPI|1|RUNSENT-Z^Name|555-0111\r" +
	"NTE|1||RUNSENT-NOTE\r"

// TestRedactCapturedHL7v2_RedactedSampleStillRuns: a captured A01 carrying
// segments the table masks and segments default deny masks still parses,
// classifies as an inpatient admit, and runs in Preview, and nothing the
// redactor masked reaches the run.
func TestRedactCapturedHL7v2_RedactedSampleStillRuns(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	runner := NewRunner(store, NewHub())
	workspace, err := store.CreateSession(ctx, CreateSessionRequest{Name: "captured run"})
	if err != nil {
		t.Fatal(err)
	}
	sample, err := store.AddSample(ctx, workspace.ID, AddSampleRequest{
		Name: "capture #1", Format: events.FormatHL7v2, Source: "capture:c-1", Raw: redactedRunMessage,
		PHIPolicy: PHIPolicyRedact, Redaction: SampleRedactionCapture,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sample.Raw, "RUNSENT") {
		t.Fatalf("the stored sample kept a masked value:\n%s", sample.Raw)
	}
	run, err := runner.RunHL7v2(ctx, RunRequest{SessionID: workspace.ID, SampleID: sample.ID})
	if err != nil {
		t.Fatalf("RunHL7v2: %v", err)
	}
	if run.Status != RunStatusSucceeded || len(run.Events) != 1 {
		t.Fatalf("run = %s with %d events, want succeeded with one", run.Status, len(run.Events))
	}
	event := run.Events[0]
	if event.Type != string(events.EventPatientAdmit) || event.SourceMessageID != "ctl-1" {
		t.Fatalf("event type %q, source message %q; want patient_admit from ctl-1", event.Type, event.SourceMessageID)
	}
	var payload struct {
		Encounter struct {
			Class      string `json:"class"`
			Classified string `json:"classified_event_type"`
		} `json:"encounter"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Encounter.Class != "I" || payload.Encounter.Classified != "inpatient_admit" {
		t.Fatalf("encounter class %q classified %q, want I and inpatient_admit", payload.Encounter.Class, payload.Encounter.Classified)
	}
	recorded, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(recorded), "RUNSENT") {
		t.Fatalf("a masked value reached the run: %s", recorded)
	}
}

// TestRedactHL7v2_BehaviourPin pins the pasted-sample redactor exactly. The
// capture redactor is new; this one is unchanged by it, and this test is what
// says so.
func TestRedactHL7v2_BehaviourPin(t *testing.T) {
	message := "MSH|^~\\&|SENDER|FAC|FI-FHIR|FAC|20260926120000||ADT^A01^ADT_A01|control-1|P|2.5.1\r\n" +
		"PID|1|ALT-1|MRN-1^^^HOSP^MR|ALT-2|Synthetic^Pat|Maiden^M|19800101|F|Alias^A|2106-3|1 Main St^^Town^ST^00000|CNTY|555-0100|555-0101|EN|S|REL|ACCT-1|000-00-0000|DL-1\r" +
		"NK1|1|Synthetic^Kin|SPO|2 Side St^^Town|555-0102\n" +
		"IN1|1|PLAN|COMPANY|Payer|||||||||||||Synthetic^Insured\r" +
		"PV1|1|I"
	want := "MSH|^~\\&|SENDER|FAC|FI-FHIR|FAC|20260926120000||ADT^A01^ADT_A01|control-1|P|2.5.1\n" +
		"PID|1|ALT-1|REDACTED|ALT-2|REDACTED|Maiden^M|REDACTED|F|Alias^A|2106-3|REDACTED|CNTY|REDACTED|555-0101|EN|S|REL|ACCT-1|REDACTED|DL-1\n" +
		"NK1|1|Synthetic^Kin|SPO|2 Side St^^Town|555-0102\n" +
		"IN1|1|PLAN|COMPANY|Payer|||||||||||||Synthetic^Insured\n" +
		"PV1|1|I"
	if got := redactHL7v2(message); got != want {
		t.Fatalf("redactHL7v2 changed behaviour:\n got %q\nwant %q", got, want)
	}
}

func TestAddSample_CaptureRedaction(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	workspace, err := store.CreateSession(ctx, CreateSessionRequest{Name: "capture redaction"})
	if err != nil {
		t.Fatal(err)
	}
	message := syntheticCaptureMessage("|")

	captured, err := store.AddSample(ctx, workspace.ID, AddSampleRequest{
		Name: "capture #1", Format: events.FormatHL7v2, Source: "capture:c-1", Raw: message,
		PHIPolicy: PHIPolicyRedact, Redaction: SampleRedactionCapture,
	})
	if err != nil {
		t.Fatalf("AddSample with the capture redactor: %v", err)
	}
	if captured.Raw != RedactCapturedHL7v2(message) || !captured.PHIRedacted || captured.Redaction != SampleRedactionCapture {
		t.Fatalf("captured sample = redaction %q, redacted %v, raw matches capture redactor %v",
			captured.Redaction, captured.PHIRedacted, captured.Raw == RedactCapturedHL7v2(message))
	}

	pasted, err := store.AddSample(ctx, workspace.ID, AddSampleRequest{
		Name: "pasted", Format: events.FormatHL7v2, Raw: message,
	})
	if err != nil {
		t.Fatalf("AddSample on the default path: %v", err)
	}
	if pasted.Raw != redactHL7v2(message) || pasted.Redaction != SampleRedactionDefault {
		t.Fatal("the default path no longer applies redactHL7v2 exactly")
	}

	for name, request := range map[string]AddSampleRequest{
		"capture with retain": {Name: "x", Format: events.FormatHL7v2, Raw: message, PHIPolicy: PHIPolicyRetain, Redaction: SampleRedactionCapture},
		"unknown redaction":   {Name: "x", Format: events.FormatHL7v2, Raw: message, Redaction: SampleRedaction("partial")},
	} {
		if _, err := store.AddSample(ctx, workspace.ID, request); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: AddSample error = %v, want ErrInvalid", name, err)
		}
	}
}
