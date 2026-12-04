<script lang="ts" generics="T extends string">
  interface PillOption {
    value: T;
    label: string;
    count?: number;
    /** Draws a dot after the label, explained by this text. */
    marker?: string;
  }

  interface Props {
    /** Accessible name of the group. */
    label: string;
    options: readonly PillOption[];
    value: T;
    onselect: (value: T) => void;
    /** `segmented` joins the options into a single switcher. */
    variant?: 'pills' | 'segmented';
    mono?: boolean;
  }

  let { label, options, value, onselect, variant = 'pills', mono = false }: Props = $props();

  const segmented = $derived(variant === 'segmented');
</script>

<div
  role="group"
  aria-label={label}
  class={segmented
    ? 'inline-flex max-w-full flex-wrap gap-1 rounded-lg border border-line bg-surface p-1'
    : 'flex flex-wrap gap-1.5'}
>
  {#each options as option (option.value)}
    {@const selected = option.value === value}
    <button
      type="button"
      aria-pressed={selected}
      class="inline-flex items-center gap-1.5 border text-xs font-medium transition-colors {mono
        ? 'font-mono'
        : ''} {segmented ? 'rounded-md px-3 py-1.5' : 'rounded-pill px-3 py-1'} {selected
        ? 'border-accent/50 bg-accent/15 text-accent-fg'
        : segmented
          ? 'border-transparent text-muted hover:text-fg-strong'
          : 'border-line-strong bg-surface text-muted hover:border-line-hover hover:text-fg-strong'}"
      onclick={() => onselect(option.value)}
    >
      {option.label}
      {#if option.count !== undefined}
        <span class="rounded-pill bg-raised px-1.5 font-mono text-[0.7rem] text-muted tabular-nums">
          {option.count}
        </span>
      {/if}
      {#if option.marker}
        <span class="size-1.5 rounded-pill bg-warn" title={option.marker}></span>
        <span class="sr-only">({option.marker})</span>
      {/if}
    </button>
  {/each}
</div>
