<script lang="ts">
  import History from '@lucide/svelte/icons/history';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { onMount, untrack } from 'svelte';
  import { activityView } from '../lib/activity-meta';
  import { ACTIVITY_FILTERS, ActivitySession } from '../lib/activity.svelte';
  import { now } from '../lib/clock';
  import { formatDateTime, formatRelative } from '../lib/format';
  import { rich, t } from '../lib/i18n.svelte';
  import { link, serverHref } from '../lib/router.svelte';
  import { servers } from '../lib/servers.svelte';
  import Card from './Card.svelte';
  import PillGroup from './PillGroup.svelte';

  /**
   * With `serverId`, the full log of that server with filters; without it, a
   * compact feed across all servers. The parent recreates this component when
   * the id changes.
   */
  let { serverId }: { serverId?: string } = $props();

  const FULL_PAGE = 50;
  const COMPACT_PAGE = 15;

  const global = untrack(() => serverId === undefined);
  const session = untrack(
    () =>
      new ActivitySession({
        serverId: serverId ?? null,
        pageSize: global ? COMPACT_PAGE : FULL_PAGE,
        capped: global,
      }),
  );

  const entries = $derived(session.entries ?? []);
  const filters = $derived(ACTIVITY_FILTERS.map((option) => ({ ...option, label: t(option.label) })));

  onMount(() => session.start());
</script>

<Card
  title={global ? t('Recent activity') : t('Activity')}
  description={global ? t('Across all servers, live') : t('What happened on this server, live')}
>
  {#snippet actions()}
    <button
      type="button"
      class="btn btn-secondary !px-2 !py-1.5"
      aria-label={t('Refresh the activity')}
      title={t('Refresh')}
      disabled={session.loading}
      onclick={() => session.load()}
    >
      <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
    </button>
  {/snippet}

  {#if !global}
    <div class="border-b border-line px-4 py-3 sm:px-5">
      <PillGroup
        label={t('Kind of activity')}
        options={filters}
        value={session.filter}
        onselect={(next) => session.select(next)}
      />
    </div>
  {/if}

  {#if session.error}
    <p class="flex flex-wrap items-center justify-between gap-2 border-b border-warn/20 bg-warn/10 px-4 py-2 text-xs text-warn-fg sm:px-5" role="alert">
      <span>{t('Could not load the activity: {error}', { error: session.error })}</span>
      <button type="button" class="underline underline-offset-2" onclick={() => session.load()}>{t('Retry')}</button>
    </p>
  {/if}

  {#if session.entries === null}
    <p class="flex items-center justify-center gap-2 py-10 text-sm text-subtle" role="status">
      {#if session.loading}
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        {t('Loading activity…')}
      {:else}
        {t('The activity is not available.')}
      {/if}
    </p>
  {:else if entries.length === 0}
    <div class="px-4 py-10 text-center text-sm text-subtle">
      <History class="mx-auto mb-2 size-6 text-faint" />
      {session.filter ? t('Nothing of this kind yet.') : t('Nothing has happened yet.')}
    </div>
  {:else}
    <ol class="divide-y divide-line/70">
      {#each entries as entry (entry.id)}
        {@const view = activityView(entry.action)}
        {@const server = global && entry.serverId ? servers.byId(entry.serverId) : undefined}
        <li class="flex items-start gap-3 px-4 sm:px-5 {global ? 'py-2' : 'py-3'}">
          <span class="mt-0.5 shrink-0 {view.classes}" title={view.label}>
            <view.icon class="size-4" />
            <span class="sr-only">{view.label}:</span>
          </span>
          <div class="min-w-0 flex-1">
            <p class="text-sm break-words text-fg">{entry.summary}</p>
            <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-subtle">
              <!-- "Noor left the game" already says who. -->
              {#if !entry.summary.startsWith(`${entry.actor} `)}
                <span class="break-all">
                  {#each rich(t('by {actor}')) as part, index (index)}
                    {#if part.slot === 'actor'}<span class="text-muted">{entry.actor}</span>{:else}{part.text}{/if}
                  {/each}
                </span>
              {/if}
              {#if server}
                <a href={serverHref(server.id)} use:link class="badge max-w-48 hover:border-accent/50 hover:text-accent-fg">
                  <span class="truncate">{server.name}</span>
                </a>
              {:else if global && entry.serverId && servers.hydrated}
                <span class="badge !text-subtle">{t('Deleted server')}</span>
              {/if}
              <time class="ml-auto whitespace-nowrap" datetime={entry.createdAt} title={formatDateTime(entry.createdAt)}>
                {formatRelative(entry.createdAt, now())}
              </time>
            </div>
          </div>
        </li>
      {/each}
    </ol>

    {#if session.hasMore}
      <div class="border-t border-line px-4 py-2 text-center">
        <button
          type="button"
          class="btn btn-secondary !px-3 !py-1 text-xs"
          disabled={session.loadingOlder}
          onclick={() => session.loadOlder()}
        >
          {#if session.loadingOlder}
            <LoaderCircle class="size-3.5 animate-spin" />
          {/if}
          {t('Load older')}
        </button>
      </div>
    {/if}
  {/if}
</Card>
