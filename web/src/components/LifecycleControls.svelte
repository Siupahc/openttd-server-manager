<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Pause from '@lucide/svelte/icons/pause';
  import Play from '@lucide/svelte/icons/play';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';
  import Square from '@lucide/svelte/icons/square';
  import type { ServerView } from '../lib/api';
  import { lifecycle } from '../lib/lifecycle.svelte';

  let { server }: { server: ServerView } = $props();

  const pending = $derived(lifecycle.pending(server.id));
  const state = $derived(server.runtime.state);
  // A restart passes through "stopped": keep the same buttons until it is done.
  const showStart = $derived(
    pending === 'stop' || pending === 'restart'
      ? false
      : pending === 'start' || state === 'stopped' || state === 'crashed',
  );
  const locked = $derived(pending !== undefined || state === 'stopping');
  // Pausing goes through the admin port, which a starting server does not have yet.
  const canPause = $derived(state === 'running' && server.runtime.adminConnected);
  const paused = $derived(server.runtime.paused);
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
      Starting…
    {:else}
      <Play class="size-4" />
      Start
    {/if}
  </button>
{:else}
  {#if canPause}
    {#if paused}
      <button
        type="button"
        class="btn btn-primary"
        disabled={locked}
        title="Resume the game clock"
        onclick={() => lifecycle.setPaused(server, false)}
      >
        {#if pending === 'unpause'}
          <LoaderCircle class="size-4 animate-spin" />
          Resuming…
        {:else}
          <Play class="size-4" />
          Resume
        {/if}
      </button>
    {:else}
      <button
        type="button"
        class="btn btn-secondary"
        disabled={locked}
        title="Stop the game clock"
        onclick={() => lifecycle.setPaused(server, true)}
      >
        {#if pending === 'pause'}
          <LoaderCircle class="size-4 animate-spin" />
          Pausing…
        {:else}
          <Pause class="size-4" />
          Pause
        {/if}
      </button>
    {/if}
  {/if}
  <button
    type="button"
    class="btn btn-secondary"
    disabled={locked}
    onclick={() => lifecycle.run(server, 'stop')}
  >
    {#if pending === 'stop' || (state === 'stopping' && pending === undefined)}
      <LoaderCircle class="size-4 animate-spin" />
      Stopping…
    {:else}
      <Square class="size-4" />
      Stop
    {/if}
  </button>
  <button
    type="button"
    class="btn btn-secondary"
    disabled={locked}
    onclick={() => lifecycle.run(server, 'restart')}
  >
    {#if pending === 'restart'}
      <LoaderCircle class="size-4 animate-spin" />
      Restarting…
    {:else}
      <RotateCw class="size-4" />
      Restart
    {/if}
  </button>
{/if}
