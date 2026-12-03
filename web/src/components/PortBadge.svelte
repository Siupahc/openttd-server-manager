<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Copy from '@lucide/svelte/icons/copy';
  import { onDestroy } from 'svelte';
  import { copyText } from '../lib/clipboard';
  import { toasts } from '../lib/toasts.svelte';

  let { port }: { port: number } = $props();

  // The game is reached on the same host as this panel.
  const address = $derived(`${window.location.hostname}:${port}`);

  let copied = $state(false);
  let timer: ReturnType<typeof setTimeout> | undefined;

  onDestroy(() => clearTimeout(timer));

  async function copy(): Promise<void> {
    if (!(await copyText(address))) {
      toasts.error('Could not copy', `The server address is ${address}`);
      return;
    }
    copied = true;
    clearTimeout(timer);
    timer = setTimeout(() => (copied = false), 1_500);
  }
</script>

<button
  type="button"
  class="badge font-mono hover:border-zinc-500 hover:text-zinc-100"
  title="Copy {address}"
  aria-label="Game port {port}, copy server address"
  onclick={copy}
>
  :{port}
  {#if copied}
    <Check class="size-3 text-emerald-400" />
  {:else}
    <Copy class="size-3 text-zinc-500" />
  {/if}
</button>
<span class="sr-only" role="status">{copied ? 'Address copied' : ''}</span>
