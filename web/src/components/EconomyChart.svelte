<script lang="ts" module>
  /** How long a year of the economy takes in a wallclock game. */
  const ECONOMY_YEAR_MINUTES = 12;
  const ECONOMY_MONTH_MS = 60_000;
</script>

<script lang="ts">
  import ChartLine from '@lucide/svelte/icons/chart-line';
  import { SvelteSet } from 'svelte/reactivity';
  import type { CompanyEconomyPoint, EconomySnapshot, VehicleCounts } from '../lib/api';
  import { formatGameDate, gameDay, niceTicks, spread } from '../lib/chart';
  import { VEHICLE_KINDS, companyName, companyNumber, totalCount } from '../lib/companies';
  import { formatCurrency, formatCurrencyCompact, formatDateTime, formatNumber, formatTime } from '../lib/format';
  import { msg, t } from '../lib/i18n.svelte';
  import { companyColour } from '../lib/openttd-colors';
  import CompanySwatch from './CompanySwatch.svelte';
  import PillGroup from './PillGroup.svelte';

  interface Props {
    /** Oldest first. */
    history: readonly EconomySnapshot[];
    /** Of a wallclock game, see `ConfigSummary`. */
    calendarYearMinutes?: number;
  }

  let { history: recorded, calendarYearMinutes = ECONOMY_YEAR_MINUTES }: Props = $props();

  type Metric =
    | 'value'
    | 'money'
    | 'result'
    | 'income'
    | 'cargo'
    | 'performance'
    | 'vehicles'
    | 'stations';
  type Kind = 'all' | keyof VehicleCounts;
  type Period = 'all' | '10' | '2';

  interface MetricView {
    value: Metric;
    label: string;
    currency: boolean;
    /** What the label does not tell. */
    hint?: string;
  }

  const METRICS: readonly MetricView[] = [
    { value: 'value', label: msg('Company Value'), currency: true },
    { value: 'money', label: msg('Cash'), currency: true },
    {
      value: 'result',
      label: msg('Monthly Result'),
      currency: true,
      hint: msg(
        'How much cash, less the loan, grew or shrank per month, whatever the money was made or spent with.',
      ),
    },
    { value: 'income', label: msg('Annual Income'), currency: true, hint: msg('So far in the current year.') },
    {
      value: 'cargo',
      label: msg('Cargo'),
      currency: false,
      hint: msg('Units delivered in the last finished quarter.'),
    },
    {
      value: 'performance',
      label: msg('Performance'),
      currency: false,
      hint: msg('Rating of the last finished quarter, up to 1,000.'),
    },
    { value: 'vehicles', label: msg('Vehicles'), currency: false },
    { value: 'stations', label: msg('Stations'), currency: false },
  ];
  const PERIODS: readonly { value: Period; label: string }[] = [
    { value: 'all', label: msg('Whole game') },
    { value: '10', label: msg('Last 10 years') },
    { value: '2', label: msg('Last 2 years') },
  ];
  const YEAR = 365.25;
  const MONTH = YEAR / 12;
  /** Months a result is measured over at least: reports may be only a few days apart. */
  const MIN_MONTHS = 0.65;

  interface Series {
    /** The `lifeId`, as company IDs are given again. */
    id: number;
    companyId: number;
    name: string;
    colour: number;
    /** One per snapshot; `null` while the company did not exist. */
    values: (number | null)[];
  }

  const HEIGHT = 280;
  const MARGIN = { top: 12, right: 34, bottom: 26, left: 62 };
  const X_TICK_SPACING = 110;

  let metric = $state<Metric>('value');
  let kind = $state<Kind>('all');
  let period = $state<Period>('all');
  let tableOpen = $state(false);
  let width = $state(0);
  let hoverIndex = $state<number | null>(null);
  let highlighted = $state<number | null>(null);
  const hidden = new SvelteSet<number>();

  /** The metrics in the language of the UI. */
  const metrics = $derived(
    METRICS.map(
      (entry): MetricView => ({ ...entry, label: t(entry.label), hint: entry.hint && t(entry.hint) }),
    ),
  );
  const view = $derived(metrics.find((candidate) => candidate.value === metric) ?? metrics[0]);

  const counted = $derived(metric === 'vehicles' || metric === 'stations' ? metric : null);
  const kinds = $derived<{ value: Kind; label: string }[]>([
    { value: 'all', label: t('All') },
    ...VEHICLE_KINDS.map(({ key, label, station }) => ({
      value: key,
      label: t(metric === 'stations' ? station : label),
    })),
  ]);

  const recordedDays = $derived(recorded.map((snapshot) => gameDay(snapshot.gameDate)));
  const lastDay = $derived(recordedDays.at(-1) ?? 0);
  /** With a calendar too slow to tell the snapshots apart, the wall clock does. */
  const standing = $derived(recordedDays.some((day, index) => day === recordedDays[index - 1]));
  /** Offered once they make a difference. */
  const periods = $derived(
    PERIODS.filter(
      ({ value }) => value === 'all' || lastDay - (recordedDays[0] ?? 0) > Number(value) * YEAR,
    ).map((option) => ({ ...option, label: t(option.label) })),
  );
  /** Index of the first snapshot shown. */
  const start = $derived.by((): number => {
    if (period === 'all' || !periods.some(({ value }) => value === period)) return 0;
    const from = lastDay - Number(period) * YEAR;
    const at = recordedDays.findIndex((day) => day >= from);
    return Math.max(0, Math.min(at, recorded.length - 2));
  });
  const history = $derived(recorded.slice(start));

  /** Months of the economy, which go by the wall clock if the calendar does not. */
  function monthsBetween(earlier: number, later: number): number {
    if (standing) {
      const span = Date.parse(recorded[later].recordedAt) - Date.parse(recorded[earlier].recordedAt);
      return span / ECONOMY_MONTH_MS;
    }
    const months = (recordedDays[later] - recordedDays[earlier]) / MONTH;
    return (months * calendarYearMinutes) / ECONOMY_YEAR_MINUTES;
  }

  /** What a company made per month up to a snapshot, `null` for its first ones. */
  function monthlyResult(points: readonly (CompanyEconomyPoint | null)[], index: number): number | null {
    const point = points[index];
    if (!point) return null;
    for (let earlier = index - 1; earlier >= 0; earlier -= 1) {
      const before = points[earlier];
      if (!before) return null;
      const months = monthsBetween(earlier, index);
      if (months < MIN_MONTHS) continue;
      return Math.round((point.money - point.loan - (before.money - before.loan)) / months);
    }
    return null;
  }

  function read(points: readonly (CompanyEconomyPoint | null)[], index: number): number | null {
    const point = points[index];
    if (!point) return null;
    if (metric === 'result') return monthlyResult(points, index);
    if (metric !== 'vehicles' && metric !== 'stations') return point[metric];
    return kind === 'all' ? totalCount(point[metric]) : point[metric][kind];
  }

  const series = $derived.by((): Series[] => {
    const byLife: Record<number, (CompanyEconomyPoint | null)[]> = {};
    recorded.forEach((snapshot, index) => {
      for (const point of snapshot.companies) {
        (byLife[point.lifeId] ??= recorded.map(() => null))[index] = point;
      }
    });
    return Object.values(byLife)
      .flatMap((points): Series[] => {
        const latest = points.findLast((point, index) => point !== null && index >= start);
        if (!latest) return [];
        return [
          {
            id: latest.lifeId,
            companyId: latest.companyId,
            name: companyName(latest, latest.companyId),
            colour: latest.colour,
            values: history.map((_, index) => read(points, start + index)),
          },
        ];
      })
      .sort((a, b) => a.companyId - b.companyId || a.id - b.id);
  });

  const shown = $derived(series.filter((entry) => !hidden.has(entry.id)));
  const ticks = $derived(
    niceTicks(shown.flatMap((entry) => entry.values.filter((value) => value !== null))),
  );

  const innerWidth = $derived(Math.max(1, width - MARGIN.left - MARGIN.right));
  const innerHeight = HEIGHT - MARGIN.top - MARGIN.bottom;

  const xs = $derived.by((): number[] => {
    const times = standing
      ? history.map((snapshot) => Date.parse(snapshot.recordedAt))
      : recordedDays.slice(start);
    const first = times[0] ?? 0;
    const span = (times.at(-1) ?? 0) - first || 1;
    return times.map((time) => MARGIN.left + ((time - first) / span) * innerWidth);
  });

  function y(value: number): number {
    const low = ticks[0];
    const span = ticks[ticks.length - 1] - low || 1;
    return MARGIN.top + innerHeight - ((value - low) / span) * innerHeight;
  }

  /** Snapshot indices labelled on the time axis, far enough apart not to collide. */
  const xTicks = $derived.by((): number[] => {
    const last = history.length - 1;
    if (last < 1) return [];
    const picked = [0];
    for (let index = 1; index < last; index += 1) {
      const previous = xs[picked[picked.length - 1]];
      if (xs[index] - previous >= X_TICK_SPACING && xs[last] - xs[index] >= X_TICK_SPACING) {
        picked.push(index);
      }
    }
    picked.push(last);
    return picked;
  });
  /** Days are only worth showing while two snapshots share a month. */
  const withDay = $derived(
    new Set(history.map((snapshot) => snapshot.gameDate.slice(0, -3))).size < history.length,
  );

  function dateOf(snapshot: EconomySnapshot): string {
    return standing ? formatDateTime(snapshot.recordedAt) : formatGameDate(snapshot.gameDate);
  }

  function dateTick(snapshot: EconomySnapshot): string {
    return standing ? formatTime(snapshot.recordedAt) : formatGameDate(snapshot.gameDate, withDay);
  }

  /** Tells companies that are gone from those that took their number. */
  function gone(entry: Series): boolean {
    return !recorded.at(-1)?.companies.some((point) => point.lifeId === entry.id);
  }

  function path(values: readonly (number | null)[]): string {
    let drawing = false;
    let result = '';
    values.forEach((value, index) => {
      if (value === null) {
        drawing = false;
        return;
      }
      result += `${drawing ? 'L' : 'M'}${xs[index].toFixed(1)} ${y(value).toFixed(1)}`;
      drawing = true;
    });
    return result;
  }

  /** Points with no neighbour, which a line alone would not show. */
  function isolated(values: readonly (number | null)[]): number[] {
    return values.flatMap((value, index) =>
      value !== null && (values[index - 1] ?? null) === null && (values[index + 1] ?? null) === null
        ? [index]
        : [],
    );
  }

  /** Company numbers at the end of the lines, so colour is not their only name. */
  const endLabels = $derived.by(() => {
    const ending = shown.flatMap((entry) => {
      const value = entry.values.at(-1);
      return value === null || value === undefined
        ? []
        : [{ id: entry.id, companyId: entry.companyId, y: y(value) }];
    });
    const placed = spread(
      ending.map((label) => label.y),
      11,
      MARGIN.top,
      MARGIN.top + innerHeight,
    );
    return ending.map((label, index) => ({ ...label, y: placed[index] }));
  });

  const hover = $derived.by(() => {
    if (hoverIndex === null) return null;
    const snapshot = history[hoverIndex];
    if (!snapshot) return null;
    const index = hoverIndex;
    const rows = shown
      .flatMap((entry) => {
        const value = entry.values[index];
        return value === null ? [] : [{ ...entry, value }];
      })
      .sort((a, b) => b.value - a.value);
    return { index, x: xs[index], date: dateOf(snapshot), rows };
  });

  function format(value: number): string {
    return view.currency ? formatCurrency(value) : formatNumber(value);
  }

  function formatTick(value: number): string {
    return view.currency ? formatCurrencyCompact(value) : formatNumber(value);
  }

  function opacity(id: number): number {
    return highlighted === null || highlighted === id || hidden.has(highlighted) ? 1 : 0.2;
  }

  function track(event: PointerEvent & { currentTarget: SVGSVGElement }): void {
    const x = event.clientX - event.currentTarget.getBoundingClientRect().left;
    let nearest = 0;
    for (let index = 1; index < xs.length; index += 1) {
      if (Math.abs(xs[index] - x) < Math.abs(xs[nearest] - x)) nearest = index;
    }
    hoverIndex = nearest;
  }

  function step(event: KeyboardEvent): void {
    const last = history.length - 1;
    const current = hoverIndex ?? last;
    const targets: Record<string, number | null> = {
      ArrowLeft: Math.max(0, current - 1),
      ArrowRight: Math.min(last, current + 1),
      Home: 0,
      End: last,
      Escape: null,
    };
    if (!(event.key in targets)) return;
    event.preventDefault();
    hoverIndex = targets[event.key];
  }

  function toggle(id: number): void {
    if (hidden.has(id)) hidden.delete(id);
    else hidden.add(id);
  }
</script>

{#if recorded.length < 2}
  <div class="px-4 py-12 text-center text-sm text-subtle">
    <ChartLine class="mx-auto mb-2 size-7 text-faint" />
    <p class="font-medium text-fg-soft">{t('Not enough data for a trend yet')}</p>
    <p class="mx-auto mt-1 max-w-md">
      {recorded.length === 1
        ? t('Snapshots arrive monthly in game while companies exist. The chart appears with the second one (one recorded so far).')
        : t('Snapshots arrive monthly in game while companies exist. The chart appears with the second one.')}
    </p>
  </div>
{:else}
  <div class="space-y-3 p-4 sm:px-5">
    <div class="flex flex-wrap items-center gap-2">
      <PillGroup
        label={t('Metric')}
        variant="segmented"
        options={metrics}
        value={metric}
        onselect={(next) => (metric = next)}
      />
      {#if periods.length > 1}
        <PillGroup
          label={t('Period')}
          variant="segmented"
          options={periods}
          value={periods.some(({ value }) => value === period) ? period : 'all'}
          onselect={(next) => {
            period = next;
            hoverIndex = null;
          }}
        />
      {/if}
    </div>
    {#if counted}
      <PillGroup label={t('Kind')} options={kinds} value={kind} onselect={(next) => (kind = next)} />
    {/if}
    {#if view.hint}
      <p class="text-xs text-subtle">{view.hint}</p>
    {/if}

    <div class="relative min-w-0" bind:clientWidth={width}>
      {#if width > 0}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex (arrow keys move the crosshair) -->
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions (the same, by keyboard and pointer) -->
        <svg
          viewBox="0 0 {width} {HEIGHT}"
          {width}
          height={HEIGHT}
          class="block touch-pan-y select-none"
          role="img"
          aria-label={t(
            '{metric} of each company over game time. Use the arrow keys to read values, or the table below.',
            { metric: view.label },
          )}
          tabindex="0"
          onpointermove={track}
          onpointerdown={track}
          onpointerleave={() => (hoverIndex = null)}
          onkeydown={step}
          onblur={() => (hoverIndex = null)}
        >
          {#each ticks as tick (tick)}
            <line
              x1={MARGIN.left}
              x2={MARGIN.left + innerWidth}
              y1={y(tick)}
              y2={y(tick)}
              class={tick === 0 ? 'stroke-faint' : 'stroke-line'}
              shape-rendering="crispEdges"
            />
            <text x={MARGIN.left - 8} y={y(tick)} dy="0.32em" text-anchor="end" class="fill-subtle font-mono text-[11px]">
              {formatTick(tick)}
            </text>
          {/each}

          {#each xTicks as index, position (index)}
            <text
              x={xs[index]}
              y={HEIGHT - 8}
              text-anchor={position === 0 ? 'start' : position === xTicks.length - 1 ? 'end' : 'middle'}
              class="fill-subtle text-[11px]"
            >
              {dateTick(history[index])}
            </text>
          {/each}

          {#if hover}
            <line
              x1={hover.x}
              x2={hover.x}
              y1={MARGIN.top}
              y2={MARGIN.top + innerHeight}
              class="stroke-subtle"
              stroke-dasharray="3 3"
            />
          {/if}

          {#each shown as entry (entry.id)}
            {@const hex = companyColour(entry.colour).hex}
            <g opacity={opacity(entry.id)}>
              <path
                d={path(entry.values)}
                fill="none"
                stroke={hex}
                stroke-width={highlighted === entry.id ? 3 : 2}
                stroke-linejoin="round"
                stroke-linecap="round"
              />
              {#each isolated(entry.values) as index (index)}
                <circle cx={xs[index]} cy={y(entry.values[index] ?? 0)} r="3" fill={hex} />
              {/each}
            </g>
          {/each}

          {#each endLabels as label (label.id)}
            <text
              x={MARGIN.left + innerWidth + 8}
              y={label.y}
              dy="0.32em"
              opacity={opacity(label.id)}
              class="fill-fg-soft font-mono text-[10px]"
            >
              {companyNumber(label.companyId)}
            </text>
          {/each}

          {#if hover}
            {#each hover.rows as row (row.id)}
              <circle
                cx={hover.x}
                cy={y(row.value)}
                r="4"
                fill={companyColour(row.colour).hex}
                class="stroke-surface"
                stroke-width="2"
              />
            {/each}
          {/if}
        </svg>
      {/if}

      {#if hover}
        <div
          class="pointer-events-none absolute top-2 z-10 w-max max-w-[min(18rem,80%)] rounded-lg border border-line-strong bg-canvas/95 px-3 py-2 text-xs shadow-xl shadow-black/50"
          style:left={hover.x <= width / 2 ? `${hover.x + 12}px` : undefined}
          style:right={hover.x > width / 2 ? `${width - hover.x + 12}px` : undefined}
          aria-live="polite"
        >
          <p class="font-semibold text-fg-strong">{hover.date}</p>
          <p class="mb-1 text-subtle">{view.label}</p>
          <ul class="space-y-0.5">
            {#each hover.rows as row (row.id)}
              <li class="flex items-center gap-2">
                <CompanySwatch colour={row.colour} class="size-2" />
                <span class="min-w-0 flex-1 truncate text-fg-soft">{companyNumber(row.companyId)} {row.name}</span>
                <span class="font-mono text-fg-strong tabular-nums">{format(row.value)}</span>
              </li>
            {:else}
              <li class="text-subtle">{t('No visible company')}</li>
            {/each}
          </ul>
        </div>
      {/if}
    </div>

    <div class="flex flex-wrap items-center gap-1.5" role="group" aria-label={t('Companies shown in the chart')}>
      {#each series as entry (entry.id)}
        {@const visible = !hidden.has(entry.id)}
        <button
          type="button"
          aria-pressed={visible}
          title={visible ? t('Hide from the chart') : t('Show in the chart')}
          class="inline-flex max-w-full items-center gap-1.5 rounded-pill border px-2.5 py-1 text-xs transition-colors {visible
            ? 'border-line-strong bg-raised/60 text-fg hover:border-line-hover'
            : 'border-line text-subtle line-through hover:text-muted'}"
          onclick={() => toggle(entry.id)}
          onpointerenter={() => (highlighted = entry.id)}
          onpointerleave={() => (highlighted = null)}
          onfocus={() => (highlighted = entry.id)}
          onblur={() => (highlighted = null)}
        >
          <CompanySwatch colour={visible ? entry.colour : null} class="size-2" />
          <span class="max-w-48 truncate">{companyNumber(entry.companyId)} {entry.name}</span>
          {#if gone(entry)}<span class="text-subtle">{t('(gone)')}</span>{/if}
        </button>
      {/each}
      {#if shown.length < series.length}
        <button type="button" class="px-1 text-xs text-muted underline underline-offset-2 hover:text-fg-strong" onclick={() => hidden.clear()}>
          {t('Show all')}
        </button>
      {/if}
    </div>

    <details class="text-xs" bind:open={tableOpen}>
      <summary class="w-fit text-muted hover:text-fg-strong">{t('Show as table')}</summary>
      {#if tableOpen}
        <div class="mt-2 max-h-64 overflow-auto rounded-lg border border-line">
          <table class="w-full text-right whitespace-nowrap">
            <caption class="sr-only">{t('{metric} by game date, newest first', { metric: view.label })}</caption>
            <thead class="sticky top-0 bg-surface text-muted">
              <tr>
                <th scope="col" class="px-3 py-1.5 text-left font-medium">{t('Game date')}</th>
                {#each shown as entry (entry.id)}
                  <th scope="col" class="px-3 py-1.5 font-medium">{companyNumber(entry.companyId)} {entry.name}</th>
                {/each}
              </tr>
            </thead>
            <tbody class="divide-y divide-line/70 font-mono tabular-nums">
              {#each history.map((snapshot, index) => ({ snapshot, index })).reverse() as row (row.index)}
                <tr>
                  <th scope="row" class="px-3 py-1 text-left font-normal text-muted">{standing ? dateOf(row.snapshot) : row.snapshot.gameDate}</th>
                  {#each shown as entry (entry.id)}
                    {@const value = entry.values[row.index]}
                    <td class="px-3 py-1 text-fg">{value === null ? '—' : format(value)}</td>
                  {/each}
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </details>
  </div>
{/if}
