/**
 * Live view of the managed servers. The WebSocket `snapshot` and the push
 * events that follow it are the source of truth; nothing is ever polled.
 */
import { untrack } from 'svelte';
import { SvelteMap, SvelteSet } from 'svelte/reactivity';
import type { Player, RuntimeState, ServerMetrics, ServerView } from './api';
import { isCompany } from './companies';
import { ws, type ServerMessage } from './ws.svelte';

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isRuntimeState(value: unknown): value is RuntimeState {
  return isRecord(value) && typeof value.state === 'string';
}

function isServerView(value: unknown): value is ServerView {
  return (
    isRecord(value) &&
    typeof value.id === 'string' &&
    typeof value.name === 'string' &&
    isRecord(value.config) &&
    isRuntimeState(value.runtime)
  );
}

function isMetrics(value: unknown): value is ServerMetrics {
  return (
    isRecord(value) &&
    typeof value.cpuPercent === 'number' &&
    typeof value.memoryBytes === 'number'
  );
}

function isPlayersData(value: unknown): value is { playerCount: number; players: Player[] | null } {
  return (
    isRecord(value) &&
    typeof value.playerCount === 'number' &&
    (value.players === null || Array.isArray(value.players))
  );
}

function normalizeRuntime(runtime: RuntimeState): RuntimeState {
  return {
    ...runtime,
    players: runtime.players ?? [],
    companies: runtime.companies ?? [],
    metrics: runtime.metrics ?? { cpuPercent: 0, memoryBytes: 0 },
    pendingRestart: runtime.pendingRestart ?? [],
  };
}

function normalize(server: ServerView): ServerView {
  return { ...server, runtime: normalizeRuntime(server.runtime) };
}

const collator = new Intl.Collator('en', { numeric: true, sensitivity: 'base' });

class ServersStore {
  readonly #items = new SvelteMap<string, ServerView>();
  /** Deleted ids, so that a late REST response cannot bring a server back. */
  readonly #deleted = new SvelteSet<string>();
  /** Sequence number of the last full runtime state pushed for each server. */
  readonly #runtimeSeq = new Map<string, number>();
  /** Sequence number of the last configuration change pushed for each server. */
  readonly #configSeq = new Map<string, number>();
  #seq = 0;
  #clearedSeq = 0;
  #hydrated = $state(false);

  readonly #list = $derived(
    [...this.#items.values()].sort(
      (a, b) => collator.compare(a.name, b.name) || collator.compare(a.id, b.id),
    ),
  );
  readonly #runningCount = $derived(
    this.#list.filter((server) => server.runtime.state === 'running').length,
  );
  readonly #totalPlayers = $derived(
    this.#list.reduce((total, server) => total + server.runtime.playerCount, 0),
  );

  /** All servers, sorted by name. */
  get list(): readonly ServerView[] {
    return this.#list;
  }

  get totalCount(): number {
    return this.#list.length;
  }

  get runningCount(): number {
    return this.#runningCount;
  }

  get totalPlayers(): number {
    return this.#totalPlayers;
  }

  /** Whether the initial snapshot has been received. */
  get hydrated(): boolean {
    return this.#hydrated;
  }

  /** Whether the connection is down, so that the states are only the last known ones. */
  get stale(): boolean {
    return this.#hydrated && !ws.isConnected;
  }

  byId(id: string): ServerView | undefined {
    return this.#items.get(id);
  }

  /** Marks the start of a REST request whose response will be {@link upsert}ed. */
  mark(): number {
    return ++this.#seq;
  }

  /**
   * Stores a server returned by the REST API. With `since` (see {@link mark}),
   * whatever was pushed while the request was in flight wins over the response,
   * which may be older.
   */
  upsert(server: ServerView, since?: number): void {
    untrack(() => {
      if (since !== undefined && since < this.#clearedSeq) return;
      if (this.#deleted.has(server.id)) return;
      const next = normalize(server);
      const current = this.#items.get(server.id);
      const configured = this.#configSeq.get(server.id) ?? 0;
      // A pushed configuration change carries the whole view.
      if (current && since !== undefined && configured > since && ws.isConnected) return;
      const pushed = this.#runtimeSeq.get(server.id) ?? 0;
      if (current && since !== undefined && pushed > since && ws.isConnected) {
        next.runtime = current.runtime;
      }
      this.#items.set(next.id, next);
    });
  }

  remove(id: string): void {
    untrack(() => {
      this.#deleted.add(id);
      this.#runtimeSeq.delete(id);
      this.#configSeq.delete(id);
      this.#items.delete(id);
    });
  }

  /** Forgets everything, including responses still in flight. */
  clear(): void {
    untrack(() => {
      this.#clearedSeq = ++this.#seq;
      this.#items.clear();
      this.#deleted.clear();
      this.#runtimeSeq.clear();
      this.#configSeq.clear();
      this.#hydrated = false;
    });
  }

  /** Applies WebSocket events to the store. Returns a cleanup function. */
  watch(): () => void {
    const cleanups = [
      ws.on('snapshot', ({ data }) => this.#applySnapshot(data)),
      ws.on('server.created', ({ data }) => {
        if (!isServerView(data)) return;
        this.#deleted.delete(data.id);
        this.#runtimeSeq.set(data.id, ++this.#seq);
        this.#items.set(data.id, normalize(data));
      }),
      ws.on('server.config_changed', ({ data }) => {
        if (!isServerView(data) || this.#deleted.has(data.id)) return;
        const seq = ++this.#seq;
        this.#runtimeSeq.set(data.id, seq);
        this.#configSeq.set(data.id, seq);
        this.#items.set(data.id, normalize(data));
      }),
      ws.on('server.deleted', ({ serverId, data }) => {
        const id = isRecord(data) && typeof data.id === 'string' ? data.id : serverId;
        if (id) this.remove(id);
      }),
      ws.on('server.state_changed', (message) => {
        const { serverId, data } = message;
        if (!serverId || !isRuntimeState(data)) return;
        this.#runtimeSeq.set(serverId, ++this.#seq);
        this.#patch(message, () => normalizeRuntime(data));
      }),
      ws.on('server.players_updated', (message) => {
        const { data } = message;
        if (!isPlayersData(data)) return;
        this.#patch(message, (runtime) => ({
          ...runtime,
          playerCount: data.playerCount,
          players: data.players ?? [],
        }));
      }),
      ws.on('server.companies_updated', (message) => {
        const { data } = message;
        if (!isRecord(data) || !Array.isArray(data.companies)) return;
        const companies = data.companies.filter(isCompany);
        this.#patch(message, (runtime) => ({ ...runtime, companies }));
      }),
      ws.on('server.date_changed', (message) => {
        const { data } = message;
        if (!isRecord(data) || typeof data.gameDate !== 'string') return;
        const { gameDate } = data;
        this.#patch(message, (runtime) => ({ ...runtime, gameDate }));
      }),
      ws.on('server.metrics', (message) => {
        const { data } = message;
        if (!isMetrics(data)) return;
        this.#patch(message, (runtime) => ({ ...runtime, metrics: data }));
      }),
    ];
    return () => {
      for (const cleanup of cleanups) cleanup();
    };
  }

  #applySnapshot(data: unknown): void {
    if (!isRecord(data) || !Array.isArray(data.servers)) return;
    const incoming = data.servers.filter(isServerView);
    const present = new Set(incoming.map((server) => server.id));
    for (const id of [...this.#items.keys()]) {
      if (!present.has(id)) this.#items.delete(id);
    }
    this.#deleted.clear();
    const seq = ++this.#seq;
    for (const server of incoming) {
      this.#runtimeSeq.set(server.id, seq);
      this.#items.set(server.id, normalize(server));
    }
    this.#hydrated = true;
  }

  #patch(message: ServerMessage, update: (runtime: RuntimeState) => RuntimeState): void {
    const current = message.serverId ? this.#items.get(message.serverId) : undefined;
    if (current) this.#items.set(current.id, { ...current, runtime: update(current.runtime) });
  }
}

export const servers = new ServersStore();
