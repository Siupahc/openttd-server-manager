<script lang="ts">
  import Copy from '@lucide/svelte/icons/copy';
  import { copyText } from '../lib/clipboard';
  import { t } from '../lib/i18n.svelte';
  import { toasts } from '../lib/toasts.svelte';

  /** An MD5 shortened on screen, copied in full. */
  let { md5 }: { md5: string } = $props();

  async function copy(): Promise<void> {
    if (await copyText(md5)) toasts.success(t('MD5 copied'), md5);
    else toasts.error(t('Could not copy the MD5'), md5);
  }
</script>

<button
  type="button"
  class="inline-flex items-center gap-1 rounded font-mono text-muted hover:text-fg-strong"
  title={t('MD5 {md5} (click to copy)', { md5 })}
  aria-label={t('Copy MD5 {md5}', { md5 })}
  onclick={copy}
>
  {md5.slice(0, 8)}…
  <Copy class="size-3" />
</button>
