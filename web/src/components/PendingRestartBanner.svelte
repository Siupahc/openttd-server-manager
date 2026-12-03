<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import type { ServerView } from '../lib/api';
  import { lifecycle } from '../lib/lifecycle.svelte';
  import { pendingLabel } from '../lib/settings-meta';

  let { server }: { server: ServerView } = $props();

  const LISTED = 8;

  const changes = $derived(server.runtime.pendingRestart);
  const pending = $derived(lifecycle.pending(server.id));
</script>

<div
  role="status"
  class="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-amber-200 sm:px-4"
>
  <TriangleAlert class="size-5 shrink-0" />
  <div class="min-w-0 flex-1 basis-60 space-y-1.5">
    <p class="font-semibold">
      {changes.length === 1 ? '1 change is' : `${changes.length} changes are`} saved but not active yet
    </p>
    <p class="text-xs text-amber-200/80">
      Restart the server to apply them. Map generation settings only affect newly generated maps.
    </p>
    <ul class="flex flex-wrap gap-1.5">
      {#each changes.slice(0, LISTED) as change (change)}
        <li class="badge !border-amber-500/30 !bg-amber-500/10 font-mono !whitespace-normal !text-amber-200">
          {pendingLabel(change)}
        </li>
      {/each}
      {#if changes.length > LISTED}
        <li class="self-center text-xs" title={changes.slice(LISTED).map(pendingLabel).join(', ')}>
          +{changes.length - LISTED} more
        </li>
      {/if}
    </ul>
  </div>
  <button
    type="button"
    class="btn btn-secondary !border-amber-500/40 !text-amber-200"
    disabled={pending !== undefined}
    onclick={() => lifecycle.run(server, 'restart')}
  >
    {#if pending === 'restart'}
      <LoaderCircle class="size-4 animate-spin" />
      Restarting…
    {:else}
      <RotateCw class="size-4" />
      Restart now
    {/if}
  </button>
</div>
