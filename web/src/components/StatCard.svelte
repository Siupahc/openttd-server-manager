<script lang="ts">
  import type { IconComponent } from '../lib/icons';
  import type { Tone } from '../lib/status';

  interface Props {
    label: string;
    value: string;
    hint: string;
    icon: IconComponent;
    tone?: Tone;
  }

  let { label, value, hint, icon: Icon, tone = 'neutral' }: Props = $props();

  const valueClasses: Record<Tone, string> = {
    ok: 'text-ok-fg',
    info: 'text-info-fg',
    warn: 'text-warn-fg',
    danger: 'text-danger-fg',
    neutral: 'text-fg-strong signal:text-warn-fg',
  };

  /** Longer values would overflow a row of split-flap characters. */
  const MAX_FLAPS = 8;
  const SEPARATORS = new Set([' ', '/', '.', ':', '·']);

  const chars = $derived(value.length <= MAX_FLAPS ? [...value] : null);
</script>

<div class="surface min-w-0 p-4">
  <div class="flex items-center justify-between gap-2 text-subtle">
    <span class="label">{label}</span>
    <Icon class="size-4 shrink-0" />
  </div>
  {#if chars}
    <p
      class="mt-2 flex h-9 items-center gap-0.75 text-lg tabular-nums sm:text-2xl pixel:gap-0 pixel:text-4xl pixel:sm:text-5xl {valueClasses[tone]}"
      aria-label={value}
    >
      {#each chars as char, index (index)}
        <span class={SEPARATORS.has(char) ? 'flap-gap' : 'flap'} aria-hidden="true">{char}</span>
      {/each}
    </p>
  {:else}
    <p
      class="mt-2 flex h-9 items-center truncate font-figure text-2xl font-semibold tabular-nums pixel:text-4xl pixel:font-normal {valueClasses[
        tone
      ]}"
    >
      {value}
    </p>
  {/if}
  <p class="mt-1 truncate font-mono text-xs text-subtle" title={hint}>{hint}</p>
</div>
