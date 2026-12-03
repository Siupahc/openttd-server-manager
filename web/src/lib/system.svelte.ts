/**
 * Shared cache of `GET /api/v1/system/info`. It is fetched on demand and
 * refreshed when the WebSocket reports that the backend came back; never polled.
 */
import { ApiError, checkForUpdate, getSystemInfo, type SystemInfo, type UpdateStatus } from './api';
import { ws } from './ws.svelte';

class SystemStore {
  #info = $state.raw<SystemInfo | null>(null);
  #error = $state.raw<ApiError | null>(null);
  #loading = $state(false);
  #fetchedAt = $state<number | null>(null);
  #requested = false;
  #generation = 0;

  get info(): SystemInfo | null {
    return this.#info;
  }

  get error(): ApiError | null {
    return this.#error;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get fetchedAt(): number | null {
    return this.#fetchedAt;
  }

  /** Fetches the info unless it has already been requested. */
  load(): void {
    if (!this.#requested) void this.refresh();
  }

  /** Forgets the cached info and ignores any request still in flight. */
  reset(): void {
    this.#generation += 1;
    this.#requested = false;
    this.#info = null;
    this.#error = null;
    this.#loading = false;
    this.#fetchedAt = null;
  }

  /** Fetches fresh info. Resolves to `false` if the request failed. */
  async refresh(): Promise<boolean> {
    this.#requested = true;
    const generation = ++this.#generation;
    this.#loading = true;
    try {
      const info = await getSystemInfo();
      if (generation !== this.#generation) return true;
      this.#info = info;
      this.#error = null;
      this.#fetchedAt = Date.now();
      return true;
    } catch (error) {
      if (generation !== this.#generation) return false;
      this.#error =
        error instanceof ApiError ? error : new ApiError('UNKNOWN', String(error), 0, { cause: error });
      return false;
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  /**
   * Asks the manager to look for a newer release now. Rejects with the
   * {@link ApiError} of the request.
   */
  async checkUpdate(): Promise<UpdateStatus> {
    const update = await checkForUpdate();
    if (this.#info) this.#info = { ...this.#info, update };
    // A request in flight may predate the check: ask again.
    if (this.#loading || !this.#info) void this.refresh();
    return update;
  }

  /**
   * Refreshes after a reconnection (the backend may have been restarted or
   * upgraded), or on the first handshake if the initial request failed.
   */
  watch(): () => void {
    let handshakes = 0;
    return ws.on('system.hello', () => {
      handshakes += 1;
      if (this.#requested && (handshakes > 1 || this.#error !== null)) {
        void this.refresh();
      }
    });
  }
}

export const system = new SystemStore();
