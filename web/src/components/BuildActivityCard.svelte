<script lang="ts">
  import Hammer from '@lucide/svelte/icons/hammer';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { onMount, untrack } from 'svelte';
  import type { PlayerBuildActivity } from '../lib/api';
  import { BuildActivitySession, CATEGORIES, RANGES, countActions } from '../lib/build-activity.svelte';
  import { now } from '../lib/clock';
  import { companyNumber } from '../lib/companies';
  import { formatNumber, formatRelative } from '../lib/format';
  import { i18n, t } from '../lib/i18n.svelte';
  import Alert from './Alert.svelte';
  import BuildActivityChart from './BuildActivityChart.svelte';
  import Card from './Card.svelte';
  import CompanySwatch from './CompanySwatch.svelte';
  import PillGroup from './PillGroup.svelte';

  /** `active` is whether this is in view. The parent recreates it when the server id changes. */
  let { serverId, active }: { serverId: string; active: boolean } = $props();

  const session = untrack(() => new BuildActivitySession(serverId));
  onMount(() => session.start());
  $effect(() => session.setActive(active));

  /** The player the chart is limited to. */
  let chosen = $state<string | null>(null);

  const data = $derived(session.data);
  const player = $derived(
    data?.players.some((candidate) => candidate.player === chosen) ? chosen : null,
  );
  const buckets = $derived(
    data?.buckets.filter((bucket) => player === null || bucket.player === player) ?? [],
  );

  /** Actions per minute, over the minutes in which the player did something. */
  function apm(entry: PlayerBuildActivity): string {
    return (entry.actions / Math.max(1, entry.activeMinutes)).toLocaleString(i18n.tag, {
      minimumFractionDigits: 1,
      maximumFractionDigits: 1,
      useGrouping: false,
    });
  }

  const ranges = $derived(RANGES.map((option) => ({ ...option, label: t(option.label) })));

  function mix(entry: PlayerBuildActivity): string {
    return CATEGORIES.flatMap(({ key, label }) => {
      const count = entry.categories[key] ?? 0;
      return count > 0 ? [`${t(label)} ${formatNumber(count)}`] : [];
    }).join(', ');
  }
</script>

<Card
  title={t('Build activity')}
  description={t('Everything players do in the game, and how fast: APM is actions per minute')}
>
  {#snippet actions()}
    <PillGroup
      label={t('Time range')}
      variant="segmented"
      options={ranges}
      value={session.range}
      onselect={(range) => session.setRange(range)}
    />
  {/snippet}

  {#if session.error}
    <div class="p-4 sm:px-5">
      <Alert title={data ? t('The activity may be out of date') : t('Could not load the activity')}>
        {session.error}
        <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
          {t('Retry')}
        </button>
      </Alert>
    </div>
  {/if}

  {#if data === null}
    {#if !session.error}
      <p class="flex items-center justify-center gap-2 py-12 text-sm text-subtle" role="status">
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        {t('Loading the activity…')}
      </p>
    {/if}
  {:else if data.players.length === 0}
    <div class="px-4 py-12 text-center text-sm text-subtle">
      <Hammer class="mx-auto mb-2 size-7 text-faint" />
      <p class="font-medium text-fg-soft">{t('Nobody built anything in this period')}</p>
      <p class="mx-auto mt-1 max-w-md">
        {t('Tracks, vehicles, orders and everything else players do is counted here for 30 days. AI companies are not.')}
      </p>
    </div>
  {:else}
    <div class="space-y-4 p-4 transition-opacity sm:px-5 {session.loading && data.range !== session.range ? 'opacity-50' : ''}">
      <BuildActivityChart {data} {buckets} subject={player} />

      <div class="overflow-x-auto rounded-lg border border-line">
        <table class="w-full text-left text-sm whitespace-nowrap">
          <caption class="sr-only">{t('Players by number of actions. Choose one to limit the chart to it.')}</caption>
          <thead class="text-xs text-muted">
            <tr class="border-b border-line">
              <th scope="col" class="px-3 py-2 font-medium">{t('Player')}</th>
              <th scope="col" class="px-3 py-2 font-medium">{t('Company')}</th>
              <th scope="col" class="px-3 py-2 text-right font-medium">{t('Actions')}</th>
              <th
                scope="col"
                class="px-3 py-2 text-right font-medium"
                title={t('Actions per minute, averaged over the minutes with at least one action')}
              >
                {t('APM')}
              </th>
              <th scope="col" class="px-3 py-2 text-right font-medium" title={t('Most actions within one minute')}>
                {t('Peak')}
              </th>
              <th scope="col" class="w-1/4 min-w-32 px-3 py-2 font-medium">{t('Mix')}</th>
              <th scope="col" class="px-3 py-2 text-right font-medium">{t('Last action')}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-line/70">
            {#each data.players as entry (entry.player)}
              {@const picked = entry.player === player}
              <tr class={picked ? 'bg-accent/10' : ''}>
                <th scope="row" class="px-3 py-1.5 font-medium">
                  <button
                    type="button"
                    aria-pressed={picked}
                    title={picked ? t('Show all players in the chart') : t('Show only this player in the chart')}
                    class="block max-w-48 truncate underline-offset-2 hover:underline {picked
                      ? 'text-accent-fg'
                      : 'text-fg-strong'}"
                    onclick={() => (chosen = picked ? null : entry.player)}
                  >
                    {entry.player}
                  </button>
                </th>
                <td class="px-3 py-1.5 text-fg-soft">
                  <span class="flex items-center gap-2">
                    <CompanySwatch colour={entry.colour < 0 ? null : entry.colour} class="size-2" />
                    <span class="max-w-48 truncate">{companyNumber(entry.companyId)} {entry.company || t('Unnamed')}</span>
                  </span>
                </td>
                <td class="px-3 py-1.5 text-right font-mono text-fg tabular-nums">{formatNumber(entry.actions)}</td>
                <td class="px-3 py-1.5 text-right font-mono text-fg-strong tabular-nums">{apm(entry)}</td>
                <td class="px-3 py-1.5 text-right font-mono text-fg tabular-nums">{formatNumber(entry.peak)}</td>
                <td class="px-3 py-1.5" title={mix(entry)}>
                  <span class="flex h-2 gap-0.5" aria-hidden="true">
                    {#each CATEGORIES as category (category.key)}
                      {@const count = entry.categories[category.key] ?? 0}
                      {#if count > 0}
                        <span class="min-w-0.5 {category.dot}" style:flex="{count} 1 0"></span>
                      {/if}
                    {/each}
                  </span>
                  <span class="sr-only">
                    {t('{mix}, {total} in total', { mix: mix(entry), total: countActions(entry.categories) })}
                  </span>
                </td>
                <td class="px-3 py-1.5 text-right text-xs text-muted">{formatRelative(entry.lastAt, now())}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {/if}
</Card>
