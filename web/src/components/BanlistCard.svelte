<script lang="ts">
  import Ban from '@lucide/svelte/icons/ban';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';
  import { SvelteSet } from 'svelte/reactivity';
  import type { ServerView } from '../lib/api';
  import { checkReason, type BansSession } from '../lib/bans.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { gameBlocker, isActive } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import Card from './Card.svelte';

  interface Props {
    server: ServerView;
    session: BansSession;
  }

  let { server, session }: Props = $props();

  const id = $props.id();

  let ip = $state('');
  let reason = $state('');
  let adding = $state(false);
  let failure = $state<string | null>(null);
  const removing = new SvelteSet<string>();

  const bans = $derived(session.bans ?? []);
  // A stopped server only needs its file changed; an active one must be told too.
  const blocker = $derived(isActive(server.runtime.state) ? gameBlocker(server) : null);
  const reasonError = $derived(checkReason(reason));

  async function add(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    const address = ip.trim();
    if (!address || adding || blocker || reasonError) return;
    adding = true;
    failure = null;
    try {
      await session.add(address, reason.trim() || undefined);
      toasts.success('Address banned', address);
      ip = '';
      reason = '';
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      adding = false;
    }
  }

  async function unban(entry: string): Promise<void> {
    if (removing.has(entry) || blocker) return;
    removing.add(entry);
    try {
      await session.remove(entry);
      toasts.success('Address unbanned', entry);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not unban ${entry}`, errorMessage(error));
    } finally {
      removing.delete(entry);
    }
  }
</script>

<Card title="Banned addresses" description="Saved with the server and kept across restarts">
  {#snippet actions()}
    {#if session.bans !== null}
      <span class="badge font-mono tabular-nums">{bans.length}<span class="sr-only"> banned</span></span>
    {/if}
    <button
      type="button"
      class="btn btn-secondary !px-2 !py-1.5"
      aria-label="Refresh the ban list"
      title="Refresh"
      disabled={session.loading}
      onclick={() => session.load()}
    >
      <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
    </button>
  {/snippet}

  <form class="space-y-2 border-b border-zinc-800 px-4 py-3 sm:px-5" novalidate onsubmit={add}>
    <label for="{id}-ip" class="block text-xs font-medium text-zinc-300">Ban IP / CIDR</label>
    <input
      id="{id}-ip"
      type="text"
      class="input !py-1.5 font-mono"
      placeholder="192.0.2.55 or 192.0.2.0/24"
      autocomplete="off"
      autocapitalize="off"
      spellcheck="false"
      aria-invalid={failure !== null}
      disabled={blocker !== null || adding}
      bind:value={ip}
      oninput={() => (failure = null)}
    />
    <div class="flex items-center gap-2">
      <input
        type="text"
        class="input !py-1.5"
        aria-label="Reason (optional)"
        placeholder="Reason (optional)"
        autocomplete="off"
        aria-invalid={reasonError !== undefined}
        disabled={blocker !== null || adding}
        bind:value={reason}
        oninput={() => (failure = null)}
      />
      <button
        type="submit"
        class="btn btn-danger shrink-0"
        disabled={blocker !== null || adding || !ip.trim() || reasonError !== undefined}
      >
        {#if adding}
          <LoaderCircle class="size-4 animate-spin" />
        {:else}
          <Ban class="size-4" />
        {/if}
        Ban
      </button>
    </div>
    {#if failure || reasonError}
      <p class="text-xs break-words text-rose-300" role="alert">{failure ?? reasonError}</p>
    {:else if blocker}
      <p class="text-xs text-amber-300" role="status">{blocker}</p>
    {/if}
  </form>

  {#if session.error}
    <p class="flex flex-wrap items-center justify-between gap-2 border-b border-amber-500/20 bg-amber-500/10 px-4 py-2 text-xs text-amber-200 sm:px-5" role="alert">
      <span>Could not load the ban list: {session.error}</span>
      <button type="button" class="underline underline-offset-2" onclick={() => session.load()}>Retry</button>
    </p>
  {/if}

  {#if session.bans === null}
    <p class="flex items-center justify-center gap-2 py-8 text-sm text-zinc-500" role="status">
      {#if session.loading}
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        Loading the ban list…
      {:else}
        The ban list is not available.
      {/if}
    </p>
  {:else if bans.length === 0}
    <div class="px-4 py-8 text-center text-sm text-zinc-500">
      <ShieldCheck class="mx-auto mb-2 size-6 text-zinc-700" />
      Nobody is banned
    </div>
  {:else}
    <ul class="max-h-96 divide-y divide-zinc-800/70 overflow-y-auto">
      {#each bans as entry (entry)}
        <li class="flex items-center justify-between gap-3 px-4 py-2 sm:px-5">
          <span class="min-w-0 font-mono text-sm break-all text-zinc-200">{entry}</span>
          <button
            type="button"
            class="btn btn-secondary !px-2.5 !py-1 text-xs"
            title={blocker ?? undefined}
            aria-label="Unban {entry}"
            disabled={blocker !== null || removing.has(entry)}
            onclick={() => unban(entry)}
          >
            {#if removing.has(entry)}
              <LoaderCircle class="size-3.5 animate-spin" />
            {/if}
            Unban
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</Card>
