<script lang="ts">
  import ChartLine from '@lucide/svelte/icons/chart-line';
  import { SvelteSet } from 'svelte/reactivity';
  import type { CompanyEconomyPoint, EconomySnapshot } from '../lib/api';
  import { formatGameDate, niceTicks, spread } from '../lib/chart';
  import { companyName, companyNumber } from '../lib/companies';
  import { gameDay } from '../lib/economy.svelte';
  import { formatCurrency, formatCurrencyCompact, formatNumber } from '../lib/format';
  import { companyColour } from '../lib/openttd-colors';
  import CompanySwatch from './CompanySwatch.svelte';
  import PillGroup from './PillGroup.svelte';

  /** Oldest first. */
  let { history }: { history: readonly EconomySnapshot[] } = $props();

  type Metric = 'value' | 'money' | 'income' | 'performance' | 'vehicles';

  interface MetricView {
    value: Metric;
    label: string;
    currency: boolean;
  }

  const METRICS: readonly MetricView[] = [
    { value: 'value', label: 'Company Value', currency: true },
    { value: 'money', label: 'Cash', currency: true },
    { value: 'income', label: 'Annual Income', currency: true },
    { value: 'performance', label: 'Performance', currency: false },
    { value: 'vehicles', label: 'Vehicles', currency: false },
  ];

  interface Series {
    id: number;
    name: string;
    colour: number;
    /** One per snapshot; `null` while the company did not exist. */
    values: (number | null)[];
  }

  const HEIGHT = 280;
  const MARGIN = { top: 12, right: 34, bottom: 26, left: 62 };
  const X_TICK_SPACING = 110;

  let metric = $state<Metric>('value');
  let width = $state(0);
  let hoverIndex = $state<number | null>(null);
  let highlighted = $state<number | null>(null);
  const hidden = new SvelteSet<number>();

  const view = $derived(METRICS.find((candidate) => candidate.value === metric) ?? METRICS[0]);

  const series = $derived.by((): Series[] => {
    const byId: Record<number, Series> = {};
    history.forEach((snapshot, index) => {
      for (const point of snapshot.companies) {
        const entry = (byId[point.companyId] ??= {
          id: point.companyId,
          name: '',
          colour: point.colour,
          values: history.map(() => null),
        });
        entry.name = companyName(point, point.companyId);
        entry.colour = point.colour;
        entry.values[index] = point[metric satisfies keyof CompanyEconomyPoint];
      }
    });
    return Object.values(byId).sort((a, b) => a.id - b.id);
  });

  const shown = $derived(series.filter((entry) => !hidden.has(entry.id)));
  const ticks = $derived(
    niceTicks(
      shown.flatMap((entry) => entry.values.filter((value) => value !== null)),
      !view.currency,
    ),
  );

  const innerWidth = $derived(Math.max(1, width - MARGIN.left - MARGIN.right));
  const innerHeight = HEIGHT - MARGIN.top - MARGIN.bottom;

  const xs = $derived.by((): number[] => {
    const days = history.map((snapshot) => gameDay(snapshot.gameDate));
    const first = days[0] ?? 0;
    const span = (days.at(-1) ?? 0) - first || 1;
    return days.map((day) => MARGIN.left + ((day - first) / span) * innerWidth);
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
      return value === null || value === undefined ? [] : [{ id: entry.id, y: y(value) }];
    });
    const placed = spread(
      ending.map((label) => label.y),
      11,
      MARGIN.top,
      MARGIN.top + innerHeight,
    );
    return ending.map((label, index) => ({ id: label.id, y: placed[index] }));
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
    return { index, x: xs[index], date: snapshot.gameDate, rows };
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

{#if history.length < 2}
  <div class="px-4 py-12 text-center text-sm text-zinc-500">
    <ChartLine class="mx-auto mb-2 size-7 text-zinc-700" />
    <p class="font-medium text-zinc-300">Not enough data for a trend yet</p>
    <p class="mx-auto mt-1 max-w-md">
      Snapshots arrive monthly in game while companies exist. The chart appears with the second one{history.length ===
      1
        ? ' (one recorded so far)'
        : ''}.
    </p>
  </div>
{:else}
  <div class="space-y-3 p-4 sm:px-5">
    <PillGroup
      label="Metric"
      variant="segmented"
      options={METRICS}
      value={metric}
      onselect={(next) => (metric = next)}
    />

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
          aria-label="{view.label} of each company over game time. Use the arrow keys to read values, or the table below."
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
              class={tick === 0 ? 'stroke-zinc-600' : 'stroke-zinc-800'}
              shape-rendering="crispEdges"
            />
            <text x={MARGIN.left - 8} y={y(tick)} dy="0.32em" text-anchor="end" class="fill-zinc-500 font-mono text-[11px]">
              {formatTick(tick)}
            </text>
          {/each}

          {#each xTicks as index, position (index)}
            <text
              x={xs[index]}
              y={HEIGHT - 8}
              text-anchor={position === 0 ? 'start' : position === xTicks.length - 1 ? 'end' : 'middle'}
              class="fill-zinc-500 text-[11px]"
            >
              {formatGameDate(history[index].gameDate, withDay)}
            </text>
          {/each}

          {#if hover}
            <line
              x1={hover.x}
              x2={hover.x}
              y1={MARGIN.top}
              y2={MARGIN.top + innerHeight}
              class="stroke-zinc-500"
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
              class="fill-zinc-300 font-mono text-[10px]"
            >
              {companyNumber(label.id)}
            </text>
          {/each}

          {#if hover}
            {#each hover.rows as row (row.id)}
              <circle
                cx={hover.x}
                cy={y(row.value)}
                r="4"
                fill={companyColour(row.colour).hex}
                class="stroke-zinc-900"
                stroke-width="2"
              />
            {/each}
          {/if}
        </svg>
      {/if}

      {#if hover}
        <div
          class="pointer-events-none absolute top-2 z-10 w-max max-w-[min(18rem,80%)] rounded-lg border border-zinc-700 bg-zinc-950/95 px-3 py-2 text-xs shadow-xl shadow-black/50"
          style:left={hover.x <= width / 2 ? `${hover.x + 12}px` : undefined}
          style:right={hover.x > width / 2 ? `${width - hover.x + 12}px` : undefined}
          aria-live="polite"
        >
          <p class="font-semibold text-zinc-100">{formatGameDate(hover.date)}</p>
          <p class="mb-1 text-zinc-500">{view.label}</p>
          <ul class="space-y-0.5">
            {#each hover.rows as row (row.id)}
              <li class="flex items-center gap-2">
                <CompanySwatch colour={row.colour} class="size-2" />
                <span class="min-w-0 flex-1 truncate text-zinc-300">{companyNumber(row.id)} {row.name}</span>
                <span class="font-mono text-zinc-100 tabular-nums">{format(row.value)}</span>
              </li>
            {:else}
              <li class="text-zinc-500">No visible company</li>
            {/each}
          </ul>
        </div>
      {/if}
    </div>

    <div class="flex flex-wrap items-center gap-1.5" role="group" aria-label="Companies shown in the chart">
      {#each series as entry (entry.id)}
        {@const visible = !hidden.has(entry.id)}
        <button
          type="button"
          aria-pressed={visible}
          title={visible ? 'Hide from the chart' : 'Show in the chart'}
          class="inline-flex max-w-full items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs transition-colors {visible
            ? 'border-zinc-700 bg-zinc-800/60 text-zinc-200 hover:border-zinc-500'
            : 'border-zinc-800 text-zinc-600 line-through hover:text-zinc-400'}"
          onclick={() => toggle(entry.id)}
          onpointerenter={() => (highlighted = entry.id)}
          onpointerleave={() => (highlighted = null)}
          onfocus={() => (highlighted = entry.id)}
          onblur={() => (highlighted = null)}
        >
          <CompanySwatch colour={visible ? entry.colour : null} class="size-2" />
          <span class="max-w-48 truncate">{companyNumber(entry.id)} {entry.name}</span>
        </button>
      {/each}
      {#if shown.length < series.length}
        <button type="button" class="px-1 text-xs text-zinc-400 underline underline-offset-2 hover:text-zinc-100" onclick={() => hidden.clear()}>
          Show all
        </button>
      {/if}
    </div>

    <details class="text-xs">
      <summary class="w-fit text-zinc-400 hover:text-zinc-100">Show as table</summary>
      <div class="mt-2 max-h-64 overflow-auto rounded-lg border border-zinc-800">
        <table class="w-full text-right whitespace-nowrap">
          <caption class="sr-only">{view.label} by game date, newest first</caption>
          <thead class="sticky top-0 bg-zinc-900 text-zinc-400">
            <tr>
              <th scope="col" class="px-3 py-1.5 text-left font-medium">Game date</th>
              {#each shown as entry (entry.id)}
                <th scope="col" class="px-3 py-1.5 font-medium">{companyNumber(entry.id)} {entry.name}</th>
              {/each}
            </tr>
          </thead>
          <tbody class="divide-y divide-zinc-800/70 font-mono tabular-nums">
            {#each history.map((snapshot, index) => ({ snapshot, index })).reverse() as row (row.index)}
              <tr>
                <th scope="row" class="px-3 py-1 text-left font-normal text-zinc-400">{row.snapshot.gameDate}</th>
                {#each shown as entry (entry.id)}
                  {@const value = entry.values[row.index]}
                  <td class="px-3 py-1 text-zinc-200">{value === null ? '—' : format(value)}</td>
                {/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </details>
  </div>
{/if}
