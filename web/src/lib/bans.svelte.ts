/**
 * Live ban list of one server, running or not: fetched once, then kept current
 * by `server.bans_changed`. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import { addBan, listBans, removeBan } from './api';
import { errorMessage, isUnauthorized } from './errors';
import { utf8Length } from './format';
import { t } from './i18n.svelte';
import { ws } from './ws.svelte';

export const MAX_REASON_BYTES = 120;

/** Checks a kick or ban reason. Mirrors the manager's rules, which remain the authority. */
export function checkReason(reason: string): string | undefined {
  const trimmed = reason.trim();
  if (utf8Length(trimmed) > MAX_REASON_BYTES) return t('Use at most {limit} bytes.', { limit: MAX_REASON_BYTES });
  if (/\p{Cc}/u.test(trimmed)) return t('The reason must not contain control characters.');
  return trimmed.endsWith('\\') ? t('The reason must not end with a backslash.') : undefined;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function entries(value: readonly unknown[]): string[] {
  return value.filter((entry): entry is string => typeof entry === 'string');
}

export class BansSession {
  readonly serverId: string;

  #bans = $state.raw<readonly string[] | null>(null);
  #loading = $state(false);
  #error = $state<string | null>(null);
  /** Bumped by every load and push, so that only the latest wins. */
  #generation = 0;
  /** Counts pushes, which are newer than any answer to an earlier request. */
  #pushes = 0;

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  /** `null` until the first answer. */
  get bans(): readonly string[] | null {
    return this.#bans;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get error(): string | null {
    return this.#error;
  }

  /** Loads the list and follows its changes. Returns a cleanup function. */
  start(): () => void {
    return untrack(() => {
      const cleanups = [
        ws.on('server.bans_changed', ({ serverId, data }) => {
          if (serverId !== this.serverId || !isRecord(data) || !Array.isArray(data.bans)) return;
          this.#pushes += 1;
          this.#apply(entries(data.bans));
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
    this.#loading = true;
    try {
      const { bans } = await listBans(this.serverId);
      if (generation !== this.#generation) return;
      this.#apply(bans ?? []);
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  /** Throws {@link import('./api').ApiError}. */
  async add(ip: string, reason?: string): Promise<void> {
    await this.#change(() => addBan(this.serverId, ip, reason));
  }

  /** Throws {@link import('./api').ApiError}. */
  async remove(ip: string): Promise<void> {
    await this.#change(() => removeBan(this.serverId, ip));
  }

  async #change(request: () => Promise<{ bans: string[] }>): Promise<void> {
    const pushes = this.#pushes;
    const { bans } = await request();
    if (pushes === this.#pushes) this.#apply(bans ?? []);
  }

  #apply(bans: readonly string[]): void {
    this.#generation += 1;
    this.#bans = bans;
    this.#loading = false;
    this.#error = null;
  }
}
