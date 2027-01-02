<script lang="ts">
  import Info from '@lucide/svelte/icons/info';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { t } from '../lib/i18n.svelte';

  /** Announces a change made elsewhere while the user is editing. */
  let { title, onreload }: { title: string; onreload: () => void } = $props();
</script>

<div
  role="status"
  class="flex flex-wrap items-center gap-3 rounded-xl border border-info/30 bg-info/10 p-3 text-sm text-info-fg"
>
  <Info class="size-4.5 shrink-0" />
  <div class="min-w-0 flex-1 basis-60">
    <p class="font-semibold">{title}</p>
    <p class="text-xs text-info-fg/80">{t('Your edits are kept. Reloading discards them.')}</p>
  </div>
  <button type="button" class="btn btn-secondary" onclick={onreload}>
    <RefreshCw class="size-4" />
    {t('Reload')}
  </button>
</div>
