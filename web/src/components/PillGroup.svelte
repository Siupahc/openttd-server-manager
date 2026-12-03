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
    ? 'inline-flex max-w-full flex-wrap gap-1 rounded-lg border border-zinc-800 bg-zinc-900 p-1'
    : 'flex flex-wrap gap-1.5'}
>
  {#each options as option (option.value)}
    {@const selected = option.value === value}
    <button
      type="button"
      aria-pressed={selected}
      class="inline-flex items-center gap-1.5 border text-xs font-medium transition-colors {mono
        ? 'font-mono'
        : ''} {segmented ? 'rounded-md px-3 py-1.5' : 'rounded-full px-3 py-1'} {selected
        ? 'border-emerald-500/50 bg-emerald-500/15 text-emerald-200'
        : segmented
          ? 'border-transparent text-zinc-400 hover:text-zinc-100'
          : 'border-zinc-700 bg-zinc-900 text-zinc-400 hover:border-zinc-600 hover:text-zinc-100'}"
      onclick={() => onselect(option.value)}
    >
      {option.label}
      {#if option.count !== undefined}
        <span class="rounded-full bg-zinc-800 px-1.5 font-mono text-[0.7rem] text-zinc-400 tabular-nums">
          {option.count}
        </span>
      {/if}
      {#if option.marker}
        <span class="size-1.5 rounded-full bg-amber-400" title={option.marker}></span>
        <span class="sr-only">({option.marker})</span>
      {/if}
    </button>
  {/each}
</div>
