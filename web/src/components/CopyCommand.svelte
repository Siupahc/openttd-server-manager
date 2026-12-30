<script lang="ts">
  import Copy from '@lucide/svelte/icons/copy';
  import { copyText } from '../lib/clipboard';
  import { t } from '../lib/i18n.svelte';
  import { toasts } from '../lib/toasts.svelte';

  /** A shell command with a button copying it. */
  let { command }: { command: string } = $props();

  async function copy(): Promise<void> {
    if (await copyText(command)) toasts.success(t('Command copied'));
    else toasts.error(t('Could not copy'), t('Select the command and copy it by hand.'));
  }
</script>

<div class="flex max-w-full min-w-0 items-center gap-2 rounded-lg border border-line-strong bg-canvas py-1 pr-1 pl-3">
  <code class="min-w-0 flex-1 overflow-x-auto font-mono text-xs whitespace-nowrap text-fg">{command}</code>
  <button
    type="button"
    class="btn btn-secondary !px-2 !py-1 text-xs"
    aria-label={t('Copy the command')}
    title={t('Copy')}
    onclick={copy}
  >
    <Copy class="size-3.5" />
    {t('Copy')}
  </button>
</div>
