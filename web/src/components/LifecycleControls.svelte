<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Pause from '@lucide/svelte/icons/pause';
  import Play from '@lucide/svelte/icons/play';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';
  import Square from '@lucide/svelte/icons/square';
  import type { ServerView } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { lifecycle } from '../lib/lifecycle.svelte';
  import DisconnectConfirm from './DisconnectConfirm.svelte';

  interface Props {
    server: ServerView;
    /** Shows icons alone for the buttons of a running server, for table rows. */
    compact?: boolean;
  }

  let { server, compact = false }: Props = $props();

  const size = $derived(compact ? '!px-2' : '');
  /** Compact labels are still read by screen readers. */
  const text = $derived(compact ? 'sr-only' : '');

  const pending = $derived(lifecycle.pending(server.id));
  const runState = $derived(server.runtime.state);
  // A restart passes through "stopped": keep the same buttons until it is done.
  const showStart = $derived(
    pending === 'stop' || pending === 'restart'
      ? false
      : pending === 'start' || runState === 'stopped' || runState === 'crashed',
  );
  const locked = $derived(pending !== undefined || runState === 'stopping');
  // Pausing goes through the admin port, which a starting server does not have yet.
  const canPause = $derived(runState === 'running' && server.runtime.adminConnected);
  const paused = $derived(server.runtime.paused);

  /** The action waiting for a confirmation, as it would drop players. */
  let confirming = $state<'stop' | 'restart' | null>(null);

  function end(action: 'stop' | 'restart'): void {
    if (server.runtime.playerCount > 0) confirming = action;
    else void lifecycle.run(server, action);
  }
</script>

{#if showStart}
  <button
    type="button"
    class="btn btn-primary"
    disabled={locked}
    onclick={() => lifecycle.run(server, 'start')}
  >
    {#if pending === 'start'}
      <LoaderCircle class="size-4 animate-spin" />
      {t('Starting…')}
    {:else}
      <Play class="size-4" />
      {t('Start')}
    {/if}
  </button>
{:else}
  {#if canPause}
    {#if paused}
      <button
        type="button"
        class="btn btn-primary {size}"
        disabled={locked}
        title={t('Resume the game clock')}
        onclick={() => lifecycle.setPaused(server, false)}
      >
        {#if pending === 'unpause'}
          <LoaderCircle class="size-4 animate-spin" />
          <span class={text}>{t('Resuming…')}</span>
        {:else}
          <Play class="size-4" />
          <span class={text}>{t('Resume')}</span>
        {/if}
      </button>
    {:else}
      <button
        type="button"
        class="btn btn-secondary {size}"
        disabled={locked}
        title={compact ? t('Pause: stop the game clock') : t('Stop the game clock')}
        onclick={() => lifecycle.setPaused(server, true)}
      >
        {#if pending === 'pause'}
          <LoaderCircle class="size-4 animate-spin" />
          <span class={text}>{t('Pausing…')}</span>
        {:else}
          <Pause class="size-4" />
          <span class={text}>{t('Pause')}</span>
        {/if}
      </button>
    {/if}
  {/if}
  <button
    type="button"
    class="btn btn-secondary {size}"
    disabled={locked}
    title={compact ? t('Stop the server') : undefined}
    onclick={() => end('stop')}
  >
    {#if pending === 'stop' || (runState === 'stopping' && pending === undefined)}
      <LoaderCircle class="size-4 animate-spin" />
      <span class={text}>{t('Stopping…')}</span>
    {:else}
      <Square class="size-4" />
      <span class={text}>{t('Stop')}</span>
    {/if}
  </button>
  <button
    type="button"
    class="btn btn-secondary {size}"
    disabled={locked}
    title={compact ? t('Restart the server') : undefined}
    onclick={() => end('restart')}
  >
    {#if pending === 'restart'}
      <LoaderCircle class="size-4 animate-spin" />
      <span class={text}>{t('Restarting…')}</span>
    {:else}
      <RotateCw class="size-4" />
      <span class={text}>{t('Restart')}</span>
    {/if}
  </button>
{/if}

{#if confirming}
  <DisconnectConfirm {server} action={confirming} onclose={() => (confirming = null)} />
{/if}
