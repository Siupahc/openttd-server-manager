import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Company, RuntimeState, ServerView } from './api';
import { servers } from './servers.svelte';
import { ws } from './ws.svelte';

class FakeWebSocket {
  static readonly OPEN = 1;
  static latest: FakeWebSocket | null = null;

  readyState = 0;
  url = '';
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number; reason: string }) => void) | null = null;

  constructor() {
    FakeWebSocket.latest = this;
  }

  send(): void {}
  close(): void {
    this.readyState = 3;
  }
}

function emit(type: string, data?: unknown, serverId?: string): void {
  FakeWebSocket.latest?.onmessage?.({
    data: JSON.stringify({ type, serverId, timestamp: '2026-01-01T00:00:00Z', data }),
  });
}

function runtime(overrides: Partial<RuntimeState> = {}): RuntimeState {
  return {
    state: 'stopped',
    adminConnected: false,
    paused: false,
    pid: 0,
    startedAt: null,
    exitCode: null,
    lastError: '',
    gameDate: '',
    openttdVersion: '',
    mapWidth: 256,
    mapHeight: 256,
    landscape: 'temperate',
    playerCount: 0,
    players: [],
    companies: [],
    metrics: { cpuPercent: 0, memoryBytes: 0 },
    pendingRestart: [],
    ...overrides,
  };
}

function server(id: string, overrides: Partial<ServerView> = {}): ServerView {
  return {
    id,
    name: id,
    description: '',
    gamePort: 3979,
    autoRestart: false,
    autoStart: false,
    startupSave: '',
    loadLatestAutosave: true,
    openttdVersion: '16.0',
    effectiveVersion: '16.0',
    flavor: 'vanilla',
    publicStatus: false,
    adminAccess: false,
    publicHost: '',
    createdAt: '',
    updatedAt: '',
    config: {
      serverGameType: 'local',
      maxClients: 25,
      maxCompanies: 15,
      minActiveClients: 0,
      mapX: 8,
      mapY: 8,
      landscape: 'temperate',
      startingYear: 1950,
      townName: 'english',
      autosave: 'monthly',
      hasServerPassword: false,
      hasRconPassword: false,
    },
    runtime: runtime(),
    ...overrides,
  };
}

const company: Company = {
  id: 0,
  name: 'Acme',
  managerName: 'M',
  colour: 1,
  inauguratedYear: 1950,
  isAI: false,
  quartersOfBankruptcy: 0,
  money: 1,
  loan: 0,
  income: 0,
  deliveredCargo: 0,
  companyValue: 0,
  performance: 0,
  history: [
    { companyValue: 0, performance: 0, deliveredCargo: 0 },
    { companyValue: 0, performance: 0, deliveredCargo: 0 },
  ],
  vehicles: { trains: 0, trucks: 0, buses: 0, planes: 0, ships: 0 },
  stations: { trains: 0, trucks: 0, buses: 0, planes: 0, ships: 0 },
  playerCount: 0,
};

describe('servers store', () => {
  let unwatch: () => void;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('WebSocket', FakeWebSocket);
    unwatch = servers.watch();
    ws.connect();
    const socket = FakeWebSocket.latest;
    if (socket) socket.readyState = FakeWebSocket.OPEN;
    socket?.onopen?.();
    emit('system.hello', {});
    emit('pong');
  });

  afterEach(() => {
    unwatch();
    ws.disconnect();
    ws.clearEvents();
    servers.clear();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const ids = (): string[] => servers.list.map((item) => item.id);

  it('hydrates from the snapshot and drops the servers missing from it', () => {
    expect(servers.hydrated).toBe(false);
    emit('snapshot', { servers: [server('a'), server('b'), { id: 'invalid' }] });
    expect(servers.hydrated).toBe(true);
    expect(ids()).toEqual(['a', 'b']);
    emit('snapshot', { servers: [server('b')] });
    expect(ids()).toEqual(['b']);
    expect(servers.byId('a')).toBeUndefined();
    emit('snapshot', { servers: null });
    expect(ids()).toEqual(['b']);
  });

  it('fills in the null collections of a runtime state', () => {
    const bare = { ...server('a'), runtime: { state: 'stopped', playerCount: 0 } };
    emit('snapshot', { servers: [bare] });
    expect(servers.byId('a')?.runtime).toMatchObject({
      players: [],
      companies: [],
      pendingRestart: [],
      metrics: { cpuPercent: 0, memoryBytes: 0 },
    });
  });

  it('sorts numerically by name, then id, and derives the totals', () => {
    emit('snapshot', {
      servers: [
        server('2', { name: 'Server 10', runtime: runtime({ state: 'running', playerCount: 3 }) }),
        server('1', { name: 'server 2', runtime: runtime({ state: 'running', playerCount: 2 }) }),
        server('b', { name: 'Same' }),
        server('a', { name: 'same' }),
      ],
    });
    expect(ids()).toEqual(['a', 'b', '1', '2']);
    expect(servers.totalCount).toBe(4);
    expect(servers.runningCount).toBe(2);
    expect(servers.totalPlayers).toBe(5);

    emit('server.state_changed', runtime({ state: 'crashed' }), '1');
    expect(servers.runningCount).toBe(1);
    expect(servers.totalPlayers).toBe(3);
  });

  it('applies incremental updates', () => {
    emit('snapshot', { servers: [server('a')] });
    const player = { clientId: 1, name: 'P', companyId: 0, joinDate: '', hostname: '' };
    emit('server.players_updated', { playerCount: 1, players: [player] }, 'a');
    emit('server.companies_updated', { companies: [company, { id: 'bad' }] }, 'a');
    emit('server.date_changed', { gameDate: '1951-02-03' }, 'a');
    emit('server.metrics', { cpuPercent: 12, memoryBytes: 34 }, 'a');
    expect(servers.byId('a')?.runtime).toMatchObject({
      playerCount: 1,
      players: [player],
      companies: [company],
      gameDate: '1951-02-03',
      metrics: { cpuPercent: 12, memoryBytes: 34 },
    });
    emit('server.players_updated', { playerCount: 0, players: null }, 'a');
    expect(servers.byId('a')?.runtime.players).toEqual([]);

    // Unknown servers and malformed payloads change nothing.
    emit('server.date_changed', { gameDate: '2000-01-01' }, 'zzz');
    emit('server.metrics', { cpuPercent: 'x' }, 'a');
    expect(ids()).toEqual(['a']);
    expect(servers.byId('a')?.runtime.metrics.cpuPercent).toBe(12);
  });

  it('creates and deletes servers from events', () => {
    emit('server.created', server('a'));
    emit('server.created', server('b'));
    emit('server.deleted', { id: 'a' });
    emit('server.deleted', undefined, 'b');
    expect(ids()).toEqual([]);
    emit('server.config_changed', server('a'));
    expect(ids()).toEqual([]);
    emit('server.created', server('a'));
    expect(ids()).toEqual(['a']);
  });

  describe('upsert() racing pushed events', () => {
    beforeEach(() => emit('snapshot', { servers: [server('a')] }));

    const stale = (): ServerView => server('a', { name: 'rest', runtime: runtime({ state: 'starting' }) });

    it('takes the response when nothing was pushed meanwhile', () => {
      servers.upsert(stale(), servers.mark());
      expect(servers.byId('a')?.name).toBe('rest');
      expect(servers.byId('a')?.runtime.state).toBe('starting');
    });

    it('keeps the pushed runtime state but takes the rest of the response', () => {
      const since = servers.mark();
      emit('server.state_changed', runtime({ state: 'running' }), 'a');
      servers.upsert(stale(), since);
      expect(servers.byId('a')?.name).toBe('rest');
      expect(servers.byId('a')?.runtime.state).toBe('running');
    });

    it('discards the response after a pushed configuration change', () => {
      const since = servers.mark();
      emit('server.config_changed', server('a', { name: 'pushed' }));
      servers.upsert(stale(), since);
      expect(servers.byId('a')?.name).toBe('pushed');
    });

    it('trusts the response while disconnected', () => {
      const since = servers.mark();
      emit('server.config_changed', server('a', { name: 'pushed' }));
      ws.disconnect();
      expect(servers.stale).toBe(true);
      servers.upsert(stale(), since);
      expect(servers.byId('a')?.name).toBe('rest');
    });

    it('does not resurrect a deleted server', () => {
      const since = servers.mark();
      emit('server.deleted', { id: 'a' });
      servers.upsert(stale(), since);
      servers.upsert(stale());
      expect(ids()).toEqual([]);
    });

    it('ignores a response requested before clear()', () => {
      const since = servers.mark();
      servers.clear();
      expect(servers.hydrated).toBe(false);
      servers.upsert(stale(), since);
      expect(ids()).toEqual([]);
      servers.upsert(stale(), servers.mark());
      expect(ids()).toEqual(['a']);
    });
  });

  it('stops following events once unwatched', () => {
    unwatch();
    emit('snapshot', { servers: [server('a')] });
    expect(ids()).toEqual([]);
  });
});
