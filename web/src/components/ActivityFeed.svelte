<script lang="ts">
  import History from '@lucide/svelte/icons/history';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { onMount, untrack } from 'svelte';
  import { activityView } from '../lib/activity-meta';
  import { ACTIVITY_FILTERS, ActivitySession } from '../lib/activity.svelte';
  import { now } from '../lib/clock';
  import { formatDateTime, formatRelative } from '../lib/format';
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

  onMount(() => session.start());
</script>

<Card
  title={global ? 'Recent activity' : 'Activity'}
  description={global ? 'Across all servers, live' : 'What happened on this server, live'}
>
  {#snippet actions()}
    <button
      type="button"
      class="btn btn-secondary !px-2 !py-1.5"
      aria-label="Refresh the activity"
      title="Refresh"
      disabled={session.loading}
      onclick={() => session.load()}
    >
      <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
    </button>
  {/snippet}

  {#if !global}
    <div class="border-b border-zinc-800 px-4 py-3 sm:px-5">
      <PillGroup
        label="Kind of activity"
        options={ACTIVITY_FILTERS}
        value={session.filter}
        onselect={(next) => session.select(next)}
      />
    </div>
  {/if}

  {#if session.error}
    <p class="flex flex-wrap items-center justify-between gap-2 border-b border-amber-500/20 bg-amber-500/10 px-4 py-2 text-xs text-amber-200 sm:px-5" role="alert">
      <span>Could not load the activity: {session.error}</span>
      <button type="button" class="underline underline-offset-2" onclick={() => session.load()}>Retry</button>
    </p>
  {/if}

  {#if session.entries === null}
    <p class="flex items-center justify-center gap-2 py-10 text-sm text-zinc-500" role="status">
      {#if session.loading}
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        Loading activity…
      {:else}
        The activity is not available.
      {/if}
    </p>
  {:else if entries.length === 0}
    <div class="px-4 py-10 text-center text-sm text-zinc-500">
      <History class="mx-auto mb-2 size-6 text-zinc-700" />
      {session.filter ? 'Nothing of this kind yet.' : 'Nothing has happened yet.'}
    </div>
  {:else}
    <ol class="divide-y divide-zinc-800/70">
      {#each entries as entry (entry.id)}
        {@const view = activityView(entry.action)}
        {@const server = global && entry.serverId ? servers.byId(entry.serverId) : undefined}
        <li class="flex items-start gap-3 px-4 sm:px-5 {global ? 'py-2' : 'py-3'}">
          <span
            class="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg border {view.classes}"
            title={view.label}
          >
            <view.icon class="size-3.5" />
            <span class="sr-only">{view.label}:</span>
          </span>
          <div class="min-w-0 flex-1">
            <p class="text-sm break-words text-zinc-200">{entry.summary}</p>
            <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-zinc-500">
              <span class="break-all">by <span class="text-zinc-400">{entry.actor}</span></span>
              {#if server}
                <a href={serverHref(server.id)} use:link class="badge max-w-48 hover:border-emerald-500/50 hover:text-emerald-300">
                  <span class="truncate">{server.name}</span>
                </a>
              {:else if global && entry.serverId && servers.hydrated}
                <span class="badge !text-zinc-500">Deleted server</span>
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
      <div class="border-t border-zinc-800 px-4 py-2 text-center">
        <button
          type="button"
          class="btn btn-secondary !px-3 !py-1 text-xs"
          disabled={session.loadingOlder}
          onclick={() => session.loadOlder()}
        >
          {#if session.loadingOlder}
            <LoaderCircle class="size-3.5 animate-spin" />
          {/if}
          Load older
        </button>
      </div>
    {/if}
  {/if}
</Card>
