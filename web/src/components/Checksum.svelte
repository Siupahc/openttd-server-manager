<script lang="ts">
  import Copy from '@lucide/svelte/icons/copy';
  import { copyText } from '../lib/clipboard';
  import { toasts } from '../lib/toasts.svelte';

  /** An MD5 shortened on screen, copied in full. */
  let { md5 }: { md5: string } = $props();

  async function copy(): Promise<void> {
    if (await copyText(md5)) toasts.success('MD5 copied', md5);
    else toasts.error('Could not copy the MD5', md5);
  }
</script>

<button
  type="button"
  class="inline-flex items-center gap-1 rounded font-mono text-zinc-400 hover:text-zinc-100"
  title="MD5 {md5} (click to copy)"
  aria-label="Copy MD5 {md5}"
  onclick={copy}
>
  {md5.slice(0, 8)}…
  <Copy class="size-3" />
</button>
