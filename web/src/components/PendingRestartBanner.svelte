<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import type { ServerView } from '../lib/api';
  import { t, tn } from '../lib/i18n.svelte';
  import { lifecycle } from '../lib/lifecycle.svelte';
  import { pendingLabel } from '../lib/settings-meta';
  import DisconnectConfirm from './DisconnectConfirm.svelte';

  let { server }: { server: ServerView } = $props();

  const LISTED = 8;

  const changes = $derived(server.runtime.pendingRestart);
  const pending = $derived(lifecycle.pending(server.id));

  let confirming = $state(false);

  function restart(): void {
    if (server.runtime.playerCount > 0) confirming = true;
    else void lifecycle.run(server, 'restart');
  }
</script>

<div
  role="status"
  class="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border border-warn/30 bg-warn/10 p-3 text-sm text-warn-fg sm:px-4"
>
  <TriangleAlert class="size-5 shrink-0" />
  <div class="min-w-0 flex-1 basis-60 space-y-1.5">
    <p class="font-semibold">
      {tn(
        '{count} change is saved but not active yet',
        '{count} changes are saved but not active yet',
        changes.length,
      )}
    </p>
    <p class="text-xs text-warn-fg/80">
      {t('Restart the server to apply them. Map generation settings only affect newly generated maps.')}
    </p>
    <ul class="flex flex-wrap gap-1.5">
      {#each changes.slice(0, LISTED) as change (change)}
        <li class="badge !border-warn/30 !bg-warn/10 font-mono !whitespace-normal !text-warn-fg">
          {pendingLabel(change)}
        </li>
      {/each}
      {#if changes.length > LISTED}
        <li class="self-center text-xs" title={changes.slice(LISTED).map(pendingLabel).join(', ')}>
          {tn('+{count} more', '+{count} more', changes.length - LISTED)}
        </li>
      {/if}
    </ul>
  </div>
  <button
    type="button"
    class="btn btn-secondary !border-warn/40 !text-warn-fg"
    disabled={pending !== undefined}
    onclick={restart}
  >
    {#if pending === 'restart'}
      <LoaderCircle class="size-4 animate-spin" />
      {t('Restarting…')}
    {:else}
      <RotateCw class="size-4" />
      {t('Restart now')}
    {/if}
  </button>
</div>

{#if confirming}
  <DisconnectConfirm {server} action="restart" onclose={() => (confirming = false)} />
{/if}
