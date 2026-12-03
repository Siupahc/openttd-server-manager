<script lang="ts">
  import Copy from '@lucide/svelte/icons/copy';
  import { copyText } from '../lib/clipboard';
  import { toasts } from '../lib/toasts.svelte';

  /** A shell command with a button copying it. */
  let { command }: { command: string } = $props();

  async function copy(): Promise<void> {
    if (await copyText(command)) toasts.success('Command copied');
    else toasts.error('Could not copy', 'Select the command and copy it by hand.');
  }
</script>

<div class="flex max-w-full min-w-0 items-center gap-2 rounded-lg border border-zinc-700 bg-zinc-950 py-1 pr-1 pl-3">
  <code class="min-w-0 flex-1 overflow-x-auto font-mono text-xs whitespace-nowrap text-zinc-200">{command}</code>
  <button
    type="button"
    class="btn btn-secondary !px-2 !py-1 text-xs"
    aria-label="Copy the command"
    title="Copy"
    onclick={copy}
  >
    <Copy class="size-3.5" />
    Copy
  </button>
</div>
