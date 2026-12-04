<script lang="ts">
  /** Players out of the client limit, one cell per slot. Decorative. */
  let { used, total }: { used: number; total: number } = $props();

  /** Past this many slots the cells stand for a share of the capacity. */
  const MAX_CELLS = 16;

  const cells = $derived(Math.min(Math.max(total, 0), MAX_CELLS));
  const lit = $derived(total > 0 ? Math.min(cells, Math.ceil((used / total) * cells)) : 0);
</script>

{#if cells > 0}
  <span class="cells" aria-hidden="true">
    {#each { length: cells }, index (index)}
      <i data-on={index < lit || undefined}></i>
    {/each}
  </span>
{/if}
