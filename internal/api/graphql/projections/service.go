// Package projections provides a service layer for accessing event sourcing projections.
package projections

import (
	"context"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/api/graphql/model"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/eventsourcing"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/eventsourcing/projections"
)

// Service provides access to the projection read models the GraphQL API
// serves (currently active encounters).
// It wraps the underlying projections and provides GraphQL-friendly query methods.
type Service struct {
	encounters *projections.ActiveEncountersProjection
	runner     *eventsourcing.ProjectionRunner
}

// NewService creates a new projection service with the given event store.
// If store is nil, projections will work in standalone mode (manual Handle calls).
func NewService(store eventsourcing.EventStore) *Service {
	encounters := projections.NewActiveEncountersProjection()

	s := &Service{
		encounters: encounters,
	}

	// If a store is provided, set up a projection runner
	if store != nil {
		checkpointStore := eventsourcing.NewMemoryCheckpointStore()
		config := eventsourcing.ProjectionRunnerConfig{
			BatchSize:    100,
			PollInterval: time.Second,
		}
		runner := eventsourcing.NewProjectionRunner(store, checkpointStore, config)
		runner.RegisterProjection(encounters)
		s.runner = runner
	}

	return s
}

// Start begins running projections in the background.
// This should be called after creating the service if using an event store.
func (s *Service) Start(ctx context.Context) error {
	if s.runner == nil {
		return nil // No runner configured
	}
	go func() {
		_ = s.runner.Run(ctx) // Error is ctx.Canceled when context is done
	}()
	return nil
}

// HandleEvent manually processes an event through all projections.
// Use this for testing or when not using the projection runner.
func (s *Service) HandleEvent(ctx context.Context, event eventsourcing.StoredEvent) error {
	return s.encounters.Handle(ctx, event)
}

// =============================================================================
// Active Encounters Queries
// =============================================================================

// GetActiveEncounters returns all active encounters with optional filters.
func (s *Service) GetActiveEncounters(location, unit, class *string) ([]model.ActiveEncounter, error) {
	var encounters []projections.ActiveEncounter

	// Apply filters
	if location != nil && *location != "" {
		encounters = s.encounters.GetEncountersByLocation(*location)
	} else if class != nil && *class != "" {
		encounters = s.encounters.GetEncountersByClass(*class)
	} else {
		encounters = s.encounters.GetAllEncounters()
	}

	// Filter by unit if specified
	if unit != nil && *unit != "" {
		filtered := make([]projections.ActiveEncounter, 0)
		for _, enc := range encounters {
			if enc.Unit == *unit {
				filtered = append(filtered, enc)
			}
		}
		encounters = filtered
	}

	// Convert to GraphQL model
	result := make([]model.ActiveEncounter, len(encounters))
	for i, enc := range encounters {
		result[i] = s.convertActiveEncounter(enc)
	}

	return result, nil
}

// GetActiveEncounter returns a specific active encounter by ID.
func (s *Service) GetActiveEncounter(id string) (*model.ActiveEncounter, error) {
	enc, ok := s.encounters.GetEncounter(id)
	if !ok {
		return nil, nil
	}

	result := s.convertActiveEncounter(*enc)
	return &result, nil
}

// GetActiveEncounterByPatient returns the active encounter for a patient.
func (s *Service) GetActiveEncounterByPatient(mrn string) (*model.ActiveEncounter, error) {
	enc, ok := s.encounters.GetEncounterByPatient(mrn)
	if !ok {
		return nil, nil
	}

	result := s.convertActiveEncounter(*enc)
	return &result, nil
}

func (s *Service) convertActiveEncounter(enc projections.ActiveEncounter) model.ActiveEncounter {
	result := model.ActiveEncounter{
		ID:          enc.ID,
		PatientMRN:  enc.PatientMRN,
		Class:       enc.Class,
		AdmitTime:   enc.AdmitTime,
		LastUpdated: enc.LastUpdated,
	}

	if enc.PatientName != "" {
		result.PatientName = &enc.PatientName
	}
	if enc.Location != "" {
		result.Location = &enc.Location
	}
	if enc.Unit != "" {
		result.Unit = &enc.Unit
	}
	if enc.Room != "" {
		result.Room = &enc.Room
	}
	if enc.Bed != "" {
		result.Bed = &enc.Bed
	}
	if enc.Provider != "" {
		result.Provider = &enc.Provider
	}

	return result
}

// =============================================================================
// Projection Status Queries
// =============================================================================

// GetProjectionStatus returns the status of the projections this service runs.
func (s *Service) GetProjectionStatus() ([]model.ProjectionStatus, error) {
	// Since we're using in-memory projections, we report basic status
	// A more sophisticated implementation would track checkpoint positions

	statuses := []model.ProjectionStatus{
		{
			Name:         s.encounters.Name(),
			Checkpoint:   0, // Would come from checkpoint store in production
			LastPosition: 0,
			Behind:       0,
			Status:       "running",
		},
	}

	return statuses, nil
}
