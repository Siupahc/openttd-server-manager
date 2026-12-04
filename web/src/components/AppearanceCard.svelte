<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import { THEMES, theme } from '../lib/theme.svelte';
  import Card from './Card.svelte';
</script>

<Card title="Appearance" description="Saved in this browser">
  <div class="grid gap-3 p-4 sm:grid-cols-2 sm:p-5" role="group" aria-label="Theme">
    {#each THEMES as option (option.value)}
      {@const selected = theme.current === option.value}
      <button
        type="button"
        aria-pressed={selected}
        class="flex items-start gap-3 rounded-lg border p-3 text-left transition-colors {selected
          ? 'border-accent/60 bg-accent/10'
          : 'border-line-strong hover:border-line-hover'}"
        onclick={() => theme.set(option.value)}
      >
        <span class="flex shrink-0 overflow-hidden rounded-md border border-line-strong" aria-hidden="true">
          {#each option.swatches as swatch (swatch)}
            <span class="h-10 w-4" style:background-color={swatch}></span>
          {/each}
        </span>
        <span class="min-w-0 flex-1">
          <span class="flex items-center gap-2 font-semibold text-fg-strong">
            {option.label}
            {#if selected}<Check class="size-4 text-accent-fg" />{/if}
          </span>
          <span class="mt-0.5 block text-xs text-muted">{option.description}</span>
        </span>
      </button>
    {/each}
  </div>
</Card>
