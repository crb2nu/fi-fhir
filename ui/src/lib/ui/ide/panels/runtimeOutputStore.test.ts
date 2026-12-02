import { beforeEach, describe, expect, it } from 'vitest';
import { get } from 'svelte/store';
import {
  activateRuntimeOutputFeed,
  appendRuntimeOutputEntry,
  deactivateRuntimeOutputFeed,
  describeWorkflowOutput,
  resetRuntimeOutputFeed,
  runtimeOutputState,
  formatRuntimeOutputTimestamp,
  setRuntimeOutputSessionId,
} from './runtimeOutputStore';

describe('runtimeOutputStore', () => {
  beforeEach(() => {
    resetRuntimeOutputFeed();
  });

  it('maps workflow notifications into warning output when no routes match', () => {
    const entry = describeWorkflowOutput({
      workflow: 'adt-routing',
      routesMatched: [],
      actionsExecuted: ['notify'],
      duration: 42,
      event: {
        id: 'event-1',
        type: 'PATIENT_ADMIT',
        timestamp: '2026-03-31T10:30:00.000Z',
        source: 'workflow-engine'
      }
    } as never);

    expect(entry.severity).toBe('warning');
    expect(entry.title).toBe('adt-routing · Patient Admit');
    expect(entry.message).toContain('No routes matched');
    expect(entry.message).toContain('Duration 42ms');
  });

  it('keeps only the most recent runtime output entries', () => {
    activateRuntimeOutputFeed('workflow:adt-routing', 'Workflow adt-routing', 'workflow');

    for (let index = 0; index < 101; index += 1) {
      appendRuntimeOutputEntry({
        timestamp: `2026-03-31T12:${String(index % 60).padStart(2, '0')}:00.000Z`,
        severity: 'info',
        kind: 'workflow',
        title: `Entry ${index}`,
        message: `Message ${index}`,
        source: 'event-bus',
        details: []
      });
    }

    const state = get(runtimeOutputState);
    expect(state.entries).toHaveLength(100);
    expect(state.entries[0]!.title).toBe('Entry 100');
    expect(state.entries[state.entries.length - 1]!.title).toBe('Entry 1');
  });

  it('formats timestamps for display', () => {
    expect(formatRuntimeOutputTimestamp('2026-03-31T12:34:56.000Z')).toContain(':');
  });

  it('tags entries with activeSessionId when set', () => {
    activateRuntimeOutputFeed('workflow:adt-routing', 'Workflow adt-routing', 'workflow');
    setRuntimeOutputSessionId('session-42');

    const entry = appendRuntimeOutputEntry({
      timestamp: '2026-04-01T10:00:00.000Z',
      severity: 'info',
      kind: 'workflow',
      title: 'Test',
      message: 'Tagged entry',
      source: 'test',
      details: []
    });

    expect(entry.sessionId).toBe('session-42');
  });

  it('does not tag entries when no activeSessionId is set', () => {
    activateRuntimeOutputFeed('workflow:adt-routing', 'Workflow adt-routing', 'workflow');

    const entry = appendRuntimeOutputEntry({
      timestamp: '2026-04-01T10:00:00.000Z',
      severity: 'info',
      kind: 'workflow',
      title: 'Test',
      message: 'Untagged entry',
      source: 'test',
      details: []
    });

    expect(entry.sessionId).toBeUndefined();
  });

  it('drops the entries but keeps the debug session when the feed is left', () => {
    activateRuntimeOutputFeed('workflow:adt-routing', 'Workflow adt-routing', 'workflow');
    setRuntimeOutputSessionId('session-42');
    appendRuntimeOutputEntry({
      timestamp: '2026-04-01T10:00:00.000Z',
      severity: 'info',
      kind: 'workflow',
      title: 'Test',
      message: 'Old feed entry',
      source: 'test',
      details: []
    });

    deactivateRuntimeOutputFeed();

    const state = get(runtimeOutputState);
    expect(state.entries).toHaveLength(0);
    expect(state.feedKey).toBe('');
    expect(state.feedKind).toBeNull();
    expect(state.status).toBe('idle');
    expect(state.activeSessionId).toBe('session-42');
  });

  it('resets activeSessionId on feed reset', () => {
    setRuntimeOutputSessionId('session-42');
    resetRuntimeOutputFeed();
    const state = get(runtimeOutputState);
    expect(state.activeSessionId).toBeNull();
  });
});
