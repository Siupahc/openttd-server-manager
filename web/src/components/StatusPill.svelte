<script lang="ts">
  import type { Tone } from '../lib/status';

  let { tone, label, pulse = false }: { tone: Tone; label: string; pulse?: boolean } = $props();

  const pillClasses: Record<Tone, string> = {
    ok: 'tone-ok',
    info: 'tone-info',
    warn: 'tone-warn',
    danger: 'tone-danger',
    neutral: 'tone-neutral',
  };

  const dotClasses: Record<Tone, string> = {
    ok: 'bg-ok',
    info: 'bg-info',
    warn: 'bg-warn',
    danger: 'bg-danger',
    neutral: 'bg-muted',
  };
</script>

<span
  class="inline-flex items-center gap-1.5 rounded-pill border px-2.5 py-0.5 text-xs font-medium whitespace-nowrap signal:font-label signal:font-bold signal:tracking-widest signal:uppercase pixel:font-label pixel:text-[10px] {pillClasses[
    tone
  ]}"
>
  <span class="relative flex size-2">
    {#if pulse}
      <span
        class="absolute inline-flex size-full animate-ping rounded-pill opacity-60 motion-reduce:animate-none {dotClasses[
          tone
        ]}"
      ></span>
    {/if}
    <span class="relative inline-flex size-2 rounded-pill {dotClasses[tone]}"></span>
  </span>
  {label}
</span>
