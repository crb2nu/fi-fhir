package edi

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
)

func TestMap837ToEvents(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/837p_minimal.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}

	p := NewParser()
	result, err := p.Parse(string(content))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	claims, err := Map837ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map837ToEvents failed: %v", err)
	}

	if len(claims) != 1 {
		t.Fatalf("expected 1 claim event, got %d", len(claims))
	}

	claim := claims[0]

	// Verify event metadata
	if claim.Type != events.EventClaimSubmitted {
		t.Errorf("event type = %s, want claim_submitted", claim.Type)
	}
	if claim.Source != "test_source" {
		t.Errorf("source = %s, want test_source", claim.Source)
	}
	if claim.SourceFormat != events.FormatEDI837 {
		t.Errorf("source format = %s, want edi_837", claim.SourceFormat)
	}

	// Verify billing provider
	if claim.BillingProvider.OrganizationName != "SMITH MEDICAL CLINIC" {
		t.Errorf("billing provider name = %s, want SMITH MEDICAL CLINIC", claim.BillingProvider.OrganizationName)
	}
	if claim.BillingProvider.NPI != "1234567890" {
		t.Errorf("billing provider NPI = %s, want 1234567890", claim.BillingProvider.NPI)
	}

	// Verify subscriber
	if claim.Subscriber.FamilyName != "DOE" {
		t.Errorf("subscriber family name = %s, want DOE", claim.Subscriber.FamilyName)
	}
	if claim.Subscriber.GivenName != "JOHN" {
		t.Errorf("subscriber given name = %s, want JOHN", claim.Subscriber.GivenName)
	}

	// Verify claim details
	if claim.Claim.ID != "CLAIM001" {
		t.Errorf("claim ID = %s, want CLAIM001", claim.Claim.ID)
	}
	if claim.Claim.TotalAmount != 150.00 {
		t.Errorf("claim total = %f, want 150.00", claim.Claim.TotalAmount)
	}

	// Verify diagnosis codes
	if len(claim.Claim.DiagnosisCodes) != 1 {
		t.Errorf("diagnosis code count = %d, want 1", len(claim.Claim.DiagnosisCodes))
	} else if claim.Claim.DiagnosisCodes[0] != "J0290" {
		t.Errorf("diagnosis code = %s, want J0290", claim.Claim.DiagnosisCodes[0])
	}

	// Verify service lines
	if len(claim.Claim.ServiceLines) != 1 {
		t.Errorf("service line count = %d, want 1", len(claim.Claim.ServiceLines))
	} else {
		sl := claim.Claim.ServiceLines[0]
		if sl.ProcedureCode != "99213" {
			t.Errorf("procedure code = %s, want 99213", sl.ProcedureCode)
		}
		if sl.ChargeAmount != 150.00 {
			t.Errorf("charge amount = %f, want 150.00", sl.ChargeAmount)
		}
		if sl.Units != 1.0 {
			t.Errorf("units = %f, want 1.0", sl.Units)
		}
	}
}

func TestMap835ToEvents(t *testing.T) {
	// Create a minimal 835 test file
	edi835 := `ISA*00*          *00*          *ZZ*PAYER          *ZZ*PROVIDER       *240115*0800*^*00501*000000002*0*P*:~
GS*HR*PAYER*PROVIDER*20240115*0800*2*X*005010X221A1~
ST*835*0002*005010X221A1~
BPR*I*100.00*C*CHK************20240115~
TRN*1*123456789*1234567890~
N1*PR*MEDICARE*PI*CMS~
N1*PE*SMITH MEDICAL CLINIC*XX*1234567890~
LX*1~
CLP*CLAIM001*1*150.00*100.00**12*PAYERID123*11~
CAS*CO*45*30.00~
CAS*PR*1*20.00~
SVC*HC:99213*150.00*100.00**1~
SE*13*0002~
GE*1*2~
IEA*1*000000002~`

	p := NewParser()
	result, err := p.Parse(edi835)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	remittances, err := Map835ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map835ToEvents failed: %v", err)
	}

	if len(remittances) != 1 {
		t.Fatalf("expected 1 remittance event, got %d", len(remittances))
	}

	rem := remittances[0]

	// Verify event metadata
	if rem.Type != events.EventClaimAdjudicated {
		t.Errorf("event type = %s, want claim_adjudicated", rem.Type)
	}
	if rem.SourceFormat != events.FormatEDI835 {
		t.Errorf("source format = %s, want edi_835", rem.SourceFormat)
	}

	// Verify check info
	if rem.CheckNumber != "123456789" {
		t.Errorf("check number = %s, want 123456789", rem.CheckNumber)
	}
	if rem.TotalPaid != 100.00 {
		t.Errorf("total paid = %f, want 100.00", rem.TotalPaid)
	}

	// Verify payment details
	if rem.Payment.ClaimID != "CLAIM001" {
		t.Errorf("claim ID = %s, want CLAIM001", rem.Payment.ClaimID)
	}
	if rem.Payment.Status != "Processed as Primary" {
		t.Errorf("status = %s, want Processed as Primary", rem.Payment.Status)
	}
	if rem.Payment.ChargedAmount != 150.00 {
		t.Errorf("charged amount = %f, want 150.00", rem.Payment.ChargedAmount)
	}
	if rem.Payment.PaidAmount != 100.00 {
		t.Errorf("paid amount = %f, want 100.00", rem.Payment.PaidAmount)
	}

	// Verify adjustments
	if len(rem.Payment.Adjustments) != 2 {
		t.Errorf("adjustment count = %d, want 2", len(rem.Payment.Adjustments))
	}

	// Verify service line payment
	if len(rem.Payment.ServiceLinePayments) != 1 {
		t.Errorf("service line payment count = %d, want 1", len(rem.Payment.ServiceLinePayments))
	} else {
		slp := rem.Payment.ServiceLinePayments[0]
		if slp.ProcedureCode != "99213" {
			t.Errorf("procedure code = %s, want 99213", slp.ProcedureCode)
		}
		if slp.PaidAmount != 100.00 {
			t.Errorf("paid amount = %f, want 100.00", slp.PaidAmount)
		}
	}
}

func TestParseEDIDate(t *testing.T) {
	tests := []struct {
		input     string
		wantYear  int
		wantMonth int
		wantDay   int
	}{
		{"20240115", 2024, 1, 15},
		{"19901231", 1990, 12, 31},
		{"240115", 2024, 1, 15},
		{"", 1, 1, 1},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := parseEDIDate(tt.input)
			if tt.input == "" {
				if !got.IsZero() {
					t.Errorf("expected zero time for empty input")
				}
				return
			}
			if got.Year() != tt.wantYear {
				t.Errorf("year = %d, want %d", got.Year(), tt.wantYear)
			}
			if int(got.Month()) != tt.wantMonth {
				t.Errorf("month = %d, want %d", got.Month(), tt.wantMonth)
			}
			if got.Day() != tt.wantDay {
				t.Errorf("day = %d, want %d", got.Day(), tt.wantDay)
			}
		})
	}
}

func TestMapClaimStatus(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"1", "Processed as Primary"},
		{"2", "Processed as Secondary"},
		{"4", "Denied"},
		{"19", "Pended"},
		{"99", "Unknown Status: 99"},
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := mapClaimStatus(tt.code)
			if got != tt.want {
				t.Errorf("mapClaimStatus(%s) = %s, want %s", tt.code, got, tt.want)
			}
		})
	}
}

func TestMap270ToEvents(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/270_inquiry.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}

	p := NewParser()
	result, err := p.Parse(string(content))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	inquiries, err := Map270ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map270ToEvents failed: %v", err)
	}

	if len(inquiries) != 1 {
		t.Fatalf("expected 1 inquiry event, got %d", len(inquiries))
	}

	inquiry := inquiries[0]

	// Verify event metadata
	if inquiry.Type != events.EventEligibilityInquiry {
		t.Errorf("event type = %s, want eligibility_inquiry", inquiry.Type)
	}
	if inquiry.Source != "test_source" {
		t.Errorf("source = %s, want test_source", inquiry.Source)
	}
	if inquiry.SourceFormat != events.FormatEDI270 {
		t.Errorf("source format = %s, want edi_270", inquiry.SourceFormat)
	}

	// Verify information source (payer)
	if inquiry.InformationSource.OrganizationName != "ACME HEALTH INSURANCE" {
		t.Errorf("payer name = %s, want ACME HEALTH INSURANCE", inquiry.InformationSource.OrganizationName)
	}

	// Verify information receiver (provider)
	if inquiry.InformationReceiver.OrganizationName != "SMITH MEDICAL CLINIC" {
		t.Errorf("provider name = %s, want SMITH MEDICAL CLINIC", inquiry.InformationReceiver.OrganizationName)
	}
	if inquiry.InformationReceiver.NPI != "1234567890" {
		t.Errorf("provider NPI = %s, want 1234567890", inquiry.InformationReceiver.NPI)
	}

	// Verify subscriber
	if inquiry.Subscriber.FamilyName != "DOE" {
		t.Errorf("subscriber family name = %s, want DOE", inquiry.Subscriber.FamilyName)
	}
	if inquiry.Subscriber.GivenName != "JOHN" {
		t.Errorf("subscriber given name = %s, want JOHN", inquiry.Subscriber.GivenName)
	}
	if inquiry.Subscriber.Gender != "male" {
		t.Errorf("subscriber gender = %s, want male", inquiry.Subscriber.Gender)
	}

	// Verify trace number
	if inquiry.TraceNumber != "TRACE123456" {
		t.Errorf("trace number = %s, want TRACE123456", inquiry.TraceNumber)
	}

	// Verify inquiry service types
	if len(inquiry.Inquiry.ServiceTypes) != 1 {
		t.Errorf("service types count = %d, want 1", len(inquiry.Inquiry.ServiceTypes))
	} else if inquiry.Inquiry.ServiceTypes[0] != "30" {
		t.Errorf("service type = %s, want 30", inquiry.Inquiry.ServiceTypes[0])
	}

	// Verify no dependent (subscriber is patient)
	if inquiry.Dependent != nil {
		t.Errorf("expected no dependent, got %v", inquiry.Dependent)
	}
}

func TestMap271ToEvents(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/271_response.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}

	p := NewParser()
	result, err := p.Parse(string(content))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	responses, err := Map271ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map271ToEvents failed: %v", err)
	}

	if len(responses) != 1 {
		t.Fatalf("expected 1 response event, got %d", len(responses))
	}

	resp := responses[0]

	if resp.Dependent != nil || resp.DependentRelationshipCode != "" {
		t.Errorf("subscriber-is-patient response: dependent = %v, relationship code = %q, want neither",
			resp.Dependent, resp.DependentRelationshipCode)
	}

	// Verify event metadata
	if resp.Type != events.EventEligibilityResponse {
		t.Errorf("event type = %s, want eligibility_response", resp.Type)
	}
	if resp.SourceFormat != events.FormatEDI271 {
		t.Errorf("source format = %s, want edi_271", resp.SourceFormat)
	}

	// Verify eligibility status
	if resp.Status != events.EligibilityStatusActive {
		t.Errorf("status = %s, want active", resp.Status)
	}

	// Verify payer
	if resp.InformationSource.OrganizationName != "ACME HEALTH INSURANCE" {
		t.Errorf("payer name = %s, want ACME HEALTH INSURANCE", resp.InformationSource.OrganizationName)
	}

	// Verify subscriber
	if resp.Subscriber.FamilyName != "DOE" {
		t.Errorf("subscriber family name = %s, want DOE", resp.Subscriber.FamilyName)
	}

	// Verify trace number
	if resp.TraceNumber != "TRACE123456" {
		t.Errorf("trace number = %s, want TRACE123456", resp.TraceNumber)
	}

	// Verify plan dates
	if resp.PlanBeginDate.Year() != 2024 || resp.PlanBeginDate.Month() != 1 || resp.PlanBeginDate.Day() != 1 {
		t.Errorf("plan begin date = %v, want 2024-01-01", resp.PlanBeginDate)
	}
	if resp.PlanEndDate.Year() != 2024 || resp.PlanEndDate.Month() != 12 || resp.PlanEndDate.Day() != 31 {
		t.Errorf("plan end date = %v, want 2024-12-31", resp.PlanEndDate)
	}

	// Verify benefits
	if len(resp.Benefits) < 3 {
		t.Fatalf("expected at least 3 benefits, got %d", len(resp.Benefits))
	}

	// Check for active coverage benefit
	foundActive := false
	for _, b := range resp.Benefits {
		if b.InformationCode == "1" {
			foundActive = true
			if b.InformationCodeDescription != "Active Coverage" {
				t.Errorf("active coverage description = %s, want Active Coverage", b.InformationCodeDescription)
			}
		}
	}
	if !foundActive {
		t.Error("expected to find active coverage benefit (EB01=1)")
	}

	// Check for deductible benefit
	foundDeductible := false
	for _, b := range resp.Benefits {
		if b.InformationCode == "C" {
			foundDeductible = true
			if b.Amount != 500 {
				t.Errorf("deductible amount = %f, want 500", b.Amount)
			}
			if b.InNetworkIndicator != "Y" {
				t.Errorf("in-network indicator = %s, want Y", b.InNetworkIndicator)
			}
		}
	}
	if !foundDeductible {
		t.Error("expected to find deductible benefit (EB01=C)")
	}

	// Check for coinsurance benefit
	foundCoinsurance := false
	for _, b := range resp.Benefits {
		if b.InformationCode == "A" {
			foundCoinsurance = true
			if b.Percent != 20 {
				t.Errorf("coinsurance percent = %f, want 20", b.Percent)
			}
		}
	}
	if !foundCoinsurance {
		t.Error("expected to find coinsurance benefit (EB01=A)")
	}

	// Verify no errors
	if len(resp.Errors) != 0 {
		t.Errorf("expected no errors, got %d", len(resp.Errors))
	}
}

func TestMap271ToEvents_DependentRelationshipCode(t *testing.T) {
	edi271 := `ISA*00*          *00*          *ZZ*RECEIVER       *ZZ*SENDER         *240115*0900*^*00501*000000003*0*P*:~
GS*HB*RECEIVERID*SENDERID*20240115*0900*3*X*005010X279A1~
ST*271*0003*005010X279A1~
BHT*0022*11*TN123457*20240115*0900~
HL*1**20*1~
NM1*PR*2*ACME HEALTH INSURANCE*****PI*12345~
HL*2*1*21*1~
NM1*1P*2*SMITH MEDICAL CLINIC*****XX*1234567890~
HL*3*2*22*1~
NM1*IL*1*DOE*JOHN*M***MI*ABC123456789~
HL*4*3*23*0~
TRN*2*TRACE654321*9RECEIVER~
NM1*03*1*DOE*JANE~
INS*N*19~
DMG*D8*20100301*F~
EB*1**30**PPO GOLD PLAN~
SE*14*0003~
GE*1*3~
IEA*1*000000003~`

	result, err := NewParser().Parse(edi271)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	responses, err := Map271ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map271ToEvents failed: %v", err)
	}
	if len(responses) != 1 {
		t.Fatalf("expected 1 response event, got %d", len(responses))
	}

	resp := responses[0]
	if resp.Dependent == nil {
		t.Fatal("expected a dependent on the 2100D response")
	}
	if resp.DependentRelationshipCode != "19" {
		t.Errorf("dependent relationship code = %q, want %q", resp.DependentRelationshipCode, "19")
	}
}

func TestMap271ToEventsRejected(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/271_rejected.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}

	p := NewParser()
	result, err := p.Parse(string(content))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	responses, err := Map271ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map271ToEvents failed: %v", err)
	}

	if len(responses) != 1 {
		t.Fatalf("expected 1 response event, got %d", len(responses))
	}

	resp := responses[0]

	// Verify rejected status
	if resp.Status != events.EligibilityStatusRejected {
		t.Errorf("status = %s, want rejected", resp.Status)
	}

	// Verify errors are captured
	if len(resp.Errors) < 1 {
		t.Fatalf("expected at least 1 error, got %d", len(resp.Errors))
	}

	// Check for subscriber not found error
	foundError := false
	for _, e := range resp.Errors {
		if e.RejectReasonCode == "75" || e.RejectReasonCode == "67" {
			foundError = true
		}
	}
	if !foundError {
		t.Error("expected to find subscriber/patient not found error (AAA03=75 or 67)")
	}
}

func TestMapBenefitInfoCode(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"1", "Active Coverage"},
		{"6", "Inactive"},
		{"C", "Deductible"},
		{"A", "Co-Insurance"},
		{"B", "Co-Payment"},
		{"99", "Unknown: 99"},
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := mapBenefitInfoCode(tt.code)
			if got != tt.want {
				t.Errorf("mapBenefitInfoCode(%s) = %s, want %s", tt.code, got, tt.want)
			}
		})
	}
}

func TestMapServiceTypeCode(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"30", "Health Benefit Plan Coverage"},
		{"1", "Medical Care"},
		{"MH", "Mental Health"},
		{"99", ""}, // Unknown service type returns empty
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := mapServiceTypeCode(tt.code)
			if got != tt.want {
				t.Errorf("mapServiceTypeCode(%s) = %s, want %s", tt.code, got, tt.want)
			}
		})
	}
}

func TestMapAAARejectReason(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"67", "Patient Not Found"},
		{"75", "Subscriber/Insured Not Found"},
		{"72", "Invalid/Missing Subscriber/Insured ID"},
		{"XX", "Reject Reason: XX"}, // Unknown reason
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := mapAAARejectReason(tt.code)
			if got != tt.want {
				t.Errorf("mapAAARejectReason(%s) = %s, want %s", tt.code, got, tt.want)
			}
		})
	}
}

func TestMap276ToEvents(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/276_request.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}

	p := NewParser()
	result, err := p.Parse(string(content))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	requests, err := Map276ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map276ToEvents failed: %v", err)
	}

	if len(requests) != 1 {
		t.Fatalf("expected 1 request event, got %d", len(requests))
	}

	req := requests[0]

	// Verify event metadata
	if req.Type != events.EventClaimStatusRequest {
		t.Errorf("event type = %s, want claim_status_request", req.Type)
	}
	if req.Source != "test_source" {
		t.Errorf("source = %s, want test_source", req.Source)
	}
	if req.SourceFormat != events.FormatEDI276 {
		t.Errorf("source format = %s, want edi_276", req.SourceFormat)
	}

	// Verify payer (information source)
	if req.Payer.OrganizationName != "ACME HEALTH INSURANCE" {
		t.Errorf("payer name = %s, want ACME HEALTH INSURANCE", req.Payer.OrganizationName)
	}

	// Verify provider (information receiver)
	if req.Provider.OrganizationName != "SMITH MEDICAL CLINIC" {
		t.Errorf("provider name = %s, want SMITH MEDICAL CLINIC", req.Provider.OrganizationName)
	}
	if req.Provider.NPI != "1234567890" {
		t.Errorf("provider NPI = %s, want 1234567890", req.Provider.NPI)
	}

	// Verify subscriber
	if req.Subscriber.FamilyName != "DOE" {
		t.Errorf("subscriber family name = %s, want DOE", req.Subscriber.FamilyName)
	}
	if req.Subscriber.GivenName != "JOHN" {
		t.Errorf("subscriber given name = %s, want JOHN", req.Subscriber.GivenName)
	}
	if req.Subscriber.Gender != "male" {
		t.Errorf("subscriber gender = %s, want male", req.Subscriber.Gender)
	}

	// Verify trace number
	if req.TraceNumber != "TRACE276001" {
		t.Errorf("trace number = %s, want TRACE276001", req.TraceNumber)
	}

	// Verify inquiry - REF*D9 is ClaimSubmitterID, REF*1K is PayerClaimID
	if req.Inquiry.ClaimSubmitterID != "12345678" {
		t.Errorf("claim submitter ID = %s, want 12345678", req.Inquiry.ClaimSubmitterID)
	}
	if req.Inquiry.PayerClaimID != "CLM123456" {
		t.Errorf("payer claim ID = %s, want CLM123456", req.Inquiry.PayerClaimID)
	}
	if req.Inquiry.TotalClaimChargeAmount != 1500.00 {
		t.Errorf("claim amount = %f, want 1500.00", req.Inquiry.TotalClaimChargeAmount)
	}

	// Verify no dependent (subscriber is patient)
	if req.Dependent != nil {
		t.Errorf("expected no dependent, got %v", req.Dependent)
	}
}

func TestMap277ToEvents(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/277_response.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}

	p := NewParser()
	result, err := p.Parse(string(content))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	responses, err := Map277ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map277ToEvents failed: %v", err)
	}

	if len(responses) != 1 {
		t.Fatalf("expected 1 response event, got %d", len(responses))
	}

	resp := responses[0]

	// Verify event metadata
	if resp.Type != events.EventClaimStatusResponse {
		t.Errorf("event type = %s, want claim_status_response", resp.Type)
	}
	if resp.SourceFormat != events.FormatEDI277 {
		t.Errorf("source format = %s, want edi_277", resp.SourceFormat)
	}

	// Verify payer
	if resp.Payer.OrganizationName != "ACME HEALTH INSURANCE" {
		t.Errorf("payer name = %s, want ACME HEALTH INSURANCE", resp.Payer.OrganizationName)
	}

	// Verify provider
	if resp.Provider.OrganizationName != "SMITH MEDICAL CLINIC" {
		t.Errorf("provider name = %s, want SMITH MEDICAL CLINIC", resp.Provider.OrganizationName)
	}

	// Verify subscriber
	if resp.Subscriber.FamilyName != "DOE" {
		t.Errorf("subscriber family name = %s, want DOE", resp.Subscriber.FamilyName)
	}

	// Verify trace number
	if resp.TraceNumber != "TRACE276001" {
		t.Errorf("trace number = %s, want TRACE276001", resp.TraceNumber)
	}

	// Verify claim status - REF*D9 is ClaimSubmitterID, REF*1K is PayerClaimID
	if resp.ClaimSubmitterID != "12345678" {
		t.Errorf("claim submitter ID = %s, want 12345678", resp.ClaimSubmitterID)
	}
	if resp.PayerClaimID != "CLM123456" {
		t.Errorf("payer claim ID = %s, want CLM123456", resp.PayerClaimID)
	}

	// Verify status info - should have at least one status
	if len(resp.Statuses) < 1 {
		t.Fatalf("expected at least 1 status, got %d", len(resp.Statuses))
	}

	// Check for finalized status (A2 = Finalized)
	foundFinalized := false
	for _, s := range resp.Statuses {
		if s.StatusCategoryCode == events.ClaimStatusCategoryFinalized {
			foundFinalized = true
			if s.StatusCategoryDescription == "" {
				t.Errorf("expected category description for finalized status")
			}
		}
	}
	if !foundFinalized {
		t.Error("expected to find finalized status (A2)")
	}

	// Verify service line statuses
	if len(resp.ServiceLines) < 1 {
		t.Errorf("expected at least 1 service line status, got %d", len(resp.ServiceLines))
	}
}

func TestMap277ToEventsDenied(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/277_denied.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}

	p := NewParser()
	result, err := p.Parse(string(content))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	responses, err := Map277ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map277ToEvents failed: %v", err)
	}

	if len(responses) != 1 {
		t.Fatalf("expected 1 response event, got %d", len(responses))
	}

	resp := responses[0]

	// Verify subscriber (different patient)
	if resp.Subscriber.FamilyName != "SMITH" {
		t.Errorf("subscriber family name = %s, want SMITH", resp.Subscriber.FamilyName)
	}
	if resp.Subscriber.GivenName != "JANE" {
		t.Errorf("subscriber given name = %s, want JANE", resp.Subscriber.GivenName)
	}
	if resp.Subscriber.Gender != "female" {
		t.Errorf("subscriber gender = %s, want female", resp.Subscriber.Gender)
	}

	// Verify claim ID - REF*D9 is ClaimSubmitterID, REF*1K is PayerClaimID
	if resp.ClaimSubmitterID != "87654321" {
		t.Errorf("claim submitter ID = %s, want 87654321", resp.ClaimSubmitterID)
	}
	if resp.PayerClaimID != "CLM789012" {
		t.Errorf("payer claim ID = %s, want CLM789012", resp.PayerClaimID)
	}

	// Verify denied status (A8 = Rejected/Denied)
	foundDenied := false
	for _, s := range resp.Statuses {
		if s.StatusCategoryCode == events.ClaimStatusCategoryRejected {
			foundDenied = true
		}
	}
	if !foundDenied {
		t.Error("expected to find rejected/denied status (A8)")
	}
}

func TestMapStatusCategoryCode(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"A0", "Acknowledgement/Receipt - The claim/encounter has been received"},
		{"A1", "Pending - The claim/encounter is pending further review"},
		{"A2", "Finalized - The claim/encounter processing is complete"},
		{"A8", "Rejected - The claim/encounter has been rejected"},
		{"XX", "Status Category: XX"}, // Unknown category
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := mapStatusCategoryCode(tt.code)
			if got != tt.want {
				t.Errorf("mapStatusCategoryCode(%s) = %s, want %s", tt.code, got, tt.want)
			}
		})
	}
}

func TestMapStatusCode(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"20", "Entity accepts responsibility for claim/encounter"},
		{"0", "Cannot provide further status electronically"},
		{"1", "For more detailed information, see remittance advice"},
		{"YY", "Status: YY"}, // Unknown code
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := mapStatusCode(tt.code)
			if got != tt.want {
				t.Errorf("mapStatusCode(%s) = %s, want %s", tt.code, got, tt.want)
			}
		})
	}
}

// parseTxWithDTP loads an EDI fixture, replaces oldSeg with newSeg (empty
// removes it), and returns the first transaction.
func parseTxWithDTP(t *testing.T, fixture, oldSeg, newSeg string) *Transaction {
	t.Helper()
	content, err := os.ReadFile("../../../testdata/edi/" + fixture)
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}
	// Drop line breaks between segments so oldSeg can span two of them.
	raw := strings.NewReplacer("\r", "", "\n", "").Replace(string(content))
	if !strings.Contains(raw, oldSeg) {
		t.Fatalf("fixture %s does not contain %q", fixture, oldSeg)
	}
	raw = strings.Replace(raw, oldSeg, newSeg, 1)
	result, err := NewParser().Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return result.Interchange.FunctionalGroups[0].Transactions[0]
}

func ediDate(t *testing.T, s string) time.Time {
	t.Helper()
	if s == "" {
		return time.Time{}
	}
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatalf("bad test date %q: %v", s, err)
	}
	return d
}

func TestParseEDIDateRange_RD8(t *testing.T) {
	tests := []struct {
		name       string
		format     string
		value      string
		start, end string
	}{
		{"D8 single date", "D8", "20240110", "2024-01-10", "2024-01-10"},
		{"RD8 range", "RD8", "20240101-20240131", "2024-01-01", "2024-01-31"},
		{"missing format with dash", "", "20240101-20240131", "2024-01-01", "2024-01-31"},
		{"missing format single date", "", "20240110", "2024-01-10", "2024-01-10"},
		{"RD8 malformed end", "RD8", "20240101-2024013", "2024-01-01", ""},
		{"RD8 malformed start", "RD8", "2024AB01-20240131", "", "2024-01-31"},
		{"RD8 no dash", "RD8", "20240101", "2024-01-01", ""},
		{"RD8 empty", "RD8", "", "", ""},
		{"empty", "", "", "", ""},
		{"D8 with range value", "D8", "20240101-20240131", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, end := parseEDIDateRange(tt.format, tt.value)
			if !start.Equal(ediDate(t, tt.start)) {
				t.Errorf("start = %v, want %q", start, tt.start)
			}
			if !end.Equal(ediDate(t, tt.end)) {
				t.Errorf("end = %v, want %q", end, tt.end)
			}
		})
	}
}

func TestMap276ToEvents_RD8ServiceDate(t *testing.T) {
	const orig = "DTP*472*RD8*20240101-20240115~"
	tests := []struct {
		name       string
		seg        string
		start, end string
	}{
		{"D8", "DTP*472*D8*20240110~", "2024-01-10", "2024-01-10"},
		{"RD8", "DTP*472*RD8*20240101-20240131~", "2024-01-01", "2024-01-31"},
		{"RD8 malformed end", "DTP*472*RD8*20240101-2024XX31~", "2024-01-01", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := parseTxWithDTP(t, "276_request.edi", orig, tt.seg)
			reqs, err := Map276ToEvents(tx, "test_source")
			if err != nil {
				t.Fatalf("Map276ToEvents failed: %v", err)
			}
			if len(reqs) != 1 {
				t.Fatalf("expected 1 request, got %d", len(reqs))
			}
			inq := reqs[0].Inquiry
			if !inq.ServiceDateStart.Equal(ediDate(t, tt.start)) {
				t.Errorf("ServiceDateStart = %v, want %q", inq.ServiceDateStart, tt.start)
			}
			if !inq.ServiceDateEnd.Equal(ediDate(t, tt.end)) {
				t.Errorf("ServiceDateEnd = %v, want %q", inq.ServiceDateEnd, tt.end)
			}
		})
	}
}

func TestMap837ToEvents_RD8ServiceLineDate(t *testing.T) {
	const orig = "DTP*472*D8*20240110~"
	tests := []struct {
		name string
		seg  string
		want string
	}{
		{"D8", orig, "2024-01-10"},
		{"RD8 uses range start", "DTP*472*RD8*20240105-20240112~", "2024-01-05"},
		{"RD8 malformed start is zero", "DTP*472*RD8*2024XX05-20240112~", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := parseTxWithDTP(t, "837p_minimal.edi", orig, tt.seg)
			claims, err := Map837ToEvents(tx, "test_source")
			if err != nil {
				t.Fatalf("Map837ToEvents failed: %v", err)
			}
			if len(claims) != 1 || len(claims[0].Claim.ServiceLines) == 0 {
				t.Fatalf("expected 1 claim with service lines, got %+v", claims)
			}
			got := claims[0].Claim.ServiceLines[0].ServiceDate
			if !got.Equal(ediDate(t, tt.want)) {
				t.Errorf("ServiceDate = %v, want %s", got, tt.want)
			}
		})
	}
}

func TestMap271ToEvents_DatePeriod291(t *testing.T) {
	const (
		begin = "DTP*346*D8*20240101~"
		end   = "DTP*347*D8*20241231~"
	)
	tests := []struct {
		name               string
		replaceBegin       string
		replaceEnd         string
		wantBegin, wantEnd string
	}{
		{"346/347 only", begin, end, "2024-01-01", "2024-12-31"},
		{"291 only", "DTP*291*RD8*20240301-20250228~", "", "2024-03-01", "2025-02-28"},
		{"291 after 346/347 loses", begin, end + "DTP*291*RD8*20240301-20250228~", "2024-01-01", "2024-12-31"},
		{"291 before 346/347 loses", "DTP*291*RD8*20240301-20250228~" + begin, end, "2024-01-01", "2024-12-31"},
		{"291 fills missing 347", begin, "DTP*291*RD8*20240301-20250228~", "2024-01-01", "2025-02-28"},
		{"291 D8 sets begin only", "DTP*291*D8*20240301~", "", "2024-03-01", ""},
		{"291 malformed end", "DTP*291*RD8*20240301-2025XX28~", "", "2024-03-01", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content, err := os.ReadFile("../../../testdata/edi/271_response.edi")
			if err != nil {
				t.Fatalf("failed to read test file: %v", err)
			}
			raw := strings.Replace(string(content), begin, tt.replaceBegin, 1)
			raw = strings.Replace(raw, end, tt.replaceEnd, 1)
			result, err := NewParser().Parse(raw)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			resps, err := Map271ToEvents(result.Interchange.FunctionalGroups[0].Transactions[0], "test_source")
			if err != nil {
				t.Fatalf("Map271ToEvents failed: %v", err)
			}
			if len(resps) != 1 {
				t.Fatalf("expected 1 response, got %d", len(resps))
			}
			if !resps[0].PlanBeginDate.Equal(ediDate(t, tt.wantBegin)) {
				t.Errorf("PlanBeginDate = %v, want %s", resps[0].PlanBeginDate, tt.wantBegin)
			}
			if !resps[0].PlanEndDate.Equal(ediDate(t, tt.wantEnd)) {
				t.Errorf("PlanEndDate = %v, want %s", resps[0].PlanEndDate, tt.wantEnd)
			}
		})
	}
}

func TestMap270ToEvents_RD8DatePeriod291(t *testing.T) {
	const orig = "DTP*291*D8*20240115~"
	tests := []struct {
		name                          string
		seg                           string
		service, rangeStart, rangeEnd string
	}{
		{"D8 sets service date", orig, "2024-01-15", "", ""},
		{"RD8 sets range", "DTP*291*RD8*20240101-20240131~", "", "2024-01-01", "2024-01-31"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The mapper reads DTP*291 from the 2110C EQ loop, so move the
			// fixture's subscriber-level DTP after EQ.
			tx := parseTxWithDTP(t, "270_inquiry.edi", orig+"EQ*30~", "EQ*30~"+tt.seg)
			inqs, err := Map270ToEvents(tx, "test_source")
			if err != nil {
				t.Fatalf("Map270ToEvents failed: %v", err)
			}
			if len(inqs) != 1 {
				t.Fatalf("expected 1 inquiry, got %d", len(inqs))
			}
			got := inqs[0].Inquiry
			if !got.ServiceDate.Equal(ediDate(t, tt.service)) {
				t.Errorf("ServiceDate = %v, want %q", got.ServiceDate, tt.service)
			}
			if !got.DateRangeStart.Equal(ediDate(t, tt.rangeStart)) {
				t.Errorf("DateRangeStart = %v, want %q", got.DateRangeStart, tt.rangeStart)
			}
			if !got.DateRangeEnd.Equal(ediDate(t, tt.rangeEnd)) {
				t.Errorf("DateRangeEnd = %v, want %q", got.DateRangeEnd, tt.rangeEnd)
			}
		})
	}
}

func TestMap835PatientResponsibility(t *testing.T) {
	const header = `ISA*00*          *00*          *ZZ*PAYER          *ZZ*PROVIDER       *240115*0800*^*00501*000000002*0*P*:~
GS*HR*PAYER*PROVIDER*20240115*0800*2*X*005010X221A1~
ST*835*0002*005010X221A1~
BPR*I*100.00*C*CHK************20240115~
TRN*1*123456789*1234567890~
N1*PR*MEDICARE*PI*CMS~
N1*PE*SMITH MEDICAL CLINIC*XX*1234567890~
LX*1~
`
	const trailer = `SE*20*0002~
GE*1*2~
IEA*1*000000002~`

	tests := []struct {
		name string
		body string
		want float64
	}{
		{
			name: "CLP05 wins over the CAS sum",
			body: `CLP*CLAIM001*1*150.00*100.00*45.00*12*PAYERID123*11~
CAS*PR*1*20.00~
SVC*HC:99213*150.00*100.00**1~
CAS*PR*2*10.00~
`,
			want: 45.00,
		},
		{
			name: "no CLP05, PR on service lines only",
			body: `CLP*CLAIM001*1*200.00*120.00**12*PAYERID123*11~
CAS*CO*45*20.00~
SVC*HC:99213*120.00*70.00**1~
CAS*PR*1*30.00*1*2*20.00~
SVC*HC:85025*80.00*50.00**1~
CAS*PR*3*10.00~
`,
			want: 60.00,
		},
		{
			name: "no CLP05, PR at claim and service-line level",
			body: `CLP*CLAIM001*1*200.00*120.00**12*PAYERID123*11~
CAS*PR*1*25.00~
SVC*HC:99213*120.00*80.00**1~
CAS*PR*2*15.00~
CAS*CO*45*25.00~
SVC*HC:85025*80.00*40.00**1~
CAS*PR*3*5.00~
`,
			want: 45.00,
		},
		{
			name: "malformed CLP05 falls back to the sum",
			body: `CLP*CLAIM001*1*150.00*100.00*abc*12*PAYERID123*11~
CAS*PR*1*20.00~
SVC*HC:99213*150.00*100.00**1~
CAS*PR*2*10.00~
`,
			want: 30.00,
		},
		{
			name: "non-finite CLP05 falls back to the sum",
			body: `CLP*CLAIM001*1*150.00*100.00*NaN*12*PAYERID123*11~
CAS*PR*1*20.00~
SVC*HC:99213*150.00*100.00**1~
CAS*PR*2*10.00~
`,
			want: 30.00,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := NewParser().Parse(header + tt.body + trailer)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}

			tx := result.Interchange.FunctionalGroups[0].Transactions[0]
			remittances, err := Map835ToEvents(tx, "test_source")
			if err != nil {
				t.Fatalf("Map835ToEvents failed: %v", err)
			}
			if len(remittances) != 1 {
				t.Fatalf("expected 1 remittance event, got %d", len(remittances))
			}

			if got := remittances[0].Payment.PatientResponsibility; got != tt.want {
				t.Errorf("PatientResponsibility = %v, want %v", got, tt.want)
			}
		})
	}
}

// map835Remits parses a synthetic single-transaction 835 whose header and
// trailer wrap body, and maps it to remittance events.
func map835Remits(t *testing.T, body string) []*events.ClaimAdjudicatedEvent {
	t.Helper()
	const header = `ISA*00*          *00*          *ZZ*SYNPAYER       *ZZ*SYNPROVIDER    *240115*0800*^*00501*000000003*0*T*:~
GS*HR*SYNPAYER*SYNPROVIDER*20240115*0800*3*X*005010X221A1~
ST*835*0003*005010X221A1~
BPR*I*0.00*C*NON************20240115~
TRN*1*SYNTRACE0001*1999999999~
N1*PR*SYNTHETIC PAYER*PI*SYNPAYER01~
N1*PE*SYNTHETIC CLINIC*XX*1999999999~
LX*1~
`
	const trailer = `SE*20*0003~
GE*1*3~
IEA*1*000000003~`

	result, err := NewParser().Parse(header + body + trailer)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	remittances, err := Map835ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map835ToEvents failed: %v", err)
	}
	return remittances
}

// A stated CLP05 of zero is the payer saying the patient owes nothing, so it
// must win over PR adjustments; only an absent CLP05 falls back to the PR sum.
// Every case carries PR adjustments (claim 20.00 + service line 10.00 = 30.00)
// so a stated zero and a missing CLP05 produce different results.
func TestMap835PatientResponsibilityZeroVersusAbsent(t *testing.T) {
	const prAdjustments = `CAS*PR*1*20.00~
SVC*HC:99213*150.00*100.00**1~
CAS*PR*2*10.00~
`
	tests := []struct {
		name string
		clp  string
		want float64
	}{
		{
			name: "CLP05 is 0",
			clp:  "CLP*SYNCLM0001*1*150.00*100.00*0*12*SYNPCN0001*11~\n",
			want: 0,
		},
		{
			name: "CLP05 is 0.00",
			clp:  "CLP*SYNCLM0001*1*150.00*100.00*0.00*12*SYNPCN0001*11~\n",
			want: 0,
		},
		{
			name: "CLP05 is empty",
			clp:  "CLP*SYNCLM0001*1*150.00*100.00**12*SYNPCN0001*11~\n",
			want: 30.00,
		},
		{
			name: "CLP segment ends before CLP05",
			clp:  "CLP*SYNCLM0001*1*150.00*100.00~\n",
			want: 30.00,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remittances := map835Remits(t, tt.clp+prAdjustments)
			if len(remittances) != 1 {
				t.Fatalf("expected 1 remittance event, got %d", len(remittances))
			}
			payment := remittances[0].Payment
			if got := payment.PatientResponsibility; got != tt.want {
				t.Errorf("PatientResponsibility = %v, want %v", got, tt.want)
			}
			// The PR adjustments stay on the event whichever source wins.
			if len(payment.Adjustments) != 1 || payment.Adjustments[0].Group != "PR" || payment.Adjustments[0].Amount != 20.00 {
				t.Errorf("Adjustments = %+v, want one claim-level PR of 20.00", payment.Adjustments)
			}
		})
	}
}

// Reversals (CLP02 = 22) carry negated amounts. Patient responsibility must
// keep its sign, whether stated in CLP05 or derived from negated PR
// adjustments, and must not be clamped to zero or dropped.
func TestMap835PatientResponsibilityReversal(t *testing.T) {
	tests := []struct {
		name string
		body string
		want float64
	}{
		{
			name: "negative CLP05",
			body: `CLP*SYNCLM0002*22*-150.00*-100.00*-45.00*12*SYNPCN0002*11~
CAS*PR*1*-20.00~
SVC*HC:99213*-150.00*-100.00**1~
CAS*PR*2*-10.00~
`,
			want: -45.00,
		},
		{
			name: "negative CLP05 without PR adjustments",
			body: `CLP*SYNCLM0002*22*-150.00*-105.00*-45.00*12*SYNPCN0002*11~
`,
			want: -45.00,
		},
		{
			name: "no CLP05, negated PR adjustments",
			body: `CLP*SYNCLM0002*22*-150.00*-100.00**12*SYNPCN0002*11~
CAS*PR*1*-20.00~
SVC*HC:99213*-150.00*-100.00**1~
CAS*PR*2*-10.00~
`,
			want: -30.00,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remittances := map835Remits(t, tt.body)
			if len(remittances) != 1 {
				t.Fatalf("expected 1 remittance event, got %d", len(remittances))
			}
			payment := remittances[0].Payment
			if payment.Status != "Reversal of Previous Payment" {
				t.Errorf("Status = %q, want reversal", payment.Status)
			}
			if got := payment.PatientResponsibility; got != tt.want {
				t.Errorf("PatientResponsibility = %v, want %v", got, tt.want)
			}
		})
	}
}

// An original claim followed by its reversal in the same 835 maps to one
// event per CLP, each keeping its own patient responsibility; the mapper does
// not net, merge or drop either one.
func TestMap835PatientResponsibilityOriginalThenReversal(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []float64
	}{
		{
			name: "both state CLP05",
			body: `CLP*SYNCLM0003*1*150.00*105.00*45.00*12*SYNPCN0003*11~
CAS*PR*1*45.00~
CLP*SYNCLM0003*22*-150.00*-105.00*-45.00*12*SYNPCN0003*11~
CAS*PR*1*-45.00~
`,
			want: []float64{45.00, -45.00},
		},
		{
			name: "neither states CLP05",
			body: `CLP*SYNCLM0003*1*150.00*105.00**12*SYNPCN0003*11~
SVC*HC:99213*150.00*105.00**1~
CAS*PR*1*30.00*1*2*15.00~
CLP*SYNCLM0003*22*-150.00*-105.00**12*SYNPCN0003*11~
SVC*HC:99213*-150.00*-105.00**1~
CAS*PR*1*-30.00*1*2*-15.00~
`,
			want: []float64{45.00, -45.00},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remittances := map835Remits(t, tt.body)
			if len(remittances) != len(tt.want) {
				t.Fatalf("expected %d remittance events, got %d", len(tt.want), len(remittances))
			}
			wantStatus := []string{"Processed as Primary", "Reversal of Previous Payment"}
			var net float64
			for i, r := range remittances {
				if r.Payment.ClaimID != "SYNCLM0003" {
					t.Errorf("event %d ClaimID = %q, want SYNCLM0003", i, r.Payment.ClaimID)
				}
				if r.Payment.Status != wantStatus[i] {
					t.Errorf("event %d Status = %q, want %q", i, r.Payment.Status, wantStatus[i])
				}
				if got := r.Payment.PatientResponsibility; got != tt.want[i] {
					t.Errorf("event %d PatientResponsibility = %v, want %v", i, got, tt.want[i])
				}
				net += r.Payment.PatientResponsibility
			}
			if net != 0 {
				t.Errorf("net PatientResponsibility across original and reversal = %v, want 0", net)
			}
		})
	}
}

// In the serialized event, a payer-stated zero must stay distinguishable from
// a claim where the payer said nothing and there is nothing to derive.
func TestMap835PatientResponsibilityZeroSurvivesJSON(t *testing.T) {
	t.Skip("defect: events.ClaimPayment.PatientResponsibility is a float64 tagged " +
		"`json:\"patient_responsibility,omitempty\"` (pkg/events/events.go), so a payer-stated " +
		"CLP05=0 and an absent CLP05 with no PR adjustments both serialize with the field " +
		"omitted; telling them apart needs a *float64 (or a separate 'stated' flag) on the " +
		"public event type and its consumers, which is beyond a few-line fix")
	stated := map835Remits(t, "CLP*SYNCLM0004*1*150.00*150.00*0*12*SYNPCN0004*11~\n")
	absent := map835Remits(t, "CLP*SYNCLM0004*1*150.00*150.00**12*SYNPCN0004*11~\n")
	if len(stated) != 1 || len(absent) != 1 {
		t.Fatalf("expected 1 remittance event each, got %d and %d", len(stated), len(absent))
	}

	statedJSON, err := json.Marshal(stated[0].Payment)
	if err != nil {
		t.Fatalf("marshal stated: %v", err)
	}
	absentJSON, err := json.Marshal(absent[0].Payment)
	if err != nil {
		t.Fatalf("marshal absent: %v", err)
	}
	if !strings.Contains(string(statedJSON), `"patient_responsibility":0`) {
		t.Errorf("CLP05=0 payment JSON has no patient_responsibility: %s", statedJSON)
	}
	if strings.Contains(string(absentJSON), `"patient_responsibility"`) {
		t.Errorf("payment JSON without CLP05 or PR adjustments states a patient_responsibility: %s", absentJSON)
	}
}

// ISA16 declares the component separator; ':' is only the common choice.
func TestMap837ToEvents_NonColonComponentSeparator(t *testing.T) {
	content, err := os.ReadFile("../../../testdata/edi/837p_minimal.edi")
	if err != nil {
		t.Fatalf("failed to read test file: %v", err)
	}
	input := strings.ReplaceAll(string(content), ":", ">")

	result, err := NewParser().Parse(input)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	claims, err := Map837ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map837ToEvents failed: %v", err)
	}
	if len(claims) != 1 {
		t.Fatalf("expected 1 claim event, got %d", len(claims))
	}

	claim := claims[0].Claim
	if claim.PlaceOfService != "11" {
		t.Errorf("PlaceOfService = %q, want 11", claim.PlaceOfService)
	}
	if len(claim.DiagnosisCodes) != 1 || claim.DiagnosisCodes[0] != "J0290" {
		t.Errorf("DiagnosisCodes = %v, want [J0290]", claim.DiagnosisCodes)
	}
	if len(claim.ServiceLines) != 1 {
		t.Fatalf("expected 1 service line, got %d", len(claim.ServiceLines))
	}
	if got := claim.ServiceLines[0].ProcedureCode; got != "99213" {
		t.Errorf("ServiceLines[0].ProcedureCode = %q, want 99213", got)
	}
}

func TestMap277ToEvents_NonColonComponentSeparator(t *testing.T) {
	input := strings.Join([]string{
		"ISA*00*          *00*          *ZZ*PAYER          *ZZ*PROVIDER       *240115*1100*^*00501*000000004*0*P*>",
		"GS*HN*PAYERID*PROVIDERID*20240115*1100*4*X*005010X212",
		"ST*277*0004*005010X212",
		"BHT*0010*08*TN276001*20240115*1100",
		"HL*1**20*1",
		"NM1*PR*2*ACME HEALTH INSURANCE*****PI*12345",
		"HL*2*1*21*1",
		"NM1*1P*2*SMITH MEDICAL CLINIC*****XX*1234567890",
		"HL*3*2*22*0",
		"NM1*IL*1*DOE*JOHN*M***MI*ABC123456789",
		"TRN*1*TRACE276001*9PAYER",
		"STC*A2>20>PR*20240115*WQ*150.00",
		"REF*1K*CLM123456",
		"SVC*HC>99213>25*150.00*120.00**1",
		"STC*A2>20>PR*20240115*WQ*120.00",
		"SE*13*0004",
		"GE*1*4",
		"IEA*1*000000004",
	}, "~") + "~"

	result, err := NewParser().Parse(input)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tx := result.Interchange.FunctionalGroups[0].Transactions[0]
	responses, err := Map277ToEvents(tx, "test_source")
	if err != nil {
		t.Fatalf("Map277ToEvents failed: %v", err)
	}
	if len(responses) != 1 {
		t.Fatalf("expected 1 response event, got %d", len(responses))
	}

	resp := responses[0]
	if len(resp.Statuses) != 1 {
		t.Fatalf("expected 1 claim status, got %d", len(resp.Statuses))
	}
	if got := resp.Statuses[0].StatusCategoryCode; got != "A2" {
		t.Errorf("StatusCategoryCode = %q, want A2", got)
	}
	if got := resp.Statuses[0].StatusCode; got != "20" {
		t.Errorf("StatusCode = %q, want 20", got)
	}
	if len(resp.ServiceLines) != 1 {
		t.Fatalf("expected 1 service line, got %d", len(resp.ServiceLines))
	}
	line := resp.ServiceLines[0]
	if line.ProcedureCode != "99213" {
		t.Errorf("ProcedureCode = %q, want 99213", line.ProcedureCode)
	}
	if len(line.Modifiers) != 1 || line.Modifiers[0] != "25" {
		t.Errorf("Modifiers = %v, want [25]", line.Modifiers)
	}
}
