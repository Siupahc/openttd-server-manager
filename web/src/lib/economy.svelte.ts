/**
 * Recorded economic history of one server: that of the current game, or of a
 * previous one. Fetched once, then extended by `server.economy_recorded`. The
 * companies themselves live in the servers store. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import { ApiError, getEconomy, type EconomySnapshot, type RecordedGame } from './api';
import { isEconomySnapshot } from './companies';
import { errorMessage, isUnauthorized } from './errors';
import { ws } from './ws.svelte';

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** Replaces the snapshots that are known already and appends the others. */
function merge(
  history: readonly EconomySnapshot[],
  snapshots: readonly EconomySnapshot[],
): readonly EconomySnapshot[] {
  const merged = history.slice();
  for (const snapshot of snapshots) {
    const at = merged.findLastIndex((candidate) => candidate.id === snapshot.id);
    if (at >= 0) merged[at] = snapshot;
    else merged.push(snapshot);
  }
  return merged;
}

export class EconomySession {
  readonly serverId: string;

  #history = $state.raw<readonly EconomySnapshot[] | null>(null);
  #games = $state.raw<readonly RecordedGame[]>([]);
  /** The game being played, or played last; 0 while nothing was recorded of it. */
  #currentId = $state(0);
  #selected = $state<number | null>(null);
  #loading = $state(false);
  #error = $state<string | null>(null);
  /** The game `#history` is about. */
  #shownId = 0;
  #generation = 0;
  /** What was recorded while a load is in flight. */
  #arrivals: unknown[] = [];

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  /** Oldest first, `null` until the first answer. */
  get history(): readonly EconomySnapshot[] | null {
    return this.#history;
  }

  /** Last played first, without the current one. */
  get previousGames(): readonly RecordedGame[] {
    return this.#games.filter((game) => game.id !== this.#currentId);
  }

  /** The previous game being shown, `null` for the current one. */
  get selected(): number | null {
    return this.#selected;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get error(): string | null {
    return this.#error;
  }

  /** Loads the history and follows it. Returns a cleanup function. */
  start(): () => void {
    return untrack(() => {
      const cleanups = [
        ws.on('server.economy_recorded', ({ serverId, data }) => {
          if (serverId === this.serverId) untrack(() => this.#apply(data));
        }),
        ws.on('snapshot', () => void this.load()),
      ];
      void this.load();
      return () => {
        this.#generation += 1;
        for (const cleanup of cleanups) cleanup();
      };
    });
  }

  /** Shows a previous game, or the current one again with `null`. */
  select(gameId: number | null): Promise<void> {
    return untrack(() => {
      this.#selected = gameId;
      this.#history = null;
      return this.load();
    });
  }

  async load(): Promise<void> {
    const generation = ++this.#generation;
    const selected = this.#selected;
    this.#arrivals = [];
    this.#loading = true;
    let retry = false;
    try {
      const response = await getEconomy(this.serverId, selected ?? undefined);
      if (generation !== this.#generation) return;
      this.#games = response.games;
      this.#currentId = response.currentGameId;
      this.#shownId = response.gameId;
      this.#history = response.history.filter(isEconomySnapshot);
      this.#error = null;
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      // Only so many games are kept, the oldest go.
      if (selected !== null && error instanceof ApiError && error.status === 404) {
        this.#selected = null;
        retry = true;
      } else {
        this.#error = errorMessage(error);
      }
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
    if (generation !== this.#generation) return;
    const arrivals = this.#arrivals;
    this.#arrivals = [];
    if (retry) await this.load();
    // Without a history these load it, as they do whenever they are not enough.
    else if (this.#error === null) for (const data of arrivals) this.#apply(data);
  }

  #apply(data: unknown): void {
    if (!isRecord(data) || typeof data.gameId !== 'number' || !Array.isArray(data.snapshots)) return;
    if (this.#loading) {
      this.#arrivals.push(data);
      return;
    }
    const isNew = data.gameId !== this.#currentId;
    this.#currentId = data.gameId;
    if (data.reset === true || isNew || this.#history === null) {
      void this.load();
    } else if (data.gameId === this.#shownId) {
      this.#history = merge(this.#history, data.snapshots.filter(isEconomySnapshot));
    }
  }
}
