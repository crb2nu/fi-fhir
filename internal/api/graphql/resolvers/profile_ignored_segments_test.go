package resolvers

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/api/graphql/model"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/api/graphql/store"
)

// fakeProfileStore keeps profiles in memory. Methods the profile
// mutations do not call fall through to the nil embedded interface.
type fakeProfileStore struct {
	store.ProfileStore
	profiles map[string]*store.Profile
}

func (f *fakeProfileStore) GetProfile(_ context.Context, id string) (*store.Profile, error) {
	p, ok := f.profiles[id]
	if !ok {
		return nil, nil
	}
	clone := *p
	clone.Config = append(json.RawMessage(nil), p.Config...)
	return &clone, nil
}

func (f *fakeProfileStore) UpdateProfile(_ context.Context, profile *store.Profile) error {
	clone := *profile
	clone.Config = append(json.RawMessage(nil), profile.Config...)
	f.profiles[profile.ID] = &clone
	return nil
}

func newIgnoredSegmentsResolver(t *testing.T, config string) (*mutationResolver, *queryResolver) {
	t.Helper()
	fake := &fakeProfileStore{profiles: map[string]*store.Profile{
		"adt": {ID: "adt", Name: "ADT", Version: "1.0.0", Config: json.RawMessage(config), IsActive: true},
	}}
	root := &Resolver{ProfileStore: fake}
	return &mutationResolver{root}, &queryResolver{root}
}

func toleranceUpdate(ignored []string) model.UpdateProfileInput {
	nte := true
	return model.UpdateProfileInput{
		ChangeSummary: "toggle nte_anywhere",
		Hl7v2: &model.HL7v2ConfigInput{
			Tolerance: &model.ToleranceConfigInput{
				MissingSegments: []string{"PV1"},
				NteAnywhere:     &nte,
				IgnoredSegments: ignored,
			},
		},
	}
}

func readIgnoredSegments(t *testing.T, q *queryResolver) []string {
	t.Helper()
	profile, err := q.Profile(context.Background(), "adt")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if profile == nil || profile.Hl7v2 == nil || profile.Hl7v2.Tolerance == nil {
		t.Fatalf("profile has no hl7v2.tolerance: %+v", profile)
	}
	return profile.Hl7v2.Tolerance.IgnoredSegments
}

func TestProfileIgnoredSegmentsReadBackInStoredOrder(t *testing.T) {
	_, q := newIgnoredSegmentsResolver(t, `{"hl7v2":{"tolerance":{"ignored_segments":["NK1","IN1","GT1"]}}}`)
	if got, want := readIgnoredSegments(t, q), []string{"NK1", "IN1", "GT1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ignoredSegments = %v, want %v", got, want)
	}
}

func TestProfileIgnoredSegmentsIsEmptyNotNullWhenAbsent(t *testing.T) {
	_, q := newIgnoredSegmentsResolver(t, `{"hl7v2":{"tolerance":{"nte_anywhere":true}}}`)
	got := readIgnoredSegments(t, q)
	if got == nil || len(got) != 0 {
		t.Fatalf("ignoredSegments = %#v, want a non-nil empty list", got)
	}
}

func TestUpdateProfileSavesIgnoredSegments(t *testing.T) {
	m, q := newIgnoredSegmentsResolver(t, `{}`)
	if _, err := m.UpdateProfile(context.Background(), "adt", toleranceUpdate([]string{"NK1", "IN1"})); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if got, want := readIgnoredSegments(t, q), []string{"NK1", "IN1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ignoredSegments after save = %v, want %v", got, want)
	}
}

func TestUpdateProfileOmittingIgnoredSegmentsKeepsStoredList(t *testing.T) {
	m, q := newIgnoredSegmentsResolver(t, `{"hl7v2":{"tolerance":{"ignored_segments":["NK1","IN1"]}}}`)
	updated, err := m.UpdateProfile(context.Background(), "adt", toleranceUpdate(nil))
	if err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if !updated.Hl7v2.Tolerance.NteAnywhere {
		t.Fatalf("the unrelated field was not applied: %+v", updated.Hl7v2.Tolerance)
	}
	if got, want := readIgnoredSegments(t, q), []string{"NK1", "IN1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ignoredSegments after an update that omits it = %v, want %v", got, want)
	}
}

func TestUpdateProfileExplicitEmptyIgnoredSegmentsClearsStoredList(t *testing.T) {
	m, q := newIgnoredSegmentsResolver(t, `{"hl7v2":{"tolerance":{"ignored_segments":["NK1"]}}}`)
	if _, err := m.UpdateProfile(context.Background(), "adt", toleranceUpdate([]string{})); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if got := readIgnoredSegments(t, q); len(got) != 0 {
		t.Fatalf("ignoredSegments after an explicit empty list = %v, want empty", got)
	}
}
