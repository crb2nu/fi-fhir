import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { resetAccessCapabilities, setAccessStatus } from '$lib/graphql/accessCapabilities';
import { isDirty, resetIDEState } from '$lib/ui/ide/ideStore';
import type { ConnectionChoice, DefinitionDetail, RegistryArtifact } from './definitionsApi';

const navigation = vi.hoisted(() => ({
  callback: null as ((navigation: { to: { url: URL } }) => void) | null,
  goto: vi.fn()
}));
vi.mock('$app/navigation', () => ({
  afterNavigate: (callback: typeof navigation.callback) => { navigation.callback = callback; },
  goto: navigation.goto
}));

function navigate(path: string): void {
  window.history.pushState(null, '', path);
  navigation.callback?.({ to: { url: new URL(window.location.href) } });
}

// Every GraphQL boundary the Connections page touches is mocked.
const connections = vi.hoisted(() => ({
  fetchConnections: vi.fn(),
  fetchConnection: vi.fn(),
  fetchConnectionRevisions: vi.fn(),
  fetchConnectionRevision: vi.fn(),
  fetchEngineRuntime: vi.fn(),
  createConnection: vi.fn(),
  updateConnection: vi.fn(),
  archiveConnection: vi.fn(),
  compileConnection: vi.fn(),
  validateConnectionSpec: vi.fn()
}));
vi.mock('./connectionsApi', () => connections);
const definitions = vi.hoisted(() => ({
  MAX_AGE_PROPERTY: 'FI_FHIR_LIFECYCLE_VALIDATION_MAX_AGE',
  fetchDefinitions: vi.fn(),
  fetchDefinition: vi.fn(),
  fetchRegistryArtifacts: vi.fn(),
  fetchConnectionChoices: vi.fn(),
  fetchDefaultMaxAge: vi.fn(),
  checkDraft: vi.fn(),
  createDraft: vi.fn(),
  validateDefinition: vi.fn(),
  approveDefinition: vi.fn(),
  publishDefinition: vi.fn()
}));
vi.mock('./definitionsApi', () => definitions);
const operator = vi.hoisted(() => ({ fetchDeploymentEvents: vi.fn() }));
vi.mock('$lib/features/operator/operatorApi', () => operator);

const { default: ConnectionsPage } = await import('./ConnectionsPage.svelte');

Element.prototype.scrollIntoView ??= function scrollIntoView() {};

const DIGEST = 'sha256:' + 'cd'.repeat(32);

function status(capabilities: Record<string, unknown> = {}, missingRoles: Record<string, string[]> = {}) {
  return {
    authenticated: true,
    authVia: 'network',
    principal: 'e2e-ide-operator',
    roles: ['integration.operator', 'integration.deployment.operator'],
    capabilities: {
      operatorRead: true,
      operatorDelivery: true,
      operatorDeployment: true,
      clinicalRead: true,
      integrationSessions: true,
      streaming: true,
      subscriptions: [],
      llm: { configured: false },
      connectionsRead: true,
      connectionsWrite: true,
      controlPlane: true,
      connectionCatalog: true,
      definitionAuthoring: true,
      ...capabilities
    },
    missingRoles
  };
}

const source: ConnectionChoice = {
  id: 'adt-mllp',
  kind: 'MLLP',
  name: 'ADT east',
  secretBindings: [],
  latestRevision: {
    artifactId: 'adt-mllp',
    revisionId: '1',
    digest: DIGEST,
    sourceId: 'adt-east',
    destinationClass: null,
    secretBindingNames: []
  }
};
const destination: ConnectionChoice = {
  id: 'fhir-primary',
  kind: 'FHIR',
  name: 'Hospital FHIR',
  secretBindings: [{ name: 'fhir-token', provider: 'env', key: 'FI_FHIR_CONNECTION_SECRET_TOKEN', version: null }],
  latestRevision: {
    artifactId: 'fhir-primary',
    revisionId: '2',
    digest: DIGEST,
    sourceId: null,
    destinationClass: 'sandbox',
    secretBindingNames: ['fhir-token']
  }
};
const artifact: RegistryArtifact = {
  integrationId: 'adt-east',
  profile: { artifactId: 'profile-adt', revisionId: '1', digest: DIGEST },
  workflow: { artifactId: 'workflow-adt', revisionId: 'workflow-version-1', digest: DIGEST },
  sourceId: 'adt-east',
  format: 'hl7v2'
};

function detail(state: string, version: number, overrides: Partial<DefinitionDetail> = {}): DefinitionDetail {
  return {
    definition: {
      definitionId: 'adt-east-mllp',
      revisionId: 'v1',
      digest: DIGEST,
      parentRevisionId: null,
      state,
      version,
      health: 'unknown',
      releaseId: null,
      validationPassed: state !== 'draft',
      validationCheckedAt: state === 'draft' ? null : new Date().toISOString(),
      validationExpiresAt: state === 'draft' ? null : new Date(Date.now() + 300_000).toISOString(),
      source: { artifactId: 'adt-mllp', revisionId: '1', digest: DIGEST, sourceId: 'adt-east' },
      profile: artifact.profile,
      workflow: artifact.workflow,
      destinations: [{ artifactId: 'fhir-primary', revisionId: '2', digest: DIGEST, class: 'sandbox' }],
      secretBindings: [{ name: 'fhir-token', provider: 'env', key: 'FI_FHIR_CONNECTION_SECRET_TOKEN', version: null }],
      policy: {
        classification: 'phi',
        rawRetention: {
          mode: 'ephemeral',
          ttlSeconds: null,
          purpose: null,
          storageRevision: null,
          encryptionKey: null,
          accessAuditRequired: false
        }
      },
      deployment: {
        validationTimeoutSeconds: 5,
        validationMaxAgeSeconds: 300,
        scheduleMode: 'continuous',
        cronExpression: null,
        timezone: null,
        healthStartupGraceSeconds: 5,
        healthCheckIntervalSeconds: 30,
        healthTimeoutSeconds: 5,
        healthFailureThreshold: 3,
        maxInFlight: 2,
        maxQueued: 10,
        maxMessagesPerSecond: 100
      },
      createdBy: { id: 'e2e-ide-operator', kind: 'human' },
      createdReason: 'author the east listener',
      createdAt: '2026-09-29T12:00:00Z',
      updatedBy: { id: 'e2e-ide-operator', kind: 'human' },
      updatedReason: 'author the east listener',
      updatedAt: '2026-09-29T12:00:00Z'
    },
    validation: null,
    approval: null,
    release: null,
    realValidationAvailable: false,
    ...overrides
  };
}

beforeEach(() => {
  window.history.replaceState(null, '', '/connections');
  navigation.callback = null;
  navigation.goto.mockImplementation(async (path: string, options?: { replaceState?: boolean }) => {
    if (options?.replaceState) window.history.replaceState(null, '', path);
    else window.history.pushState(null, '', path);
    navigation.callback?.({ to: { url: new URL(window.location.href) } });
  });
  resetIDEState();
  resetAccessCapabilities();
  connections.fetchConnections.mockResolvedValue([]);
  definitions.fetchDefinitions.mockResolvedValue([]);
  definitions.fetchConnectionChoices.mockImplementation(async (direction: string) =>
    direction === 'SOURCE' ? [source] : [destination]
  );
  definitions.fetchRegistryArtifacts.mockResolvedValue({ artifacts: [artifact], omissions: [] });
  definitions.fetchDefaultMaxAge.mockResolvedValue(300);
  operator.fetchDeploymentEvents.mockResolvedValue([]);
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  window.history.replaceState(null, '', '/');
});

async function openDefinitions(): Promise<void> {
  await fireEvent.click(screen.getByTestId('connections-tab-definitions'));
}

describe('Connections › Definitions', () => {
  it('keeps asynchronous defaults clean and guards a revision-only edit when cancelling', async () => {
    setAccessStatus(status());
    let resolveDefault!: (value: number) => void;
    definitions.fetchDefaultMaxAge.mockReturnValueOnce(new Promise<number>((resolve) => { resolveDefault = resolve; }));
    render(ConnectionsPage);
    await openDefinitions();
    await fireEvent.click(await screen.findByTestId('definitions-new'));
    await waitFor(() => expect(definitions.fetchDefaultMaxAge).toHaveBeenCalled());
    expect(isDirty('/connections')).toBe(false);
    resolveDefault(900);
    const revision = await screen.findByTestId('definition-new-revision');
    expect(isDirty('/connections')).toBe(false);
    await fireEvent.input(revision, { target: { value: 'v2' } });
    await waitFor(() => expect(isDirty('/connections')).toBe(true));
    await fireEvent.click(screen.getByRole('button', { name: 'Cancel new definition' }));
    const dialog = await screen.findByRole('dialog', { name: 'Discard definition changes?' });
    await fireEvent.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(revision).toHaveValue('v2');
    await fireEvent.input(revision, { target: { value: 'v1' } });
    await waitFor(() => expect(isDirty('/connections')).toBe(false));
    await fireEvent.click(screen.getByRole('button', { name: 'Cancel new definition' }));
    expect(screen.queryByTestId('definition-new')).not.toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('retains a definition across page tabs and record browsing, with Continue draft', async () => {
    setAccessStatus(status());
    const saved = detail('draft', 1);
    definitions.fetchDefinitions.mockResolvedValue([saved.definition]);
    definitions.fetchDefinition.mockResolvedValue(saved);
    render(ConnectionsPage);
    await openDefinitions();
    await fireEvent.click(await screen.findByTestId('definitions-new'));
    const revision = await screen.findByTestId('definition-new-revision');
    await fireEvent.input(revision, { target: { value: 'v3' } });
    await fireEvent.click(screen.getByTestId('connections-tab-sources'));
    expect(isDirty('/connections')).toBe(true);
    await openDefinitions();
    expect(revision).toHaveValue('v3');
    const table = screen.getByTestId('definitions-table');
    await fireEvent.click(within(table).getByText('adt-east-mllp', { exact: true }));
    await waitFor(() => expect(definitions.fetchDefinition).toHaveBeenCalledWith('adt-east-mllp', 'v1'));
    expect(window.location.search).toBe('?definition=adt-east-mllp&revision=v1');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(revision).not.toBeVisible();
    expect(isDirty('/connections')).toBe(true);
    await fireEvent.click(screen.getByRole('button', { name: 'Continue draft' }));
    expect(revision).toBeVisible();
    expect(revision).toHaveValue('v3');
    expect(window.location.search).toBe('');
    await fireEvent.click(screen.getByRole('button', { name: 'Cancel new definition' }));
    const dialog = await screen.findByRole('dialog', { name: 'Discard definition changes?' });
    await fireEvent.click(within(dialog).getByRole('button', { name: 'Discard changes' }));
    await waitFor(() => expect(isDirty('/connections')).toBe(false));
    expect(window.location.search).toBe('?definition=adt-east-mllp&revision=v1');
  });

  it('discarding a definition leaves a hidden new source draft protected', async () => {
    setAccessStatus(status());
    render(ConnectionsPage);
    const sources = screen.getByRole('tabpanel', { name: 'Sources' });
    await fireEvent.click(within(sources).getByTestId('connections-new'));
    const menu = await screen.findByRole('dialog', { name: 'New source connection' });
    await fireEvent.click(within(menu).getByText('MLLP', { exact: true }));
    const form = await within(sources).findByTestId('connection-form');
    const name = form.querySelector('[data-path="name"] input') as HTMLInputElement;
    await fireEvent.input(name, { target: { value: 'Keep this source' } });
    await openDefinitions();
    await fireEvent.click(await screen.findByTestId('definitions-new'));
    await fireEvent.input(await screen.findByTestId('definition-new-revision'), { target: { value: 'v2' } });
    await fireEvent.click(screen.getByRole('button', { name: 'Cancel new definition' }));
    const dialog = await screen.findByRole('dialog', { name: 'Discard definition changes?' });
    await fireEvent.click(within(dialog).getByRole('button', { name: 'Discard changes' }));
    await waitFor(() => expect(screen.queryByTestId('definition-new')).not.toBeInTheDocument());
    expect(isDirty('/connections')).toBe(true);
    await fireEvent.click(screen.getByTestId('connections-tab-sources'));
    expect(name).toHaveValue('Keep this source');
  });

  it('says not configured before any query on a deployment without the control plane', async () => {
    setAccessStatus(status({ controlPlane: false, connectionCatalog: false, definitionAuthoring: false }));
    render(ConnectionsPage);
    await openDefinitions();
    const preflight = screen.getByTestId('definitions-preflight');
    expect(preflight).toHaveAttribute('data-reason', 'not-configured');
    expect(definitions.fetchDefinitions).not.toHaveBeenCalled();
  });

  it('is read only without the deployment grant: the line names the role and New is disabled', async () => {
    setAccessStatus(
      status({ connectionsWrite: false }, { definitionAuthoring: ['integration.deployment.operator'] })
    );
    render(ConnectionsPage);
    await openDefinitions();
    expect(screen.getByTestId('definitions-preflight')).toHaveAttribute('data-reason', 'read-only');
    expect(screen.getByTestId('definitions-new')).toBeDisabled();
    await waitFor(() => expect(definitions.fetchDefinitions).toHaveBeenCalledWith(false));
  });

  it('opens the definition a deep link names', async () => {
    window.history.replaceState(null, '', '/connections?definition=adt-east-mllp&revision=v1');
    setAccessStatus(status());
    definitions.fetchDefinition.mockResolvedValue(detail('published', 5, { realValidationAvailable: false }));
    render(ConnectionsPage);
    await waitFor(() => expect(definitions.fetchDefinition).toHaveBeenCalledWith('adt-east-mllp', 'v1'));
    const link = await screen.findByTestId('definition-deploy-link');
    expect(link).toHaveAttribute('href', '/operator?definition=adt-east-mllp&revision=v1');
    expect(screen.getByTestId('definition-mode-real')).toBeDisabled();
  });

  it('checks, creates a draft, and validates it STATIC at its version', async () => {
    setAccessStatus(status());
    definitions.checkDraft.mockResolvedValue([]);
    definitions.createDraft.mockResolvedValue({ definition: detail('draft', 1), problems: [] });
    definitions.fetchDefinition.mockResolvedValue(detail('draft', 1));
    definitions.validateDefinition.mockResolvedValue(
      detail('validated', 2, {
        validation: {
          validationId: 'validation-1',
          passed: true,
          codes: ['VALIDATION_STATIC', 'SOURCE_MOUNTED'],
          checkedAt: new Date().toISOString(),
          expiresAt: new Date(Date.now() + 300_000).toISOString(),
          sourceRevision: { artifactId: 'adt-mllp', revisionId: '1', digest: DIGEST },
          actor: { id: 'e2e-ide-operator', kind: 'human' },
          reason: 'static check of the east listener'
        }
      })
    );
    render(ConnectionsPage);
    await openDefinitions();
    await fireEvent.click(await screen.findByTestId('definitions-new'));
    const form = await screen.findByTestId('definition-new');
    await waitFor(() => expect(within(form).getByTestId('definition-new-source')).toBeInTheDocument());
    await fireEvent.input(within(form).getByTestId('definition-new-id'), { target: { value: 'adt-east-mllp' } });
    await fireEvent.change(within(form).getByTestId('definition-new-source'), { target: { value: 'adt-mllp' } });
    await fireEvent.change(within(form).getByTestId('definition-new-artifacts'), { target: { value: 'adt-east' } });
    await fireEvent.click(within(form).getByRole('checkbox', { name: /fhir-primary/ }));
    // The destination's binding is derived from its own reference.
    expect(await within(form).findByLabelText('fhir-token key')).toHaveValue('FI_FHIR_CONNECTION_SECRET_TOKEN');
    expect(within(form).getByTestId('definition-create')).toBeDisabled();

    await fireEvent.click(within(form).getByTestId('definition-check'));
    await waitFor(() => expect(definitions.checkDraft).toHaveBeenCalledTimes(1));
    const input = definitions.checkDraft.mock.calls[0]?.[0];
    expect(input).toMatchObject({
      definitionId: 'adt-east-mllp',
      source: { artifactId: 'adt-mllp', revisionId: '1' },
      destinations: [{ artifactId: 'fhir-primary', revisionId: '2' }],
      secretBindings: [{ name: 'fhir-token', provider: 'env', key: 'FI_FHIR_CONNECTION_SECRET_TOKEN', version: null }]
    });
    expect(await within(form).findByTestId('definition-problems')).toHaveAttribute('data-blocking', 'false');

    await fireEvent.click(within(form).getByTestId('definition-create'));
    const dialog = await screen.findByTestId('connection-reason-dialog');
    await fireEvent.input(within(dialog).getByRole('textbox'), { target: { value: 'author the east listener' } });
    await fireEvent.click(within(dialog).getByRole('button', { name: 'Create draft' }));
    await waitFor(() => expect(definitions.createDraft).toHaveBeenCalledWith(input, 'author the east listener'));

    const details = await screen.findByTestId('definition-details');
    await waitFor(() => expect(details).toHaveAttribute('data-state', 'draft'));
    expect(window.location.search).toBe('?definition=adt-east-mllp&revision=v1');
    await fireEvent.click(within(details).getByTestId('definition-validate'));
    const validateDialog = await screen.findByTestId('connection-reason-dialog');
    await fireEvent.input(within(validateDialog).getByRole('textbox'), {
      target: { value: 'static check of the east listener' }
    });
    await fireEvent.click(within(validateDialog).getByRole('button', { name: 'Record validation' }));
    await waitFor(() =>
      expect(definitions.validateDefinition).toHaveBeenCalledWith({
        definitionId: 'adt-east-mllp',
        revisionId: 'v1',
        expectedVersion: 1,
        reason: 'static check of the east listener',
        mode: 'STATIC'
      })
    );
    await waitFor(() => expect(screen.getByTestId('definition-details')).toHaveAttribute('data-state', 'validated'));
    expect(screen.getByTestId('definition-approve')).toBeEnabled();
  });

  it('places a refused binding reference on its row and keeps Create disabled', async () => {
    setAccessStatus(status());
    definitions.checkDraft.mockResolvedValue([
      {
        code: 'SECRET_VALUE_FORBIDDEN',
        path: 'secretBindings[0].key',
        message: 'a binding names a secret; it never carries certificate or key material'
      }
    ]);
    render(ConnectionsPage);
    await openDefinitions();
    await fireEvent.click(await screen.findByTestId('definitions-new'));
    const form = await screen.findByTestId('definition-new');
    await waitFor(() => expect(within(form).getByTestId('definition-new-source')).toBeInTheDocument());
    await fireEvent.change(within(form).getByTestId('definition-new-source'), { target: { value: 'adt-mllp' } });
    await fireEvent.click(within(form).getByRole('checkbox', { name: /fhir-primary/ }));
    await fireEvent.click(within(form).getByTestId('definition-check'));
    const problems = await within(form).findByTestId('definition-problems');
    expect(problems).toHaveAttribute('data-blocking', 'true');
    expect(within(form).getAllByText('fhir-token key').length).toBeGreaterThan(0);
    expect(within(form).getByTestId('definition-create')).toBeDisabled();
  });

  it('refuses SKIP with a short reason inside the dialog, without a request', async () => {
    window.history.replaceState(null, '', '/connections?definition=adt-east-mllp&revision=v1');
    setAccessStatus(status());
    definitions.fetchDefinition.mockResolvedValue(detail('draft', 1));
    render(ConnectionsPage);
    const details = await screen.findByTestId('definition-details');
    await waitFor(() => expect(details).toHaveAttribute('data-state', 'draft'));
    expect(window.location.search).toBe('?definition=adt-east-mllp&revision=v1');
    await fireEvent.click(within(details).getByTestId('definition-mode-skip'));
    await fireEvent.click(within(details).getByTestId('definition-validate'));
    const dialog = await screen.findByTestId('connection-reason-dialog');
    await fireEvent.input(within(dialog).getByRole('textbox'), { target: { value: 'too short' } });
    await fireEvent.click(within(dialog).getByRole('button', { name: 'Record validation' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('at least 16 characters');
    expect(definitions.validateDefinition).not.toHaveBeenCalled();
  });

  it('says how many registry entries could not be resolved, with each id and code on demand', async () => {
    setAccessStatus(status());
    definitions.fetchRegistryArtifacts.mockResolvedValue({
      artifacts: [artifact],
      omissions: [
        { integrationId: 'csv-west', reason: 'FORMAT_UNSUPPORTED' },
        { integrationId: 'lab-north', reason: 'PAIR_UNRESOLVED' }
      ]
    });
    render(ConnectionsPage);
    await openDefinitions();
    await fireEvent.click(await screen.findByTestId('definitions-new'));
    const line = await screen.findByTestId('definition-new-omissions');
    expect(line.tagName).toBe('DETAILS');
    expect(within(line).getByText('2 registry entries could not be resolved')).toBeInTheDocument();
    expect(line).toHaveTextContent('csv-west · FORMAT_UNSUPPORTED');
    expect(line).toHaveTextContent('lab-north · PAIR_UNRESOLVED');
  });

  it('shows no omission line when every registry entry resolves', async () => {
    setAccessStatus(status());
    render(ConnectionsPage);
    await openDefinitions();
    await fireEvent.click(await screen.findByTestId('definitions-new'));
    await screen.findByTestId('definition-new-artifacts');
    expect(screen.queryByTestId('definition-new-omissions')).not.toBeInTheDocument();
    expect(screen.queryByText(/could not be resolved/)).not.toBeInTheDocument();
  });
});

describe('Definitions — same-route selectors', () => {
  it('keeps the new form mounted through URL-selected revisions and continues its draft', async () => {
    setAccessStatus(status());
    definitions.fetchDefinition.mockImplementation(async (id: string, revisionId: string) => {
      const next = detail('draft', 1);
      return { ...next, definition: { ...next.definition, definitionId: id, revisionId } };
    });
    render(ConnectionsPage);
    await openDefinitions();
    await fireEvent.click(screen.getByTestId('definitions-new'));
    const revision = await screen.findByTestId('definition-new-revision');
    await fireEvent.input(revision, { target: { value: 'unsaved-r3' } });
    navigate('/connections?definition=other&revision=r1');
    await waitFor(() => expect(screen.getByTestId('definition-details')).toHaveAttribute('data-definition-id', 'other'));
    expect(revision).not.toBeVisible();
    navigate('/connections?definition=other&revision=r2');
    await waitFor(() => expect(definitions.fetchDefinition).toHaveBeenCalledWith('other', 'r2'));
    expect(screen.getByTestId('definition-details')).toHaveAttribute('data-revision-id', 'r2');
    expect(isDirty('/connections')).toBe(true);
    await fireEvent.click(screen.getByRole('button', { name: 'Continue draft' }));
    expect(revision).toBeVisible();
    expect(revision).toHaveValue('unsaved-r3');
    expect(window.location.search).toBe('');
    expect(definitions.createDraft).not.toHaveBeenCalled();
    expect(definitions.fetchDefaultMaxAge).toHaveBeenCalledTimes(1);
  });

  it('keeps a late definition read from replacing the newer URL selection', async () => {
    setAccessStatus(status());
    let finishOld!: (value: DefinitionDetail) => void;
    const newer = detail('published', 5);
    newer.definition = { ...newer.definition, definitionId: 'newer', revisionId: 'r2' };
    definitions.fetchDefinition.mockImplementation(async (id: string) => id === 'old'
      ? new Promise<DefinitionDetail>((resolve) => { finishOld = resolve; })
      : newer);
    window.history.replaceState(null, '', '/connections?definition=old&revision=r1');
    render(ConnectionsPage);
    await waitFor(() => expect(definitions.fetchDefinition).toHaveBeenCalledWith('old', 'r1'));
    navigate('/connections?definition=newer&revision=r2');
    await waitFor(() => expect(screen.getByTestId('definition-details')).toHaveAttribute('data-state', 'published'));
    finishOld(detail('draft', 1));
    await Promise.resolve();
    expect(screen.getByTestId('definition-details')).toHaveAttribute('data-definition-id', 'newer');
    expect(screen.getByTestId('definition-details')).toHaveAttribute('data-state', 'published');
    expect(window.location.search).toBe('?definition=newer&revision=r2');
  });

  it('shows a missing selected revision without carrying the previous definition into it', async () => {
    setAccessStatus(status());
    definitions.fetchDefinition.mockResolvedValueOnce(detail('published', 5)).mockResolvedValueOnce(null);
    window.history.replaceState(null, '', '/connections?definition=adt-east-mllp&revision=v1');
    render(ConnectionsPage);
    await screen.findByTestId('definition-deploy-link');
    navigate('/connections?definition=gone&revision=missing');
    expect(await screen.findByTestId('definition-missing')).toHaveTextContent('Definition gone/missing');
    expect(screen.queryByTestId('definition-deploy-link')).not.toBeInTheDocument();
  });
});
