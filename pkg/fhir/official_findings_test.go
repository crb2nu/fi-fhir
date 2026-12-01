package fhir

import (
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
)

// The tests in this file pin the mapper changes of Slice 5.1c-γ, each of which
// removed an error the HL7 validator recorded in
// testdata/fhir/official/findings.ledger.txt. They assert the rule in Go so a
// regression fails here, in a unit test, before it reaches the JRE gate.

// US Core's lab DiagnosticReport requires category v2-0074#LAB (LaboratorySlice).
func TestMapLabResult_CategoryIsDiagnosticServiceSectionLAB(t *testing.T) {
	report, _ := NewUSCoreMapper().MapLabResult(&events.LabResultEvent{
		Patient: events.Patient{MRN: "MRN-1"},
		Test:    events.LabTest{LOINCCode: "58410-2"},
		Result:  events.LabValue{Status: "final"},
	})
	if report == nil || len(report.Category) != 1 || len(report.Category[0].Coding) != 1 {
		t.Fatalf("report category = %+v, want one coding", report)
	}
	coding := report.Category[0].Coding[0]
	if coding.System != "http://terminology.hl7.org/CodeSystem/v2-0074" || coding.Code != "LAB" {
		t.Fatalf("category = %s#%s, want v2-0074#LAB", coding.System, coding.Code)
	}
}

// us-core-8: a final report carries effective[x] when the source states an
// observation time.
func TestMapLabResult_EffectiveFromObservationTimes(t *testing.T) {
	early := time.Date(2026, 8, 9, 14, 0, 0, 0, time.UTC)
	late := time.Date(2026, 8, 9, 14, 30, 0, 0, time.UTC)
	lab := func(primary time.Time, observed ...time.Time) *events.LabResultEvent {
		event := &events.LabResultEvent{
			Patient: events.Patient{MRN: "MRN-1"},
			Test:    events.LabTest{LOINCCode: "58410-2"},
			Result:  events.LabValue{Status: "final", ObservationTime: primary},
		}
		for _, at := range observed {
			event.Results = append(event.Results, events.LabObservation{
				Test:   events.LabTest{LOINCCode: "6690-2"},
				Result: events.LabValue{Value: "1", Status: "final", ObservationTime: at},
			})
		}
		return event
	}

	tests := []struct {
		name          string
		event         *events.LabResultEvent
		wantEffective string
	}{
		{"primary observation time wins", lab(late, early), late.Format(time.RFC3339)},
		{"earliest observation when the primary has none", lab(time.Time{}, late, early), early.Format(time.RFC3339)},
		{"no observation time leaves effective absent", lab(time.Time{}, time.Time{}), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report, _ := NewUSCoreMapper().MapLabResult(tc.event)
			if report.EffectiveDateTime != tc.wantEffective {
				t.Errorf("effectiveDateTime = %q, want %q", report.EffectiveDateTime, tc.wantEffective)
			}
		})
	}
}

// us-core-9: issued is the report time the source stated (ReportedAt), and
// only that. EventMeta.Timestamp is the processing time for a lab result, so
// using it would make the Bundle differ on every replay of the same message.
func TestMapLabResult_IssuedIsTheSourceReportTime(t *testing.T) {
	processed := time.Date(2026, 8, 9, 15, 0, 0, 0, time.UTC)
	reported := time.Date(2026, 8, 9, 14, 45, 0, 0, time.UTC)
	lab := func(reportedAt time.Time) *events.LabResultEvent {
		return &events.LabResultEvent{
			EventMeta:  events.EventMeta{Timestamp: processed},
			Patient:    events.Patient{MRN: "MRN-1"},
			Test:       events.LabTest{LOINCCode: "58410-2"},
			Result:     events.LabValue{Status: "final"},
			ReportedAt: reportedAt,
		}
	}

	report, _ := NewUSCoreMapper().MapLabResult(lab(reported))
	if report.Issued == nil || !report.Issued.Equal(reported) {
		t.Fatalf("issued = %v, want the report time %v", report.Issued, reported)
	}

	report, _ = NewUSCoreMapper().MapLabResult(lab(time.Time{}))
	if report.Issued != nil {
		t.Fatalf("issued = %v with no report time, want absent (never the processing time %v)", report.Issued, processed)
	}
}

// A bare source-assigned id is qualified under the source, like a bare visit
// number, and is never claimed to be a URI (urn:ietf:rfc:3986).
func TestBareLocalIdentifiersAreQualifiedUnderTheSource(t *testing.T) {
	const wantSystem = "urn:fi-fhir:source:lab-east"
	build := func(source string) map[string][]Identifier {
		mapper := NewUSCoreMapper()
		mapper.Source = source
		return map[string][]Identifier{
			"Location": mapper.MapLocation(&events.FacilityLocationEvent{
				FacilityLocation: events.FacilityLocation{ID: "loc-1", Name: "Ward"},
			}).Identifier,
			"Organization": mapper.MapOrganization(&events.OrganizationEvent{
				Organization: events.Organization{ID: "org-1", Name: "Hospital"},
			}).Identifier,
			"Practitioner": mapper.MapPractitioner(&events.PractitionerEvent{
				Practitioner: events.Practitioner{ID: "prac-1", FamilyName: "Smith"},
			}).Identifier,
			"PractitionerRole": mapper.MapPractitionerRole(&events.PractitionerRoleEvent{
				PractitionerRole: events.PractitionerRole{ID: "role-1"},
			}).Identifier,
			"RelatedPerson": mapper.MapRelatedPerson(&events.RelatedPersonEvent{
				RelatedPerson: events.RelatedPerson{ID: "rp-1", PatientID: "MRN-1"},
			}, "Patient/MRN-1").Identifier,
		}
	}

	for resourceType, identifiers := range build("lab-east") {
		if len(identifiers) != 1 || identifiers[0].System != wantSystem || identifiers[0].Value == "" {
			t.Errorf("%s identifier = %+v, want one under %s", resourceType, identifiers, wantSystem)
		}
	}
	for resourceType, identifiers := range build("") {
		if len(identifiers) != 1 || identifiers[0].System != "" || identifiers[0].Value == "" {
			t.Errorf("%s identifier without a source = %+v, want a value and no system", resourceType, identifiers)
		}
	}
}

// A role code with no stated system is coded only when the HL7 practitioner-role
// code system defines it.
func TestMapPractitionerRoleCode_OnlyDefinedCodesAreCoded(t *testing.T) {
	mapper := NewUSCoreMapper()
	tests := []struct {
		name, code, system, display string
		wantSystem, wantText        string
	}{
		{"defined code", "doctor", "", "Doctor", SystemPractitionerRole, "Doctor"},
		{"undefined code becomes text", "physician", "", "Physician", "", "Physician"},
		{"undefined code without display keeps the code as text", "physician", "", "", "", "physician"},
		{"stated system is kept", "309343006", "http://snomed.info/sct", "Physician", "http://snomed.info/sct", "Physician"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			concept := mapper.mapPractitionerRoleCode(tc.code, tc.system, tc.display)
			gotSystem := ""
			if len(concept.Coding) > 0 {
				gotSystem = concept.Coding[0].System
			}
			if gotSystem != tc.wantSystem || concept.Text != tc.wantText {
				t.Fatalf("coding system %q text %q, want %q and %q", gotSystem, concept.Text, tc.wantSystem, tc.wantText)
			}
		})
	}
}

// US Core's careplan-category code system defines assess-plan and nothing else.
func TestMapCarePlanCategory_OnlyAssessPlanIsCoded(t *testing.T) {
	mapper := NewUSCoreMapper()
	for input, wantText := range map[string]string{
		"discharge":      "Discharge Plan",
		"home-health":    "Home Health Plan",
		"My Custom Plan": "My Custom Plan",
	} {
		categories := mapper.mapCarePlanCategory(input)
		if len(categories) != 2 {
			t.Fatalf("%q: %d categories, want assess-plan and one more", input, len(categories))
		}
		if len(categories[0].Coding) != 1 || categories[0].Coding[0].Code != "assess-plan" {
			t.Errorf("%q: first category = %+v, want assess-plan", input, categories[0])
		}
		if len(categories[1].Coding) != 0 || categories[1].Text != wantText {
			t.Errorf("%q: second category = %+v, want text %q and no coding", input, categories[1], wantText)
		}
	}
	if categories := mapper.mapCarePlanCategory(""); len(categories) != 1 {
		t.Errorf("no category: %d categories, want assess-plan alone", len(categories))
	}
}

// Goal.achievementStatus uses the terminology.hl7.org code system; the
// hl7.org/fhir URL it replaced resolves to nothing.
func TestMapGoal_AchievementStatusSystem(t *testing.T) {
	goal := NewUSCoreMapper().MapGoal(&events.GoalEvent{
		Goal: events.Goal{Description: "Walk daily", LifecycleStatus: "active", AchievementStatus: "improving"},
	}, "Patient/MRN-1")
	if goal == nil || goal.AchievementStatus == nil || len(goal.AchievementStatus.Coding) != 1 {
		t.Fatalf("achievementStatus = %+v, want one coding", goal)
	}
	if got := goal.AchievementStatus.Coding[0].System; got != "http://terminology.hl7.org/CodeSystem/goal-achievement" {
		t.Fatalf("achievementStatus system = %q", got)
	}
}
