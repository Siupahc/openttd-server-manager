import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiFetch, ApiError, onUnauthorized } from './api';

const fetchMock = vi.fn<typeof fetch>();
const unauthorized = vi.fn<() => void>();
let removeHandler: () => void;

beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock);
  removeHandler = onUnauthorized(unauthorized);
});

afterEach(() => {
  removeHandler();
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});

function respond(status: number, body: string | null): void {
  fetchMock.mockResolvedValue(new Response(body, { status }));
}

const envelope = (code: string, message: string): string =>
  JSON.stringify({ error: { code, message } });

/** A `fetch` that only ends when its signal aborts. */
function hang(): void {
  fetchMock.mockImplementation(
    (_input, init) =>
      new Promise<Response>((_resolve, reject) => {
        const signal = init?.signal;
        signal?.addEventListener('abort', () => reject(signal.reason));
      }),
  );
}

/** The `ApiError` a request fails with. */
async function failure(request: Promise<unknown>): Promise<ApiError> {
  const error: unknown = await request.then(
    () => expect.fail('the request succeeded'),
    (reason: unknown) => reason,
  );
  if (!(error instanceof ApiError)) expect.fail(`not an ApiError: ${String(error)}`);
  return error;
}

describe('apiFetch: success', () => {
  it('decodes JSON', async () => {
    respond(200, '{"status":"ok"}');
    await expect(apiFetch('/api/health')).resolves.toEqual({ status: 'ok' });
  });

  it('returns undefined for 204', async () => {
    respond(204, null);
    await expect(apiFetch('/api/x', { method: 'DELETE' })).resolves.toBeUndefined();
  });

  it('sends a JSON body with its headers and same-origin credentials', async () => {
    respond(200, '{}');
    await apiFetch('/api/x', { method: 'POST', json: { a: 1 }, body: 'ignored' });
    const [path, init] = fetchMock.mock.calls[0] ?? [];
    expect(path).toBe('/api/x');
    expect(init).toMatchObject({ method: 'POST', credentials: 'same-origin', body: '{"a":1}' });
    const headers = new Headers(init?.headers);
    expect(headers.get('Accept')).toBe('application/json');
    expect(headers.get('Content-Type')).toBe('application/json');
  });
});

describe('apiFetch: error answers', () => {
  it('reads the error envelope', async () => {
    respond(404, envelope('NOT_FOUND', 'No such server'));
    const error = await failure(apiFetch('/api/x'));
    expect(error).toMatchObject({ code: 'NOT_FOUND', message: 'No such server', status: 404 });
  });

  it.each(['<html>Bad gateway</html>', '', '{"error":"nope"}'])(
    'describes an error without an envelope: %j',
    async (body) => {
      respond(502, body);
      const error = await failure(apiFetch('/api/x'));
      expect(error).toMatchObject({
        code: 'HTTP_502',
        message: 'Request failed with status 502',
        status: 502,
      });
    },
  );

  it('rejects a successful answer that is not JSON', async () => {
    respond(200, '<!doctype html>');
    const error = await failure(apiFetch('/api/x'));
    expect(error).toMatchObject({ code: 'INVALID_RESPONSE', status: 200 });
  });
});

describe('apiFetch: no answer', () => {
  it('reports a network error', async () => {
    const cause = new TypeError('Failed to fetch');
    fetchMock.mockRejectedValue(cause);
    const error = await failure(apiFetch('/api/x'));
    expect(error).toMatchObject({ code: 'NETWORK_ERROR', status: 0, cause });
  });

  it('reports a timeout', async () => {
    // jsdom's signal has a DOMException of another realm as its reason; a
    // browser's `fetch` rejects with one of the global class.
    fetchMock.mockImplementation(
      (_input, init) =>
        new Promise<Response>((_resolve, reject) => {
          const signal = init?.signal;
          signal?.addEventListener('abort', () => {
            const { message, name } = signal.reason as DOMException;
            reject(new DOMException(message, name));
          });
        }),
    );
    const error = await failure(apiFetch('/api/x', { timeoutMs: 5 }));
    expect(error).toMatchObject({ code: 'TIMEOUT', status: 0 });
  });

  it('passes on an abort by the caller as it is', async () => {
    hang();
    const controller = new AbortController();
    const request = apiFetch('/api/x', { signal: controller.signal });
    controller.abort();
    await expect(request).rejects.toBe(controller.signal.reason);
    expect(controller.signal.reason).not.toBeInstanceOf(ApiError);
  });
});

describe('onUnauthorized', () => {
  it('fires on 401', async () => {
    respond(401, envelope('UNAUTHORIZED', 'Sign in'));
    const error = await failure(apiFetch('/api/x'));
    expect(error.status).toBe(401);
    expect(unauthorized).toHaveBeenCalledOnce();
  });

  it('fires on 401 without an envelope', async () => {
    respond(401, '');
    await failure(apiFetch('/api/x'));
    expect(unauthorized).toHaveBeenCalledOnce();
  });

  it.each([200, 400, 403, 404, 500])('never fires on %d', async (status) => {
    respond(status, envelope('FORBIDDEN', 'Wrong password'));
    await apiFetch('/api/x').catch(() => undefined);
    expect(unauthorized).not.toHaveBeenCalled();
  });

  it('can be removed', async () => {
    removeHandler();
    respond(401, '');
    await failure(apiFetch('/api/x'));
    expect(unauthorized).not.toHaveBeenCalled();
  });
});
