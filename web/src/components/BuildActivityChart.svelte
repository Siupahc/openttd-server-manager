<script lang="ts">
  import type { BuildActivity, CommandCategory } from '../lib/api';
  import { CATEGORIES } from '../lib/build-activity.svelte';
  import { niceTicks } from '../lib/chart';
  import { formatNumber } from '../lib/format';
  import { i18n, t, tn } from '../lib/i18n.svelte';

  interface Props {
    data: BuildActivity;
    /** Those of `data` to show. */
    buckets: BuildActivity['buckets'];
    /** The player they are of, `null` for all. */
    subject: string | null;
  }

  let { data, buckets, subject }: Props = $props();

  interface Bar {
    index: number;
    total: number;
    counts: Record<CommandCategory, number>;
  }

  const HEIGHT = 220;
  const MARGIN = { top: 10, right: 8, bottom: 26, left: 44 };
  /** Narrower slots are joined, such as on phones. */
  const MIN_SLOT = 6;
  const MAX_BAR = 24;
  const X_TICK_SPACING = 96;

  /** The date formats of the axis and the tooltip, in the language of the UI. */
  const formats = $derived({
    timeOnly: new Intl.DateTimeFormat(i18n.tag, { hour: '2-digit', minute: '2-digit' }),
    dayOnly: new Intl.DateTimeFormat(i18n.tag, { day: 'numeric', month: 'short' }),
    dayAndTime: new Intl.DateTimeFormat(i18n.tag, {
      day: 'numeric',
      month: 'short',
      hour: '2-digit',
      minute: '2-digit',
    }),
  });

  let width = $state(0);
  let hoverIndex = $state<number | null>(null);
  let tableOpen = $state(false);

  const innerWidth = $derived(Math.max(1, width - MARGIN.left - MARGIN.right));
  const innerHeight = HEIGHT - MARGIN.top - MARGIN.bottom;

  /** How many time slots one bar stands for. */
  const joined = $derived(
    width === 0 ? 1 : Math.max(1, Math.ceil((MIN_SLOT * data.bucketCount) / innerWidth)),
  );
  const barCount = $derived(Math.ceil(data.bucketCount / joined));
  /** Whose actions the bars count, and over how long each. */
  const legend = $derived.by((): string => {
    const who = subject ?? t('All players');
    const minutes = data.bucketMinutes * joined;
    if (minutes === 1) return t('{subject}, actions per minute', { subject: who });
    if (minutes % 60 !== 0) {
      return tn('{subject}, actions per {count} minute', '{subject}, actions per {count} minutes', minutes, {
        subject: who,
      });
    }
    if (minutes === 60) return t('{subject}, actions per hour', { subject: who });
    return tn('{subject}, actions per {count} hour', '{subject}, actions per {count} hours', minutes / 60, {
      subject: who,
    });
  });
  const slot = $derived(innerWidth / barCount);
  const barWidth = $derived(Math.max(1, Math.min(MAX_BAR, slot - 2)));

  const bars = $derived.by((): Bar[] => {
    const all = Array.from({ length: barCount }, (_, index): Bar => ({
      index,
      total: 0,
      counts: { build: 0, vehicles: 0, orders: 0, landscape: 0, demolish: 0, other: 0 },
    }));
    for (const bucket of buckets) {
      const bar = all[Math.floor(bucket.index / joined)];
      if (!bar) continue;
      for (const { key } of CATEGORIES) {
        const count = bucket.categories[key] ?? 0;
        bar.counts[key] += count;
        bar.total += count;
      }
    }
    return all;
  });

  const ticks = $derived(niceTicks(bars.map((bar) => bar.total)));
  const labelled = $derived.by((): number[] => {
    const every = Math.max(1, Math.ceil(X_TICK_SPACING / slot));
    // Counted from the last bar, the one that matters most.
    return bars.map((bar) => bar.index).filter((index) => (barCount - 1 - index) % every === 0);
  });

  function height(count: number): number {
    return (count / ticks[ticks.length - 1]) * innerHeight;
  }

  function left(index: number): number {
    return MARGIN.left + index * slot + (slot - barWidth) / 2;
  }

  /** The start of a bar, or with `barCount` the end of the last one. */
  function startOf(index: number): number {
    const bucket = Math.min(index * joined, data.bucketCount);
    return Date.parse(data.from) + bucket * data.bucketMinutes * 60_000;
  }

  function tickLabel(index: number): string {
    if (data.range === '30d') return formats.dayOnly.format(startOf(index));
    return (data.range === '7d' ? formats.dayAndTime : formats.timeOnly).format(startOf(index));
  }

  function period(index: number): string {
    const { timeOnly, dayOnly, dayAndTime } = formats;
    if (data.bucketMinutes * joined === 1) return dayAndTime.format(startOf(index));
    const [start, end] = [startOf(index), startOf(index + 1)];
    const sameDay = dayOnly.format(start) === dayOnly.format(end);
    return `${dayAndTime.format(start)} – ${(sameDay ? timeOnly : dayAndTime).format(end)}`;
  }

  /** Segments from the baseline up, a gap apart where there is room for one. */
  function segments(bar: Bar): { key: CommandCategory; fill: string; y: number; height: number }[] {
    let bottom = MARGIN.top + innerHeight;
    return CATEGORIES.flatMap(({ key, fill }) => {
      const full = height(bar.counts[key]);
      if (full === 0) return [];
      bottom -= full;
      return [{ key, fill, y: bottom, height: full > 4 ? full - 2 : full }];
    });
  }

  const hover = $derived.by(() => {
    if (hoverIndex === null) return null;
    const bar = bars[hoverIndex];
    return bar ? { bar, x: MARGIN.left + (hoverIndex + 0.5) * slot } : null;
  });
  const used = $derived(CATEGORIES.filter(({ key }) => bars.some((bar) => bar.counts[key] > 0)));

  function track(event: PointerEvent & { currentTarget: SVGSVGElement }): void {
    const x = event.clientX - event.currentTarget.getBoundingClientRect().left - MARGIN.left;
    hoverIndex = Math.min(barCount - 1, Math.max(0, Math.floor(x / slot)));
  }

  function step(event: KeyboardEvent): void {
    const last = barCount - 1;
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
</script>

<div class="space-y-3">
  <ul class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-fg-soft" aria-label={t('Kinds of actions')}>
    {#each used as category (category.key)}
      <li class="flex items-center gap-1.5">
        <span class="size-2.5 {category.dot}" aria-hidden="true"></span>
        {t(category.label)}
      </li>
    {/each}
    <li class="ml-auto max-w-full truncate text-muted">{legend}</li>
  </ul>

  <div class="relative min-w-0" bind:clientWidth={width}>
    {#if width > 0}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (arrow keys move between the bars) -->
      <!-- svelte-ignore a11y_no_noninteractive_element_interactions (the same, by keyboard and pointer) -->
      <svg
        viewBox="0 0 {width} {HEIGHT}"
        {width}
        height={HEIGHT}
        class="block touch-pan-y select-none"
        role="img"
        aria-label={subject === null
          ? t('Actions of all players over time, by kind. Use the arrow keys to read values, or the table below.')
          : t('Actions of {player} over time, by kind. Use the arrow keys to read values, or the table below.', {
              player: subject,
            })}
        tabindex="0"
        onpointermove={track}
        onpointerdown={track}
        onpointerleave={() => (hoverIndex = null)}
        onkeydown={step}
        onblur={() => (hoverIndex = null)}
      >
        {#if hover}
          <rect
            x={MARGIN.left + hover.bar.index * slot}
            y={MARGIN.top}
            width={slot}
            height={innerHeight}
            class="fill-raised"
          />
        {/if}

        {#each ticks as tick (tick)}
          {@const y = MARGIN.top + innerHeight - height(tick)}
          <line
            x1={MARGIN.left}
            x2={MARGIN.left + innerWidth}
            y1={y}
            y2={y}
            class={tick === 0 ? 'stroke-faint' : 'stroke-line'}
            shape-rendering="crispEdges"
          />
          <text x={MARGIN.left - 8} {y} dy="0.32em" text-anchor="end" class="fill-subtle font-mono text-[11px]">
            {formatNumber(tick)}
          </text>
        {/each}

        {#each labelled as index (index)}
          {@const x = MARGIN.left + (index + 0.5) * slot}
          {#if x - MARGIN.left > 24}
            <text
              x={index === barCount - 1 ? MARGIN.left + innerWidth : x}
              y={HEIGHT - 8}
              text-anchor={index === barCount - 1 ? 'end' : 'middle'}
              class="fill-subtle text-[11px]"
            >
              {tickLabel(index)}
            </text>
          {/if}
        {/each}

        {#each bars as bar (bar.index)}
          {#each segments(bar) as segment (segment.key)}
            <rect x={left(bar.index)} y={segment.y} width={barWidth} height={segment.height} class={segment.fill} />
          {/each}
        {/each}
      </svg>
    {/if}

    {#if hover}
      <div
        class="pointer-events-none absolute top-2 z-10 w-max max-w-[min(18rem,80%)] rounded-lg border border-line-strong bg-canvas/95 px-3 py-2 text-xs shadow-xl shadow-black/50"
        style:left={hover.x <= width / 2 ? `${hover.x + 12}px` : undefined}
        style:right={hover.x > width / 2 ? `${width - hover.x + 12}px` : undefined}
        aria-live="polite"
      >
        <p class="font-semibold text-fg-strong">{period(hover.bar.index)}</p>
        <p class="mb-1 text-subtle">
          {tn('{count} action', '{count} actions', hover.bar.total, { count: formatNumber(hover.bar.total) })}
        </p>
        <ul class="space-y-0.5">
          {#each CATEGORIES.filter(({ key }) => hover.bar.counts[key] > 0) as category (category.key)}
            <li class="flex items-center gap-2">
              <span class="size-2 {category.dot}" aria-hidden="true"></span>
              <span class="flex-1 text-fg-soft">{t(category.label)}</span>
              <span class="font-mono text-fg-strong tabular-nums">
                {formatNumber(hover.bar.counts[category.key])}
              </span>
            </li>
          {/each}
        </ul>
      </div>
    {/if}
  </div>

  <details class="text-xs" bind:open={tableOpen}>
    <summary class="w-fit text-muted hover:text-fg-strong">{t('Show as table')}</summary>
    {#if tableOpen}
      <div class="mt-2 max-h-64 overflow-auto rounded-lg border border-line">
        <table class="w-full text-right whitespace-nowrap">
          <caption class="sr-only">{t('Actions by time and kind, newest first')}</caption>
          <thead class="sticky top-0 bg-surface text-muted">
            <tr>
              <th scope="col" class="px-3 py-1.5 text-left font-medium">{t('Time')}</th>
              {#each used as category (category.key)}
                <th scope="col" class="px-3 py-1.5 font-medium">{t(category.label)}</th>
              {/each}
              <th scope="col" class="px-3 py-1.5 font-medium">{t('Total')}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-line/70 font-mono tabular-nums">
            {#each bars.filter((bar) => bar.total > 0).reverse() as bar (bar.index)}
              <tr>
                <th scope="row" class="px-3 py-1 text-left font-normal text-muted">{period(bar.index)}</th>
                {#each used as category (category.key)}
                  <td class="px-3 py-1 text-fg">{formatNumber(bar.counts[category.key])}</td>
                {/each}
                <td class="px-3 py-1 text-fg-strong">{formatNumber(bar.total)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </details>
</div>
