/**
 * Activity log of one server, or of all of them: a page is fetched, extended
 * live by `server.activity` and backwards on demand. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import { listActivity, type ActivityEntry } from './api';
import { errorMessage, isUnauthorized } from './errors';
import { msg } from './i18n.svelte';
import { ws } from './ws.svelte';

/** An action group prefix, or empty for everything. */
export type ActivityFilter =
  | ''
  | 'server.'
  | 'player.'
  | 'company.'
  | 'config.'
  | 'save.'
  | 'backup.'
  | 'newgrf.';

/** The labels are marked for translation: pass them to `t()` where they are shown. */
export const ACTIVITY_FILTERS: readonly { value: ActivityFilter; label: string }[] = [
  { value: '', label: msg('All') },
  { value: 'server.', label: msg('Lifecycle') },
  { value: 'player.', label: msg('Players') },
  { value: 'company.', label: msg('Companies') },
  { value: 'config.', label: msg('Config') },
  { value: 'save.', label: msg('Saves') },
  { value: 'backup.', label: msg('Backups') },
  { value: 'newgrf.', label: msg('NewGRFs') },
];

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isActivityEntry(value: unknown): value is ActivityEntry {
  return (
    isRecord(value) &&
    typeof value.id === 'number' &&
    typeof value.serverId === 'string' &&
    typeof value.actor === 'string' &&
    typeof value.action === 'string' &&
    typeof value.summary === 'string' &&
    typeof value.createdAt === 'string'
  );
}

/** Newest first, without repetitions. */
function merge(...lists: (readonly ActivityEntry[])[]): ActivityEntry[] {
  const byId = new Map<number, ActivityEntry>();
  for (const list of lists) for (const entry of list) byId.set(entry.id, entry);
  return [...byId.values()].sort((a, b) => b.id - a.id);
}

export interface ActivityOptions {
  /** `null` follows every server. */
  serverId: string | null;
  pageSize: number;
  /** Keeps only the newest page until older entries are asked for. */
  capped?: boolean;
}

export class ActivitySession {
  readonly #serverId: string | null;
  readonly #pageSize: number;
  readonly #capped: boolean;

  #entries = $state.raw<readonly ActivityEntry[] | null>(null);
  #filter = $state<ActivityFilter>('');
  #hasMore = $state(false);
  #loading = $state(false);
  #loadingOlder = $state(false);
  #error = $state<string | null>(null);
  /** Whether older pages were added to the newest one. */
  #paged = false;
  /** Bumped whenever the list is rebuilt, which voids requests in flight. */
  #generation = 0;
  #request = 0;
  /** Pushed while a load is in flight; merged into its answer. */
  #arrivals: ActivityEntry[] = [];

  constructor(options: ActivityOptions) {
    this.#serverId = options.serverId;
    this.#pageSize = options.pageSize;
    this.#capped = options.capped ?? false;
  }

  /** Newest first, `null` until the first answer. */
  get entries(): readonly ActivityEntry[] | null {
    return this.#entries;
  }

  get filter(): ActivityFilter {
    return this.#filter;
  }

  get hasMore(): boolean {
    return this.#hasMore;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get loadingOlder(): boolean {
    return this.#loadingOlder;
  }

  get error(): string | null {
    return this.#error;
  }

  /** Loads the newest page and follows the log. Returns a cleanup function. */
  start(): () => void {
    return untrack(() => {
      const cleanups = [
        ws.on('server.activity', ({ data }) => {
          if (isActivityEntry(data) && this.#matches(data)) this.#receive(data);
        }),
        ws.on('snapshot', () => void this.load()),
      ];
      void this.load();
      return () => {
        this.#generation += 1;
        this.#request += 1;
        for (const cleanup of cleanups) cleanup();
      };
    });
  }

  select(filter: ActivityFilter): void {
    if (filter === this.#filter) return;
    this.#filter = filter;
    this.#generation += 1;
    this.#paged = false;
    this.#entries = null;
    this.#hasMore = false;
    this.#loadingOlder = false;
    this.#error = null;
    void this.load();
  }

  /** Fetches the newest page, keeping older ones while they still connect. */
  async load(): Promise<void> {
    const request = ++this.#request;
    const filter = untrack(() => this.#filter);
    this.#arrivals = [];
    this.#loading = true;
    try {
      const page = await this.#fetch(filter);
      if (request !== this.#request) return;
      const current = untrack(() => this.#entries) ?? [];
      const known = new Set(current.map((entry) => entry.id));
      // Without any overlap, entries are missing in between: start over.
      const connected = page.length === this.#pageSize && page.some((entry) => known.has(entry.id));
      if (!connected) {
        this.#generation += 1;
        this.#paged = false;
        this.#loadingOlder = false;
        this.#hasMore = page.length === this.#pageSize;
      }
      this.#entries = this.#trim(merge(connected ? current : [], page, this.#arrivals));
      this.#error = null;
    } catch (error) {
      if (request !== this.#request || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (request === this.#request) this.#loading = false;
    }
  }

  async loadOlder(): Promise<void> {
    const oldest = this.#entries?.at(-1);
    if (!oldest || this.#loadingOlder) return;
    const generation = this.#generation;
    this.#loadingOlder = true;
    try {
      const page = await this.#fetch(this.#filter, oldest.id);
      if (generation !== this.#generation) return;
      this.#paged = true;
      this.#entries = merge(this.#entries ?? [], page);
      this.#hasMore = page.length === this.#pageSize;
      this.#error = null;
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loadingOlder = false;
    }
  }

  async #fetch(filter: ActivityFilter, beforeId?: number): Promise<ActivityEntry[]> {
    const { entries } = await listActivity(this.#serverId, {
      action: filter || undefined,
      beforeId,
      limit: this.#pageSize,
    });
    return (entries ?? []).filter(isActivityEntry);
  }

  #matches(entry: ActivityEntry): boolean {
    if (this.#serverId !== null && entry.serverId !== this.#serverId) return false;
    return entry.action.startsWith(untrack(() => this.#filter));
  }

  #receive(entry: ActivityEntry): void {
    untrack(() => {
      if (this.#loading) this.#arrivals.push(entry);
      if (this.#entries !== null) this.#entries = this.#trim(merge(this.#entries, [entry]));
    });
  }

  #trim(entries: ActivityEntry[]): ActivityEntry[] {
    if (!this.#capped || this.#paged || entries.length <= this.#pageSize) return entries;
    this.#hasMore = true;
    return entries.slice(0, this.#pageSize);
  }
}
