import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ApiError,
  getEconomy,
  type EconomyResponse,
  type EconomySnapshot,
  type RecordedGame,
} from './api';
import { EconomySession } from './economy.svelte';
import { ws } from './ws.svelte';

vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  getEconomy: vi.fn(),
}));

const get = vi.mocked(getEconomy);

class FakeWebSocket {
  static readonly OPEN = 1;
  static latest: FakeWebSocket | null = null;

  readyState = 0;
  url = '';
  onopen = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose = null;

  constructor() {
    FakeWebSocket.latest = this;
  }

  send(): void {}
  close(): void {
    this.readyState = 3;
  }
}

function emit(type: string, data?: unknown, serverId = 'srv'): void {
  FakeWebSocket.latest?.onmessage?.({
    data: JSON.stringify({ type, serverId, timestamp: '2026-01-01T00:00:00Z', data }),
  });
}

function record(gameId: number, snapshots: EconomySnapshot[], reset = false): void {
  emit('server.economy_recorded', { gameId, snapshots, reset });
}

function snapshot(id: number, gameDate = `1950-01-0${id}`): EconomySnapshot {
  return { id, gameDate, recordedAt: '2026-01-01T00:00:00Z', companies: [] };
}

function game(id: number): RecordedGame {
  return { id, firstDate: '', lastDate: '', landscape: '', mapWidth: 1, mapHeight: 1, updatedAt: '' };
}

function response(gameId: number, history: EconomySnapshot[], currentGameId = gameId): EconomyResponse {
  return { companies: [], gameId, currentGameId, games: [game(2), game(1)], history };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const flush = (): Promise<unknown> => vi.advanceTimersByTimeAsync(0);

describe('EconomySession', () => {
  let session: EconomySession;
  let stop: (() => void) | undefined;
  const ids = (): number[] | undefined => session.history?.map((item) => item.id);

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('WebSocket', FakeWebSocket);
    get.mockReset().mockResolvedValue(response(2, [snapshot(1)]));
    ws.connect();
    session = new EconomySession('srv');
  });

  afterEach(() => {
    stop?.();
    stop = undefined;
    ws.disconnect();
    ws.clearEvents();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  async function start(): Promise<void> {
    stop = session.start();
    await flush();
  }

  it('loads on start', async () => {
    stop = session.start();
    expect(session.history).toBeNull();
    expect(session.loading).toBe(true);
    await flush();
    expect(session.loading).toBe(false);
    expect(ids()).toEqual([1]);
    expect(session.selected).toBeNull();
    expect(session.previousGames.map((item) => item.id)).toEqual([1]);
    expect(get).toHaveBeenCalledWith('srv', undefined);
  });

  it('merges what is recorded, replacing known snapshots', async () => {
    await start();
    get.mockClear();
    record(2, [snapshot(1, '1951-01-01'), snapshot(2)]);
    expect(ids()).toEqual([1, 2]);
    expect(session.history?.[0]?.gameDate).toBe('1951-01-01');
    emit('server.economy_recorded', { gameId: 2, snapshots: [snapshot(3)] }, 'other');
    emit('server.economy_recorded', { gameId: '2' });
    expect(ids()).toEqual([1, 2]);
    expect(get).not.toHaveBeenCalled();
  });

  it.each([
    ['reset: true', 2, true],
    ['a new game', 3, false],
  ])('reloads on %s', async (_name, gameId, reset) => {
    await start();
    get.mockClear().mockResolvedValue(response(gameId, [snapshot(7)]));
    record(gameId, [snapshot(7)], reset);
    await flush();
    expect(get).toHaveBeenCalledOnce();
    expect(ids()).toEqual([7]);
  });

  it('reloads on a snapshot of the connection', async () => {
    await start();
    get.mockClear();
    emit('snapshot');
    expect(get).toHaveBeenCalledOnce();
  });

  it('applies what was recorded during the load afterwards', async () => {
    const pending = deferred<EconomyResponse>();
    get.mockReturnValueOnce(pending.promise);
    stop = session.start();
    record(2, [snapshot(2)]);
    expect(session.history).toBeNull();
    pending.resolve(response(2, [snapshot(1)]));
    await flush();
    expect(ids()).toEqual([1, 2]);
    expect(get).toHaveBeenCalledOnce();
  });

  it('keeps only the answer of the latest load', async () => {
    const first = deferred<EconomyResponse>();
    get.mockReturnValueOnce(first.promise);
    stop = session.start();
    await session.load();
    first.resolve(response(2, [snapshot(9)]));
    await flush();
    expect(ids()).toEqual([1]);
    expect(session.loading).toBe(false);
  });

  it('shows a previous game, unchanged by the current one', async () => {
    await start();
    get.mockClear().mockResolvedValue(response(1, [snapshot(5)], 2));
    const selecting = session.select(1);
    expect(session.history).toBeNull();
    await selecting;
    expect(get).toHaveBeenCalledWith('srv', 1);
    expect(session.selected).toBe(1);
    record(2, [snapshot(6)]);
    expect(ids()).toEqual([5]);
    expect(get).toHaveBeenCalledOnce();
  });

  it('falls back to the current game when the selected one was pruned', async () => {
    await start();
    get.mockClear().mockRejectedValueOnce(new ApiError('NOT_FOUND', 'gone', 404));
    await session.select(1);
    expect(get.mock.calls).toEqual([
      ['srv', 1],
      ['srv', undefined],
    ]);
    expect(session.selected).toBeNull();
    expect(ids()).toEqual([1]);
    expect(session.error).toBeNull();
    expect(session.loading).toBe(false);
  });

  it('reports an error and retries with the next record', async () => {
    get.mockRejectedValueOnce(new ApiError('X', 'broken', 500));
    await start();
    expect(session.error).toBe('broken');
    expect(session.history).toBeNull();
    record(2, [snapshot(2)]);
    await flush();
    expect(session.error).toBeNull();
    expect(ids()).toEqual([1]);
  });

  it('does not report an expired session', async () => {
    get.mockRejectedValueOnce(new ApiError('UNAUTHORIZED', 'no', 401));
    await start();
    expect(session.error).toBeNull();
    expect(session.loading).toBe(false);
  });

  it('ignores everything once stopped', async () => {
    const pending = deferred<EconomyResponse>();
    get.mockReturnValueOnce(pending.promise);
    const cleanup = session.start();
    cleanup();
    pending.resolve(response(2, [snapshot(1)]));
    await flush();
    record(3, [snapshot(2)]);
    expect(session.history).toBeNull();
    expect(get).toHaveBeenCalledOnce();
  });
});
