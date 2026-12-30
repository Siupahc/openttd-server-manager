/**
 * What the players of one server build, over a time range. Fetched when it comes
 * into view, and again after `server.build_activity` told that there is more,
 * though not each time. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import {
  getBuildActivity,
  type ActivityRange,
  type BuildActivity,
  type CategoryCounts,
  type CommandCategory,
} from './api';
import { errorMessage, isUnauthorized } from './errors';
import { msg } from './i18n.svelte';
import { ws } from './ws.svelte';

/** The labels are marked for translation: pass them to `t()` where they are shown. */
export const RANGES: readonly { value: ActivityRange; label: string }[] = [
  { value: '1h', label: msg('1 hour') },
  { value: '24h', label: msg('24 hours') },
  { value: '7d', label: msg('7 days') },
  { value: '30d', label: msg('30 days') },
];

/**
 * In the order they are stacked, which the chart colours are made for. The labels
 * are marked for translation: pass them to `t()` where they are shown.
 */
export const CATEGORIES: readonly { key: CommandCategory; label: string; fill: string; dot: string }[] = [
  { key: 'build', label: msg('Construction'), fill: 'fill-chart-1', dot: 'bg-chart-1' },
  { key: 'vehicles', label: msg('Vehicles'), fill: 'fill-chart-2', dot: 'bg-chart-2' },
  { key: 'orders', label: msg('Orders'), fill: 'fill-chart-3', dot: 'bg-chart-3' },
  { key: 'landscape', label: msg('Landscaping'), fill: 'fill-chart-4', dot: 'bg-chart-4' },
  { key: 'demolish', label: msg('Demolition'), fill: 'fill-chart-5', dot: 'bg-chart-5' },
  { key: 'other', label: msg('Other'), fill: 'fill-chart-rest', dot: 'bg-chart-rest' },
];

export function countActions(counts: CategoryCounts): number {
  return CATEGORIES.reduce((total, { key }) => total + (counts[key] ?? 0), 0);
}

/** How long after an answer the next one may be asked for: one bar changes in minutes or hours. */
const REFRESH_MS: Record<ActivityRange, number> = {
  '1h': 5_000,
  '24h': 30_000,
  '7d': 60_000,
  '30d': 60_000,
};

export class BuildActivitySession {
  readonly serverId: string;

  #range = $state<ActivityRange>('24h');
  #data = $state.raw<BuildActivity | null>(null);
  #loading = $state(false);
  #error = $state<string | null>(null);
  #active = false;
  #generation = 0;
  #loadedAt = 0;
  #timer: ReturnType<typeof setTimeout> | undefined;

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  get range(): ActivityRange {
    return this.#range;
  }

  /** `null` until the first answer. May be of the previous range while loading. */
  get data(): BuildActivity | null {
    return this.#data;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get error(): string | null {
    return this.#error;
  }

  /** Follows the server while it is in view. Returns a cleanup function. */
  start(): () => void {
    const cleanups = [
      ws.on('server.build_activity', ({ serverId }) => {
        if (serverId === this.serverId) this.#refreshSoon();
      }),
      ws.on('snapshot', () => {
        if (this.#active) void this.load();
      }),
    ];
    return () => {
      this.#active = false;
      this.#generation += 1;
      this.#cancelRefresh();
      for (const cleanup of cleanups) cleanup();
    };
  }

  /** Tells whether it is in view. */
  setActive(active: boolean): void {
    untrack(() => {
      if (active === this.#active) return;
      this.#active = active;
      if (active) void this.load();
      else this.#cancelRefresh();
    });
  }

  setRange(range: ActivityRange): void {
    untrack(() => {
      if (range === this.#range) return;
      this.#range = range;
      void this.load();
    });
  }

  async load(): Promise<void> {
    const generation = ++this.#generation;
    this.#cancelRefresh();
    this.#loading = true;
    try {
      const data = await getBuildActivity(this.serverId, this.#range);
      if (generation !== this.#generation) return;
      this.#data = data;
      this.#error = null;
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (generation === this.#generation) {
        this.#loading = false;
        this.#loadedAt = Date.now();
      }
    }
  }

  #refreshSoon(): void {
    if (!this.#active || this.#timer !== undefined) return;
    const since = this.#loading ? 0 : Date.now() - this.#loadedAt;
    this.#timer = setTimeout(
      () => void this.load(),
      Math.max(0, REFRESH_MS[this.#range] - since),
    );
  }

  #cancelRefresh(): void {
    clearTimeout(this.#timer);
    this.#timer = undefined;
  }
}
