import { beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import type { SourceProfile, UpdateProfileInput } from '$lib/gen/graphql';
import { toSourceProfileYAML } from './yaml';
import { profileStore, selectedProfile } from './profileStore';
import { getProfile, updateProfile } from './profileApi';
import { projectExecutableProfile } from '$lib/features/integration-session/api';

vi.mock('./profileApi', () => ({
  listProfiles: vi.fn(async () => []),
  getProfile: vi.fn(),
  createProfile: vi.fn(),
  updateProfile: vi.fn(),
  deleteProfile: vi.fn(),
  duplicateProfile: vi.fn()
}));
vi.mock('$lib/graphql/client', () => ({ graphqlFetch: vi.fn() }));
vi.mock('$lib/graphql/subscriptions', () => ({ subscribe: vi.fn() }));

const mockGetProfile = getProfile as unknown as ReturnType<typeof vi.fn>;
const mockUpdateProfile = updateProfile as unknown as ReturnType<typeof vi.fn>;

// A profile edited as YAML to carry hl7v2.tolerance.ignored_segments; the
// order is deliberately not sorted.
function adtProfile(ignoredSegments: string[] = ['NK1', 'IN1', 'GT1']): SourceProfile {
  return {
    __typename: 'SourceProfile',
    id: 'adt',
    name: 'ADT',
    version: '1.0.3',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
    createdBy: null,
    isActive: true,
    hl7v2: {
      defaultVersion: '2.5.1',
      timezone: 'UTC',
      tolerance: {
        missingSegments: ['PV1'],
        nteAnywhere: false,
        extraComponents: false,
        unknownSegments: false,
        nonStandardDelimiters: false,
        ignoredSegments
      },
      eventClassifications: []
    },
    identifiers: null,
    terminology: null
  } as SourceProfile;
}

describe('hl7v2.tolerance.ignored_segments round trip', () => {
  beforeEach(() => {
    profileStore.reset();
    mockGetProfile.mockReset();
    mockUpdateProfile.mockReset();
  });

  it('renders the list in the YAML view, in order, after non_standard_delimiters', () => {
    const yaml = toSourceProfileYAML(adtProfile());
    expect(yaml).toContain(
      '      non_standard_delimiters: false\n      ignored_segments: [NK1, IN1, GT1]\n'
    );
  });

  it('omits ignored_segments from the YAML view when the list is empty', () => {
    expect(toSourceProfileYAML(adtProfile([]))).not.toContain('ignored_segments');
  });

  it('projects the list into the executable session profile', () => {
    const projected = projectExecutableProfile(adtProfile()) as {
      hl7v2: { tolerance: Record<string, unknown> };
    };
    expect(projected.hl7v2.tolerance.ignored_segments).toEqual(['NK1', 'IN1', 'GT1']);
  });

  it('keeps the list through a form edit of another tolerance field and save', async () => {
    mockGetProfile.mockResolvedValue(adtProfile());
    mockUpdateProfile.mockImplementation(async (_id: string, input: UpdateProfileInput) => ({
      ...adtProfile(input.hl7v2?.tolerance?.ignoredSegments ?? []),
      version: '1.0.4'
    }));
    await profileStore.selectProfile('adt');

    // A change that does not name the list (null, as an older caller or a
    // partial fix leaves it): the merge must keep the stored list.
    profileStore.updateLocal({
      hl7v2: {
        defaultVersion: '2.5.1',
        timezone: 'UTC',
        tolerance: {
          missingSegments: ['PV1'],
          nteAnywhere: true,
          extraComponents: false,
          unknownSegments: false,
          nonStandardDelimiters: false,
          ignoredSegments: null
        },
        eventClassifications: []
      }
    });
    expect(get(selectedProfile)?.hl7v2?.tolerance?.nteAnywhere).toBe(true);
    expect(get(selectedProfile)?.hl7v2?.tolerance?.ignoredSegments).toEqual(['NK1', 'IN1', 'GT1']);

    expect(await profileStore.saveProfile('allow NTE anywhere')).toBe(true);
    const input = mockUpdateProfile.mock.calls[0]![1] as UpdateProfileInput;
    expect(input.hl7v2?.tolerance?.nteAnywhere).toBe(true);
    expect(input.hl7v2?.tolerance?.ignoredSegments).toEqual(['NK1', 'IN1', 'GT1']);
  });
});
