/**
 * A REST resource kept current by push events: fetched once, then again whenever
 * one of its events says it changed. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import { errorMessage, isUnauthorized } from './errors';
import { ws } from './ws.svelte';

export interface LiveOptions<T> {
  fetch: () => Promise<T>;
  /** Event types announcing a change. */
  events: readonly string[];
  /** Ignores events of other servers; events about no server in particular count. */
  serverId?: string;
}

export class LiveResource<T> {
  readonly #options: LiveOptions<T>;

  #data = $state.raw<T | null>(null);
  #loading = $state(false);
  #error = $state<string | null>(null);
  /** Bumped by every load and local change, so that only the latest wins. */
  #generation = 0;

  constructor(options: LiveOptions<T>) {
    this.#options = options;
  }

  /** `null` until the first answer. */
  get data(): T | null {
    return this.#data;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get error(): string | null {
    return this.#error;
  }

  /** Loads the resource and follows its changes. Returns a cleanup function. */
  start(): () => void {
    return untrack(() => {
      const { events, serverId } = this.#options;
      const cleanups = [
        ...events.map((type) =>
          ws.on(type, (message) => {
            if (serverId && message.serverId && message.serverId !== serverId) return;
            void this.load();
          }),
        ),
        // Changes may have been missed while the connection was down.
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
    this.#loading = true;
    try {
      const data = await this.#options.fetch();
      if (generation !== this.#generation) return;
      this.#data = data;
      this.#error = null;
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  /** Stores the answer to a change made here. */
  apply(update: (current: T) => T): void {
    untrack(() => {
      if (this.#data === null) return;
      this.#data = update(this.#data);
      // A load in flight may predate the change: ask again.
      if (this.#loading) void this.load();
    });
  }

  /** To be called after a change: without a live connection nothing is pushed. */
  changed(): void {
    if (!untrack(() => ws.isConnected)) void this.load();
  }
}
