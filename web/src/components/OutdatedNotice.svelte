<script lang="ts">
  import Info from '@lucide/svelte/icons/info';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';

  /** Announces a change made elsewhere while the user is editing. */
  let { title, onreload }: { title: string; onreload: () => void } = $props();
</script>

<div
  role="status"
  class="flex flex-wrap items-center gap-3 rounded-xl border border-sky-500/30 bg-sky-500/10 p-3 text-sm text-sky-200"
>
  <Info class="size-4.5 shrink-0" />
  <div class="min-w-0 flex-1 basis-60">
    <p class="font-semibold">{title}</p>
    <p class="text-xs text-sky-200/80">Your edits are kept. Reloading discards them.</p>
  </div>
  <button type="button" class="btn btn-secondary" onclick={onreload}>
    <RefreshCw class="size-4" />
    Reload
  </button>
</div>
