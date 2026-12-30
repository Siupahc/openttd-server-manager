<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Copy from '@lucide/svelte/icons/copy';
  import { onDestroy } from 'svelte';
  import { copyText } from '../lib/clipboard';
  import { t } from '../lib/i18n.svelte';
  import { toasts } from '../lib/toasts.svelte';

  let { port }: { port: number } = $props();

  // The game is reached on the same host as this panel.
  const address = $derived(`${window.location.hostname}:${port}`);

  let copied = $state(false);
  let timer: ReturnType<typeof setTimeout> | undefined;

  onDestroy(() => clearTimeout(timer));

  async function copy(): Promise<void> {
    if (!(await copyText(address))) {
      toasts.error(t('Could not copy'), t('The server address is {address}', { address }));
      return;
    }
    copied = true;
    clearTimeout(timer);
    timer = setTimeout(() => (copied = false), 1_500);
  }
</script>

<button
  type="button"
  class="badge font-mono hover:border-line-hover hover:text-fg-strong"
  title={t('Copy {address}', { address })}
  aria-label={t('Game port {port}, copy server address', { port })}
  onclick={copy}
>
  :{port}
  {#if copied}
    <Check class="size-3 text-ok-fg" />
  {:else}
    <Copy class="size-3 text-subtle" />
  {/if}
</button>
<span class="sr-only" role="status">{copied ? t('Address copied') : ''}</span>
