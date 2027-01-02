<script lang="ts">
  import Ban from '@lucide/svelte/icons/ban';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';
  import { SvelteSet } from 'svelte/reactivity';
  import type { ServerView } from '../lib/api';
  import { checkReason, type BansSession } from '../lib/bans.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { t, tn } from '../lib/i18n.svelte';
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
      toasts.success(t('Address banned'), address);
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
      toasts.success(t('Address unbanned'), entry);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not unban {address}', { address: entry }), errorMessage(error));
    } finally {
      removing.delete(entry);
    }
  }
</script>

<Card title={t('Banned addresses')} description={t('Saved with the server and kept across restarts')}>
  {#snippet actions()}
    {#if session.bans !== null}
      <span class="badge font-mono tabular-nums">{bans.length}<span class="sr-only"> {tn('banned address', 'banned addresses', bans.length)}</span></span>
    {/if}
    <button
      type="button"
      class="btn btn-secondary !px-2 !py-1.5"
      aria-label={t('Refresh the ban list')}
      title={t('Refresh')}
      disabled={session.loading}
      onclick={() => session.load()}
    >
      <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
    </button>
  {/snippet}

  <form class="space-y-2 border-b border-line px-4 py-3 sm:px-5" novalidate onsubmit={add}>
    <label for="{id}-ip" class="block text-xs font-medium text-fg-soft">{t('Ban IP / CIDR')}</label>
    <input
      id="{id}-ip"
      type="text"
      class="input !py-1.5 font-mono"
      placeholder={t('192.0.2.55 or 192.0.2.0/24')}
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
        aria-label={t('Reason (optional)')}
        placeholder={t('Reason (optional)')}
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
        {t('Ban')}
      </button>
    </div>
    {#if failure || reasonError}
      <p class="text-xs break-words text-danger-fg" role="alert">{failure ?? reasonError}</p>
    {:else if blocker}
      <p class="text-xs text-warn-fg" role="status">{blocker}</p>
    {/if}
  </form>

  {#if session.error}
    <p class="flex flex-wrap items-center justify-between gap-2 border-b border-warn/20 bg-warn/10 px-4 py-2 text-xs text-warn-fg sm:px-5" role="alert">
      <span>{t('Could not load the ban list: {error}', { error: session.error })}</span>
      <button type="button" class="underline underline-offset-2" onclick={() => session.load()}>{t('Retry')}</button>
    </p>
  {/if}

  {#if session.bans === null}
    <p class="flex items-center justify-center gap-2 py-8 text-sm text-subtle" role="status">
      {#if session.loading}
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        {t('Loading the ban list…')}
      {:else}
        {t('The ban list is not available.')}
      {/if}
    </p>
  {:else if bans.length === 0}
    <div class="px-4 py-8 text-center text-sm text-subtle">
      <ShieldCheck class="mx-auto mb-2 size-6 text-faint" />
      {t('Nobody is banned')}
    </div>
  {:else}
    <ul class="max-h-96 divide-y divide-line/70 overflow-y-auto">
      {#each bans as entry (entry)}
        <li class="flex items-center justify-between gap-3 px-4 py-2 sm:px-5">
          <span class="min-w-0 font-mono text-sm break-all text-fg">{entry}</span>
          <button
            type="button"
            class="btn btn-secondary !px-2.5 !py-1 text-xs"
            title={blocker ?? undefined}
            aria-label={t('Unban {address}', { address: entry })}
            disabled={blocker !== null || removing.has(entry)}
            onclick={() => unban(entry)}
          >
            {#if removing.has(entry)}
              <LoaderCircle class="size-3.5 animate-spin" />
            {/if}
            {t('Unban')}
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</Card>
