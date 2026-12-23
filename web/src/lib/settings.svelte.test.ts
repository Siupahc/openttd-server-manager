import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ApiError,
  getServerSettings,
  patchServerSettings,
  type PatchSettingsResult,
  type ServerView,
  type SettingDef,
  type SettingsResponse,
} from './api';
import { servers } from './servers.svelte';
import { SettingsSession } from './settings.svelte';
import { ws } from './ws.svelte';

vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  getServerSettings: vi.fn(),
  patchServerSettings: vi.fn(),
}));

const getSettings = vi.mocked(getServerSettings);
const patchSettings = vi.mocked(patchServerSettings);

class FakeWebSocket {
  static readonly OPEN = 1;
  static latest: FakeWebSocket | null = null;

  readyState = 0;
  url = '';
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;

  constructor() {
    FakeWebSocket.latest = this;
  }

  send(): void {}
  close(): void {
    this.readyState = 3;
  }
}

function emit(type: string, serverId?: string): void {
  FakeWebSocket.latest?.onmessage?.({
    data: JSON.stringify({ type, serverId, timestamp: '2026-01-01T00:00:00Z' }),
  });
}

function def(id: string, extra: Partial<SettingDef> & Pick<SettingDef, 'type' | 'default'>): SettingDef {
  return {
    id,
    section: 's',
    key: id,
    file: 'openttd.cfg',
    category: 'c',
    label: `Label ${id}`,
    description: '',
    applyMode: 'live',
    ...extra,
  };
}

const clients = def('network.max_clients', { type: 'int', default: 25, min: 2, max: 255 });
const name = def('network.server_name', { type: 'string', default: 'Server' });
const password = def('network.server_password', { type: 'password', default: '' });
const units = def('economy.timekeeping_units', {
  type: 'enum',
  default: '0',
  options: [
    { value: '0', label: 'Calendar' },
    { value: '1', label: 'Wallclock' },
  ],
});
const minutes = def('economy.minutes_per_calendar_year', { type: 'int', default: 12 });
const catalog = [clients, name, password, units, minutes];

function response(
  values: SettingsResponse['values'] = {},
  extra: Partial<SettingsResponse> = {},
): SettingsResponse {
  return {
    flavor: 'vanilla',
    version: '16.0',
    categories: [],
    catalog,
    values,
    secretsSet: { [password.id]: true },
    pendingRestart: [],
    ...extra,
  };
}

const serverView = {
  id: 'srv',
  name: 'Patched',
  config: {},
  runtime: { state: 'stopped', playerCount: 0 },
} as unknown as ServerView;

function patchResult(extra: Partial<PatchSettingsResult> = {}): PatchSettingsResult {
  return {
    appliedLive: [],
    pendingRestart: [],
    settings: response({ [clients.id]: 40 }),
    server: serverView,
    ...extra,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/** Lets the resolved requests be applied. */
const flush = (): Promise<unknown> => vi.advanceTimersByTimeAsync(0);

describe('SettingsSession', () => {
  let session: SettingsSession;
  let stop: () => void;

  beforeEach(async () => {
    vi.useFakeTimers();
    vi.stubGlobal('WebSocket', FakeWebSocket);
    getSettings.mockReset().mockResolvedValue(response({ [clients.id]: 25 }));
    patchSettings.mockReset().mockResolvedValue(patchResult());
    ws.connect();
    session = new SettingsSession('srv');
    stop = session.start();
    await flush();
  });

  afterEach(() => {
    stop();
    ws.disconnect();
    ws.clearEvents();
    servers.clear();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  /** The configuration changes elsewhere. */
  async function change(next: SettingsResponse): Promise<void> {
    getSettings.mockResolvedValue(next);
    emit('server.config_changed', 'srv');
    await flush();
  }

  it('loads on start', () => {
    expect(getSettings).toHaveBeenCalledWith('srv');
    expect(session.loading).toBe(false);
    expect(session.value(clients)).toBe(25);
    expect(session.value(name)).toBe('Server');
    expect(session.secretSet(password.id)).toBe(true);
    expect(session.dirty).toEqual([]);
  });

  it('reports a load error, but not an expired session', async () => {
    getSettings.mockRejectedValue(new ApiError('X', 'boom', 500));
    await session.refresh();
    expect(session.loadError).toBe('boom');
    getSettings.mockRejectedValue(new ApiError('UNAUTHORIZED', 'no', 401));
    await session.refresh();
    expect(session.loadError).toBe('boom');
    expect(session.loading).toBe(false);
  });

  it('stages, resets and discards edits', () => {
    session.set(name, 'New');
    session.set(clients, 1);
    expect(session.dirty).toEqual([clients, name]);
    expect(session.invalidCount).toBe(1);
    session.set(clients, 25);
    expect(session.dirty).toEqual([name]);
    expect(session.invalidCount).toBe(0);
    session.reset(name.id);
    expect(session.dirty).toEqual([]);

    session.clearSecret(password);
    expect(session.dirty).toEqual([password]);
    expect(session.value(password)).toBe('');
    session.discard();
    expect(session.dirty).toEqual([]);
  });

  it('drops the minutes per year draft when leaving wallclock mode', () => {
    session.set(units, '1');
    session.set(minutes, 24);
    expect(session.drafts.has(minutes.id)).toBe(true);
    expect(session.invalidCount).toBe(0);
    session.set(units, '0');
    expect(session.drafts.has(minutes.id)).toBe(false);
  });

  it('adopts an external change at once without edits', async () => {
    await change(response({ [clients.id]: 30 }));
    expect(session.value(clients)).toBe(30);
    expect(session.outdated).toBe(false);
  });

  it('ignores the changes of other servers', () => {
    getSettings.mockClear();
    emit('server.config_changed', 'other');
    expect(getSettings).not.toHaveBeenCalled();
  });

  it('refreshes on a snapshot, after a reconnection', () => {
    getSettings.mockClear();
    emit('snapshot');
    expect(getSettings).toHaveBeenCalledOnce();
  });

  it('holds back an external change while dirty, until discard()', async () => {
    session.set(name, 'Mine');
    await change(response({ [clients.id]: 30 }));
    expect(session.outdated).toBe(true);
    expect(session.value(clients)).toBe(25);
    expect(session.value(name)).toBe('Mine');
    session.discard();
    expect(session.outdated).toBe(false);
    expect(session.value(clients)).toBe(30);
    expect(session.value(name)).toBe('Server');
  });

  it('adopts the held change when the last edit is reset', async () => {
    session.set(name, 'Mine');
    session.set(clients, 50);
    await change(response({ [clients.id]: 30 }));
    session.reset(name.id);
    expect(session.outdated).toBe(true);
    session.reset(clients.id);
    expect(session.outdated).toBe(false);
    expect(session.value(clients)).toBe(30);
  });

  it('keeps the edits without warning when nothing displayed changed', async () => {
    session.set(name, 'Mine');
    await change(response({ [clients.id]: 25 }));
    expect(session.outdated).toBe(false);
    expect(session.value(name)).toBe('Mine');
  });

  it('adopts another version at once, dropping edits of unknown settings', async () => {
    session.set(name, 'Mine');
    session.set(clients, 50);
    await change(response({ [clients.id]: 25 }, { version: '15.0', catalog: [clients] }));
    expect(session.outdated).toBe(false);
    expect([...session.drafts.keys()]).toEqual([clients.id]);
  });

  it('reloads only once for a version that the answer does not match', async () => {
    getSettings.mockClear();
    session.syncVersion('16.0');
    expect(getSettings).not.toHaveBeenCalled();
    session.set(name, 'Mine');
    session.syncVersion('15.0');
    session.syncVersion('15.0');
    expect(getSettings).toHaveBeenCalledOnce();
  });

  it('discards an answer that arrives after stop', async () => {
    const pending = deferred<SettingsResponse>();
    getSettings.mockReturnValue(pending.promise);
    void session.refresh();
    stop();
    pending.resolve(response({ [clients.id]: 99 }));
    await flush();
    expect(session.value(clients)).toBe(25);
  });

  it('saves the edits and updates the servers store', async () => {
    patchSettings.mockResolvedValue(patchResult({ liveErrors: { [clients.id]: 'nope', unknown: 'x' } }));
    session.set(clients, 40);
    const outcome = await session.save();
    expect(patchSettings).toHaveBeenCalledWith('srv', { [clients.id]: 40 });
    expect(outcome?.sent).toEqual([clients.id]);
    expect(session.dirty).toEqual([]);
    expect(session.value(clients)).toBe(40);
    expect(servers.byId('srv')?.name).toBe('Patched');
    expect(session.liveErrors).toEqual([
      { id: clients.id, label: clients.label, message: 'nope' },
      { id: 'unknown', label: 'unknown', message: 'x' },
    ]);
    session.dismissLiveErrors();
    expect(session.liveErrors).toEqual([]);
  });

  it('does not save without valid edits', async () => {
    await expect(session.save()).resolves.toBeNull();
    session.set(clients, 1);
    await expect(session.save()).resolves.toBeNull();
    expect(patchSettings).not.toHaveBeenCalled();
  });

  it('keeps the edits when saving fails', async () => {
    patchSettings.mockRejectedValue(new ApiError('X', 'refused', 400));
    session.set(clients, 40);
    await expect(session.save()).resolves.toBeNull();
    expect(session.saveError).toBe('refused');
    expect(session.saving).toBe(false);
    expect(session.dirty).toEqual([clients]);
    session.discard();
    expect(session.saveError).toBeNull();
  });

  it('rechecks after the save when a change was announced during it', async () => {
    const pending = deferred<PatchSettingsResult>();
    patchSettings.mockReturnValue(pending.promise);
    session.set(clients, 40);
    const saved = session.save();
    expect(session.saving).toBe(true);
    getSettings.mockClear().mockResolvedValue(response({ [clients.id]: 41 }));
    emit('server.config_changed', 'srv');
    expect(getSettings).not.toHaveBeenCalled();

    pending.resolve(patchResult());
    await saved;
    await flush();
    expect(getSettings).toHaveBeenCalledOnce();
    expect(session.value(clients)).toBe(41);
  });

  it('ignores a load that was in flight when saving', async () => {
    const stale = deferred<SettingsResponse>();
    getSettings.mockReturnValue(stale.promise);
    void session.refresh();
    session.set(clients, 40);
    await session.save();
    stale.resolve(response({ [clients.id]: 25 }));
    await flush();
    expect(session.value(clients)).toBe(40);
    expect(session.loading).toBe(false);
  });
});
