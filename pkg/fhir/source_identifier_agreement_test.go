package fhir_test

import (
	"encoding/json"
	"strings"
	"testing"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/fhirout"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/fhir"
)

// TestUSCoreMapper_SourceSystemAgreesWithFhirout pins the one namespace to two
// implementations.
//
// The 2026-09-08 decision names `fhirout.SourceIdentifierSystem` the place the
// `urn:fi-fhir:source:` namespace is minted. Slice 5.1c-α needs the mapper to
// emit the same system and may not change fhirout, so the mapper mints it too.
// Two mints are only safe while they agree byte for byte: if they diverged, the
// durable transport's ensureIdentifier would stop recognising the mapper's
// identifier as its key and append a second one to every delivered Encounter.
func TestUSCoreMapper_SourceSystemAgreesWithFhirout(t *testing.T) {
	for _, source := range []string{
		"main-hospital-adt",
		" padded-source ",
		"lab feed/2",
		"ümlaut?&=#",
	} {
		t.Run(source, func(t *testing.T) {
			want, err := fhirout.SourceIdentifierSystem(source)
			if err != nil {
				t.Fatalf("fhirout.SourceIdentifierSystem: %v", err)
			}
			mapper := fhir.NewUSCoreMapper()
			mapper.Source = source
			encounter := mapper.MapEncounter(&events.Encounter{ID: "V1"}, "")
			if got := encounter.Identifier[0].System; got != want {
				t.Fatalf("mapper mints %q, fhirout keys on %q", got, want)
			}
		})
	}
}

// TestUSCoreMapper_BareMRNIsKeyedUnderTheSourceNamespace pins the default
// medical-record-number system (ROADMAP "Decide the default MRN identifier
// system", decided 2026-12-03).
//
// An `MR` identifier with no assigning authority, and the Patient.MRN
// convenience field the mapper backfills as one, are source-assigned values
// like any other bare identifier: the mapper qualifies them under
// `urn:fi-fhir:source:<source>`, which is exactly the system fhirout keys the
// Patient's conditional update on. Until then the mapper defaulted `MR` to the
// example URL `http://hospital.example.org/mrn`, so the key never matched the
// mapper's identifier and every delivered Patient carried the MRN twice: once
// under the example URL (an error for the HL7 validator) and once under the key
// ensureIdentifier appended.
//
// Without a source the identifier has no system, as for every other bare type;
// the example URL is a default nowhere.
func TestUSCoreMapper_BareMRNIsKeyedUnderTheSourceNamespace(t *testing.T) {
	const source = "main-hospital-adt"
	const exampleSystem = "http://hospital.example.org/mrn"
	want, err := fhirout.SourceIdentifierSystem(source)
	if err != nil {
		t.Fatalf("fhirout.SourceIdentifierSystem: %v", err)
	}

	patients := map[string]events.Patient{
		"bare MR identifier": {Identifiers: events.IdentifierSet{Identifiers: []events.Identifier{
			{Type: "MR", Value: "MRN-1"},
		}}},
		"MRN convenience field": {MRN: "MRN-1"},
	}
	for name, patient := range patients {
		t.Run(name, func(t *testing.T) {
			mapper := fhir.NewUSCoreMapper()
			if got := mapper.IdentifierSystemMap["MR"]; got != "" {
				t.Fatalf("NewUSCoreMapper configures MR as %q; the default must be the source namespace", got)
			}

			mapper.Source = source
			mapped := mapper.MapPatient(&patient)
			if len(mapped.Identifier) != 1 || mapped.Identifier[0].System != want {
				t.Fatalf("with a source the MRN is %+v, want one identifier under %q", mapped.Identifier, want)
			}

			mapper.Source = ""
			mapped = mapper.MapPatient(&patient)
			if len(mapped.Identifier) != 1 || mapped.Identifier[0].System != "" {
				t.Fatalf("without a source the MRN is %+v, want one identifier with no system", mapped.Identifier)
			}

			// The durable transport: the key is the mapper's own identifier, so
			// the delivered Patient carries the MRN once, under the key.
			event := &events.PatientAdmitEvent{
				EventMeta: events.EventMeta{Type: events.EventPatientAdmit, Source: source},
				Patient:   patient,
				Encounter: events.Encounter{ID: "VISIT-1"},
			}
			projection, err := fhirout.ProjectEvent(event)
			if err != nil {
				t.Fatalf("ProjectEvent: %v", err)
			}
			key := projection.Resources[0].Key
			if key != (fhir.Identifier{System: want, Value: "MRN-1"}) {
				t.Fatalf("Patient key = %+v, want %q|MRN-1", key, want)
			}
			bundle, err := fhirout.CreateConditionalTransactionBundle(projection)
			if err != nil {
				t.Fatalf("CreateConditionalTransactionBundle: %v", err)
			}
			var delivered struct {
				Identifier []fhir.Identifier `json:"identifier"`
			}
			if err := json.Unmarshal(bundle.Entry[0].Resource, &delivered); err != nil {
				t.Fatalf("decode delivered Patient: %v", err)
			}
			if len(delivered.Identifier) != 1 || delivered.Identifier[0].System != key.System ||
				delivered.Identifier[0].Value != key.Value {
				t.Fatalf("delivered Patient identifiers = %+v, want exactly the key %+v", delivered.Identifier, key)
			}
			raw, _ := json.Marshal(bundle)
			if strings.Contains(string(raw), exampleSystem) {
				t.Fatalf("the delivered bundle still carries %s: %s", exampleSystem, raw)
			}
		})
	}
}
