import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { User } from './api';

class FakeWebSocket {
  static readonly OPEN = 1;
  static instances: FakeWebSocket[] = [];

  readyState = 0;
  url = '';
  onopen = null;
  onmessage = null;
  onclose = null;
  closed = false;

  constructor() {
    FakeWebSocket.instances.push(this);
  }

  send(): void {}
  close(): void {
    this.closed = true;
  }
}

const user: User = {
  id: 'u1',
  username: 'admin',
  role: 'admin',
  createdAt: '',
  updatedAt: '',
  twoFactorEnabled: false,
  language: '',
};

type Answer = { status: number; body?: unknown } | 'offline';

const routes = new Map<string, Answer>();

const fetchMock = vi.fn(async (path: string): Promise<Response> => {
  const answer = routes.get(path);
  if (answer === undefined) throw new Error(`unexpected request ${path}`);
  if (answer === 'offline') throw new TypeError('Failed to fetch');
  const body = answer.status === 204 ? null : JSON.stringify(answer.body ?? {});
  return new Response(body, { status: answer.status });
});

const failure = (status: number, code: string): Answer => ({
  status,
  body: { error: { code, message: code.toLowerCase() } },
});

const session: Answer = { status: 200, body: { user, expiresAt: '' } };

/** A store of its own for each test, with the modules it works with. */
async function load() {
  vi.resetModules();
  const [{ auth }, api, { ws }, { servers }, { toasts }, { lifecycle }] = await Promise.all([
    import('./auth.svelte'),
    import('./api'),
    import('./ws.svelte'),
    import('./servers.svelte'),
    import('./toasts.svelte'),
    import('./lifecycle.svelte'),
  ]);
  return { auth, api, ws, servers, toasts, lifecycle };
}

describe('auth store', () => {
  let app: Awaited<ReturnType<typeof load>>;
  let unwatch: () => void;

  beforeEach(async () => {
    vi.useFakeTimers();
    routes.clear();
    routes.set('/api/v1/system/info', { status: 200, body: {} });
    fetchMock.mockClear();
    FakeWebSocket.instances = [];
    vi.stubGlobal('fetch', fetchMock);
    vi.stubGlobal('WebSocket', FakeWebSocket);
    app = await load();
    unwatch = app.auth.watch();
  });

  afterEach(() => {
    unwatch();
    app.ws.disconnect();
    vi.clearAllTimers();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  function status(body: Record<string, unknown>): void {
    routes.set('/api/v1/auth/status', {
      status: 200,
      body: { needsSetup: false, authenticated: false, user: null, ...body },
    });
  }

  async function signIn(): Promise<void> {
    routes.set('/api/v1/auth/login', session);
    await app.auth.login({ username: 'admin', password: 'secret' });
  }

  const stored = {
    id: 'a',
    name: 'a',
    config: {},
    runtime: { state: 'stopped', playerCount: 0 },
  } as unknown as import('./api').ServerView;

  describe('check()', () => {
    it('starts loading', () => {
      expect(app.auth.phase).toBe('loading');
    });

    it('goes to setup', async () => {
      status({ needsSetup: true, setupTokenRequired: true });
      await app.auth.check();
      expect(app.auth.phase).toBe('setup');
      expect(app.auth.setupTokenRequired).toBe(true);
    });

    it('goes to unauthenticated', async () => {
      status({});
      await app.auth.check();
      expect(app.auth.phase).toBe('unauthenticated');
      expect(FakeWebSocket.instances).toHaveLength(0);
    });

    it('enters an existing session', async () => {
      status({ authenticated: true, user });
      await app.auth.check();
      expect(app.auth.phase).toBe('authenticated');
      expect(app.auth.user).toEqual(user);
      expect(FakeWebSocket.instances).toHaveLength(1);
    });

    it('stays loading with an error when offline, then recovers', async () => {
      routes.set('/api/v1/auth/status', 'offline');
      await app.auth.check();
      expect(app.auth.phase).toBe('loading');
      expect(app.auth.error?.code).toBe('NETWORK_ERROR');
      expect(app.auth.checking).toBe(false);
      status({});
      await app.auth.check();
      expect(app.auth.error).toBeNull();
      expect(app.auth.phase).toBe('unauthenticated');
    });

    it('runs one check at a time', async () => {
      status({});
      await Promise.all([app.auth.check(), app.auth.check()]);
      expect(fetchMock).toHaveBeenCalledOnce();
    });
  });

  describe('setup', () => {
    beforeEach(async () => {
      status({ needsSetup: true, setupTokenRequired: true });
      await app.auth.check();
    });

    it('stays on the setup page until finishSetup()', async () => {
      routes.set('/api/v1/auth/setup', session);
      await app.auth.setup({ username: 'admin', password: 'secret' });
      expect(app.auth.phase).toBe('setup');
      expect(app.auth.setupTokenRequired).toBe(false);
      expect(app.auth.user).toEqual(user);
      expect(FakeWebSocket.instances).toHaveLength(0);
      app.auth.finishSetup();
      expect(app.auth.phase).toBe('authenticated');
      expect(FakeWebSocket.instances).toHaveLength(1);
    });

    it('expires the session created by the setup', async () => {
      routes.set('/api/v1/auth/setup', session);
      await app.auth.setup({ username: 'admin', password: 'secret' });
      app.auth.expire();
      expect(app.auth.phase).toBe('unauthenticated');
      expect(app.auth.notice).toContain('expired');
    });

    it('goes to sign in when someone else was first (409)', async () => {
      routes.set('/api/v1/auth/setup', failure(409, 'CONFLICT'));
      await expect(app.auth.setup({ username: 'a', password: 'b' })).rejects.toMatchObject({ status: 409 });
      expect(app.auth.phase).toBe('unauthenticated');
      expect(app.auth.notice).toContain('already exists');
    });

    it('stays on the setup page on other failures', async () => {
      routes.set('/api/v1/auth/setup', failure(400, 'INVALID'));
      await expect(app.auth.setup({ username: 'a', password: 'b' })).rejects.toBeInstanceOf(app.api.ApiError);
      expect(app.auth.phase).toBe('setup');
      expect(app.auth.notice).toBeNull();
    });
  });

  it('opens a session and the WebSocket on login()', async () => {
    await signIn();
    expect(app.auth.phase).toBe('authenticated');
    expect(app.ws.status).toBe('connecting');
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/system/info', expect.anything());
  });

  it('stays signed out when login() fails', async () => {
    status({});
    await app.auth.check();
    routes.set('/api/v1/auth/login', failure(401, 'INVALID_CREDENTIALS'));
    await expect(app.auth.login({ username: 'a', password: 'b' })).rejects.toMatchObject({ status: 401 });
    expect(app.auth.phase).toBe('unauthenticated');
    expect(app.auth.notice).toBeNull();
    expect(FakeWebSocket.instances).toHaveLength(0);
  });

  it('expires on any 401, tearing everything down', async () => {
    await signIn();
    app.servers.upsert(stored);
    routes.set('/api/v1/auth/me', failure(401, 'UNAUTHORIZED'));
    await app.auth.verify();
    expect(app.auth.phase).toBe('unauthenticated');
    expect(app.auth.user).toBeNull();
    expect(app.auth.notice).toContain('expired');
    expect(app.ws.status).toBe('disconnected');
    expect(FakeWebSocket.instances[0]?.closed).toBe(true);
    expect(app.servers.list).toEqual([]);
    expect(app.lifecycle.pending('a')).toBeUndefined();
  });

  it('does not expire on a 403 or an unreachable manager', async () => {
    await signIn();
    routes.set('/api/v1/auth/2fa', failure(403, 'WRONG_PASSWORD'));
    await expect(app.api.getTwoFactorStatus()).rejects.toMatchObject({ status: 403 });
    routes.set('/api/v1/auth/me', 'offline');
    await app.auth.verify();
    expect(app.auth.phase).toBe('authenticated');
    expect(app.ws.status).not.toBe('disconnected');
  });

  it('does not verify when signed out', async () => {
    await app.auth.verify();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('records the two-factor state', async () => {
    await signIn();
    app.auth.setTwoFactor(true);
    expect(app.auth.user?.twoFactorEnabled).toBe(true);
  });

  it.each<[string, Answer, number]>([
    ['confirmed', { status: 204 }, 0],
    ['already expired', failure(401, 'UNAUTHORIZED'), 0],
    ['offline', 'offline', 1],
  ])('logs out (%s)', async (_name, answer, warnings) => {
    await signIn();
    app.servers.upsert(stored);
    routes.set('/api/v1/auth/logout', answer);
    const done = app.auth.logout();
    // The UI is left at once, before the answer.
    expect(app.auth.phase).toBe('unauthenticated');
    expect(app.auth.signingOut).toBe(true);
    expect(app.ws.status).toBe('disconnected');
    expect(app.servers.list).toEqual([]);
    await done;
    expect(app.auth.signingOut).toBe(false);
    expect(app.auth.notice).toBeNull();
    expect(app.toasts.items.map((toast) => toast.kind)).toEqual(Array(warnings).fill('warning'));
  });
});
