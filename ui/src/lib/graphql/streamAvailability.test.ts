import { afterEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { parse } from 'graphql';
import type { TypedDocumentNode } from '@graphql-typed-document-node/core';
import { parseAuthStatus, resetAccessCapabilities, setAccessStatus } from './accessCapabilities';
import { setGraphQLCredentialProvider } from './credentials';
import { GraphQLStreamError, subscribe } from './subscriptions';
import {
  canAttemptStream,
  classifyStreamError,
  noteStreamError,
  resetObservedStreams,
  resolveStreamStatus,
  streamStatus
} from './streamAvailability';

function status(capabilities: Record<string, unknown>) {
  return {
    authenticated: true,
    authVia: 'network',
    capabilities: { operatorRead: false, ...capabilities }
  };
}

afterEach(() => {
  resetAccessCapabilities();
  resetObservedStreams();
  setGraphQLCredentialProvider(null);
  vi.unstubAllGlobals();
});

/**
 * The exact refusal a production API writes for a non-allowlisted root with
 * streaming on: HTTP 200 SSE, one `next` event whose error message the
 * catalog-safe presenter has rewritten to the generic text.
 */
const SANITIZED_FORBIDDEN_STREAM =
  'event: next\n' +
  'data: {"errors":[{"message":"GraphQL operation forbidden","extensions":{"code":"FORBIDDEN"}}]}\n\n' +
  'event: complete\n\n';

describe('classifyStreamError', () => {
  it('reads a 404 from the SSE transport as streaming off', () => {
    expect(classifyStreamError(new Error('GraphQL stream HTTP 404'))).toBe('streaming-off');
  });

  it('reads the transport refusal as a root that is not allowlisted', () => {
    // The unsanitized transport text, and the text the server actually sends.
    expect(classifyStreamError(new Error('GraphQL stream operation forbidden'))).toBe(
      'not-allowlisted'
    );
    expect(classifyStreamError(new Error('GraphQL operation forbidden'))).toBe('not-allowlisted');
  });

  it('keys on the FORBIDDEN code whatever the message says', () => {
    const refusal = new GraphQLStreamError([
      { message: 'GraphQL operation forbidden', extensions: { code: 'FORBIDDEN' } }
    ]);
    expect(refusal.codes).toEqual(['FORBIDDEN']);
    expect(classifyStreamError(refusal)).toBe('not-allowlisted');
    expect(
      classifyStreamError(
        new GraphQLStreamError([{ message: 'reworded upstream', extensions: { code: 'FORBIDDEN' } }])
      )
    ).toBe('not-allowlisted');
  });

  it('leaves an in-stream error without the FORBIDDEN code alone', () => {
    expect(
      classifyStreamError(new GraphQLStreamError([{ message: 'GraphQL request failed' }]))
    ).toBeNull();
  });

  it('leaves ordinary failures alone so a reconnect can still help', () => {
    expect(classifyStreamError(new Error('GraphQL stream HTTP 502'))).toBeNull();
    expect(classifyStreamError(new Error('Failed to fetch'))).toBeNull();
    expect(classifyStreamError(undefined)).toBeNull();
  });
});

describe('resolveStreamStatus', () => {
  it('is unknown while capabilities are unknown (old two-key status)', () => {
    const state = parseAuthStatus({ authenticated: true, authVia: 'network' });
    expect(resolveStreamStatus(state, {}, 'workflowEvents')).toEqual({ availability: 'unknown' });
  });

  it('is unavailable for every root when the API has streaming off', () => {
    const state = parseAuthStatus(status({ streaming: false, subscriptions: [] }));
    for (const root of ['workflowEvents', 'integrationSessionEvents'] as const) {
      expect(resolveStreamStatus(state, {}, root)).toEqual({
        availability: 'unavailable',
        reason: 'streaming-off'
      });
    }
  });

  it('keys on subscription membership when streaming is on', () => {
    const state = parseAuthStatus(
      status({ streaming: true, subscriptions: ['integrationSessionEvents', 'sessionRunEvents'] })
    );
    expect(resolveStreamStatus(state, {}, 'integrationSessionEvents')).toEqual({
      availability: 'available'
    });
    expect(resolveStreamStatus(state, {}, 'workflowEvents')).toEqual({
      availability: 'unavailable',
      reason: 'not-allowlisted'
    });
  });

  it('is unknown when streaming is on but the list was not reported', () => {
    const state = parseAuthStatus(status({ streaming: true }));
    expect(resolveStreamStatus(state, {}, 'workflowEvents')).toEqual({ availability: 'unknown' });
  });

  it('lets an observed failure override a stale "available" status', () => {
    const state = parseAuthStatus(
      status({ streaming: true, subscriptions: ['integrationSessionEvents'] })
    );
    expect(
      resolveStreamStatus(state, { integrationSessionEvents: 'streaming-off' }, 'integrationSessionEvents')
    ).toEqual({ availability: 'unavailable', reason: 'streaming-off' });
  });
});

describe('streamStatus store', () => {
  it('flips a root to unavailable when a stream answers 404', () => {
    const workflowFeed = streamStatus('workflowEvents');
    expect(get(workflowFeed)).toEqual({ availability: 'unknown' });
    expect(canAttemptStream('workflowEvents')).toBe(true);

    expect(noteStreamError('workflowEvents', new Error('GraphQL stream HTTP 404'))).toBe(true);

    expect(get(workflowFeed)).toEqual({ availability: 'unavailable', reason: 'streaming-off' });
    expect(canAttemptStream('workflowEvents')).toBe(false);
    // Other roots are untouched by one root's failure.
    expect(canAttemptStream('debugStepEvent')).toBe(true);
  });

  it('does not mark a root for an ordinary error', () => {
    expect(noteStreamError('workflowEvents', new Error('Failed to fetch'))).toBe(false);
    expect(canAttemptStream('workflowEvents')).toBe(true);
  });

  it('follows the capabilities the gate records', () => {
    setAccessStatus(status({ streaming: false, subscriptions: [] }));
    expect(canAttemptStream('debugStepEvent')).toBe(false);
  });

  it('flips a legacy root to not-allowlisted on the sanitized SSE refusal', async () => {
    // Unknown capabilities (an API older than the status contract): the
    // surface tries once, and the refusal must flip it to the honest state
    // instead of reading as an ordinary, retryable error.
    setGraphQLCredentialProvider(() => 'test-token');
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response(SANITIZED_FORBIDDEN_STREAM, {
          status: 200,
          headers: { 'content-type': 'text/event-stream' }
        })
      )
    );
    const document = parse(
      'subscription Legacy { workflowEvents(workflowName: "w") { workflow } }'
    ) as unknown as TypedDocumentNode<
      { workflowEvents: { workflow: string } },
      Record<string, never>
    >;
    const onError = vi.fn();
    expect(canAttemptStream('workflowEvents')).toBe(true);

    subscribe(document, {}, { onData: vi.fn(), onError });
    await vi.waitFor(() => expect(onError).toHaveBeenCalledOnce());

    const error = onError.mock.calls[0]![0] as Error;
    expect(error.message).toBe('GraphQL operation forbidden');
    expect(noteStreamError('workflowEvents', error)).toBe(true);
    expect(get(streamStatus('workflowEvents'))).toEqual({
      availability: 'unavailable',
      reason: 'not-allowlisted'
    });
    expect(canAttemptStream('workflowEvents')).toBe(false);
  });
});
