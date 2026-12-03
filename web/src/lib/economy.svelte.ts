/**
 * Economic history of one server's game: fetched once, then extended by
 * `server.companies_updated`. The companies themselves live in the servers
 * store. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import { getEconomy, type EconomySnapshot } from './api';
import { isEconomySnapshot } from './companies';
import { errorMessage, isUnauthorized } from './errors';
import { ws } from './ws.svelte';

export const HISTORY_LIMIT = 60;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/**
 * A number growing with a `YYYY-MM-DD` game date. Not a `Date`: OpenTTD's years
 * go far beyond what it can hold.
 */
export function gameDay(gameDate: string): number {
  const [year = 0, month = 1, day = 1] = gameDate.split('-').map(Number);
  return year * 372 + (month - 1) * 31 + (day - 1);
}

/**
 * Replaces the snapshot of the same game date, or appends it. An unknown earlier
 * date means another game is being played, whose history starts over.
 */
function upsert(
  history: readonly EconomySnapshot[],
  snapshot: EconomySnapshot,
): readonly EconomySnapshot[] {
  const at = history.findIndex((candidate) => candidate.gameDate === snapshot.gameDate);
  if (at >= 0) return history.with(at, snapshot);
  const last = history.at(-1);
  if (last && gameDay(snapshot.gameDate) < gameDay(last.gameDate)) return [snapshot];
  return [...history, snapshot].slice(-HISTORY_LIMIT);
}

export class EconomySession {
  readonly serverId: string;

  #history = $state.raw<readonly EconomySnapshot[] | null>(null);
  #loading = $state(false);
  #error = $state<string | null>(null);
  #generation = 0;
  /** Pushed while a load is in flight; `null` stands for an emptied history. */
  #arrivals: (EconomySnapshot | null)[] = [];

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  /** Oldest first, `null` until the first answer. */
  get history(): readonly EconomySnapshot[] | null {
    return this.#history;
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
        ws.on('server.companies_updated', ({ serverId, data }) => {
          if (serverId !== this.serverId || !isRecord(data)) return;
          // The manager sends the latest snapshot whenever it has one.
          if (data.latestSnapshot === undefined || data.latestSnapshot === null) this.#push(null);
          else if (isEconomySnapshot(data.latestSnapshot)) this.#push(data.latestSnapshot);
        }),
        // The history ends with the process.
        ws.on('server.state_changed', ({ serverId, data }) => {
          if (serverId !== this.serverId || !isRecord(data)) return;
          if (data.state === 'stopped' || data.state === 'crashed') this.#push(null);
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

  async load(): Promise<void> {
    const generation = ++this.#generation;
    this.#arrivals = [];
    this.#loading = true;
    try {
      const response = await getEconomy(this.serverId);
      if (generation !== this.#generation) return;
      let history: readonly EconomySnapshot[] = (response.history ?? []).filter(isEconomySnapshot);
      for (const pushed of this.#arrivals) {
        const last = history.at(-1);
        if (pushed === null) history = [];
        // What is older than the answer is already part of it.
        else if (!last || gameDay(pushed.gameDate) >= gameDay(last.gameDate)) {
          history = upsert(history, pushed);
        }
      }
      this.#history = history;
      this.#error = null;
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  #push(snapshot: EconomySnapshot | null): void {
    untrack(() => {
      if (this.#loading) this.#arrivals.push(snapshot);
      const history = this.#history;
      if (history === null) return;
      if (snapshot !== null) this.#history = upsert(history, snapshot);
      else if (history.length > 0) this.#history = [];
    });
  }
}
