import { GalaxiaApiClient } from '@galaxia/core/api';
import {
  createGalaxiaCommandRuntime,
  type GalaxiaCommandRuntime,
  type GalaxiaCommandRuntimeOverrides,
} from '../../src/runtime';

export type CapturedOutput = {
  stdout: string;
  stderr: string;
};

export type MockRouteHandler = (
  req: {
    method: string;
    path: string;
    query: URLSearchParams;
    body?: unknown;
    headers: Headers;
  }
) => { status?: number; body?: unknown } | Response;

/**
 * Create a test runtime with an in-memory HTTP router backing `GalaxiaApiClient`
 * and captured stdout/stderr streams (zero network traffic, deterministic clock).
 */
export const createTestRuntime = (
  handler: MockRouteHandler,
  overrides: GalaxiaCommandRuntimeOverrides = {}
): {
  runtime: GalaxiaCommandRuntime;
  output: CapturedOutput;
  requests: Array<{ method: string; path: string; query: string; body?: unknown }>;
} => {
  const output: CapturedOutput = { stdout: '', stderr: '' };
  const requests: Array<{
    method: string;
    path: string;
    query: string;
    body?: unknown;
  }> = [];

  const mockFetch = (async (
    input: string | URL | Request,
    init?: RequestInit
  ): Promise<Response> => {
    const urlStr = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    const url = new URL(urlStr);
    const method = (init?.method ?? 'GET').toUpperCase();
    let parsedBody: unknown;
    if (typeof init?.body === 'string' && init.body.length > 0) {
      try {
        parsedBody = JSON.parse(init.body);
      } catch {
        parsedBody = init.body;
      }
    }
    requests.push({
      method,
      path: url.pathname,
      query: url.search,
      body: parsedBody,
    });

    const result = handler({
      method,
      path: url.pathname,
      query: url.searchParams,
      body: parsedBody,
      headers: new Headers(init?.headers),
    });

    if (result instanceof Response) {
      return result;
    }

    const status = result.status ?? 200;
    if (status === 204) {
      return new Response(null, { status: 204 });
    }
    return new Response(JSON.stringify(result.body ?? {}), {
      status,
      headers: { 'Content-Type': 'application/json' },
    });
  }) as typeof globalThis.fetch;

  const baseUrl = overrides.env?.GALAXIA_API_URL ?? 'http://127.0.0.1:8618';
  const client = new GalaxiaApiClient({
    baseUrl,
    fetch: mockFetch,
  });

  const runtime = createGalaxiaCommandRuntime('/repo', {
    env: {},
    isTTY: false,
    now: () => new Date('2026-12-10T00:00:00.000Z'),
    sleep: async () => {},
    readConfig: () => ({}),
    stdout: (chunk) => {
      output.stdout += chunk;
    },
    stderr: (chunk) => {
      output.stderr += chunk;
    },
    createClient: (opts) =>
      new GalaxiaApiClient({
        baseUrl: opts?.apiUrl?.trim() || baseUrl,
        fetch: mockFetch,
        getAuthToken: opts?.token ? () => opts.token : undefined,
      }),
    client,
    ...overrides,
  });

  return { runtime, output, requests };
};
