/**
 * Server lifecycle actions, shared by every view so that a server never has
 * two requests in flight, however many buttons point at it.
 */
import { untrack } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';
import {
  ApiError,
  deleteServer,
  pauseServer,
  restartServer,
  startServer,
  stopServer,
  unpauseServer,
  type ServerView,
} from './api';
import { msg, t } from './i18n.svelte';
import { servers } from './servers.svelte';
import { toasts } from './toasts.svelte';

export type LifecycleAction = 'start' | 'stop' | 'restart';
export type ServerAction = LifecycleAction | 'delete' | 'pause' | 'unpause';

const REQUESTS: Record<LifecycleAction, (id: string) => Promise<ServerView>> = {
  start: startServer,
  stop: stopServer,
  restart: restartServer,
};

const STILL_WAITING: Record<ServerAction, string> = {
  start: msg('Still waiting to start {name}'),
  stop: msg('Still waiting to stop {name}'),
  restart: msg('Still waiting to restart {name}'),
  delete: msg('Still waiting to delete {name}'),
  pause: msg('Still waiting to pause {name}'),
  unpause: msg('Still waiting to unpause {name}'),
};

const FAILED: Record<ServerAction, string> = {
  start: msg('Could not start {name}'),
  stop: msg('Could not stop {name}'),
  restart: msg('Could not restart {name}'),
  delete: msg('Could not delete {name}'),
  pause: msg('Could not pause {name}'),
  unpause: msg('Could not unpause {name}'),
};

class LifecycleStore {
  readonly #pending = new SvelteMap<string, ServerAction>();

  /** The action currently in flight for a server, if any. */
  pending(id: string): ServerAction | undefined {
    return this.#pending.get(id);
  }

  clear(): void {
    untrack(() => this.#pending.clear());
  }

  run(server: ServerView, action: LifecycleAction): Promise<boolean> {
    return this.#track(server, action, async () => {
      const since = servers.mark();
      servers.upsert(await REQUESTS[action](server.id), since);
    });
  }

  /**
   * Stops or resumes the game clock. The new state arrives on the WebSocket, so
   * there is nothing to merge here.
   */
  setPaused(server: ServerView, paused: boolean): Promise<boolean> {
    return this.#track(server, paused ? 'pause' : 'unpause', async () => {
      await (paused ? pauseServer : unpauseServer)(server.id);
    });
  }

  delete(server: ServerView, force: boolean): Promise<boolean> {
    return this.#track(server, 'delete', async () => {
      await deleteServer(server.id, force);
      servers.remove(server.id);
      toasts.success(t('Server deleted'), server.name);
    });
  }

  async #track(
    server: ServerView,
    action: ServerAction,
    task: () => Promise<void>,
  ): Promise<boolean> {
    if (untrack(() => this.#pending.has(server.id))) return false;
    this.#pending.set(server.id, action);
    try {
      await task();
      return true;
    } catch (error) {
      this.#report(server, action, error);
      return false;
    } finally {
      this.#pending.delete(server.id);
    }
  }

  #report(server: ServerView, action: ServerAction, error: unknown): void {
    // An expired session already sends the user back to the sign in page.
    if (error instanceof ApiError && error.status === 401) return;
    if (error instanceof ApiError && error.code === 'TIMEOUT') {
      toasts.warning(
        t(STILL_WAITING[action], { name: server.name }),
        t('The manager has not answered yet. The status will update on its own.'),
      );
      return;
    }
    toasts.error(
      t(FAILED[action], { name: server.name }),
      error instanceof Error ? error.message : String(error),
    );
  }
}

export const lifecycle = new LifecycleStore();
