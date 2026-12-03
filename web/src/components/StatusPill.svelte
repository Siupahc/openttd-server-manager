<script lang="ts">
  import type { Tone } from '../lib/status';

  let { tone, label, pulse = false }: { tone: Tone; label: string; pulse?: boolean } = $props();

  const pillClasses: Record<Tone, string> = {
    ok: 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300',
    info: 'border-sky-500/30 bg-sky-500/10 text-sky-300',
    warn: 'border-amber-500/30 bg-amber-500/10 text-amber-300',
    danger: 'border-rose-500/30 bg-rose-500/10 text-rose-300',
    neutral: 'border-zinc-700 bg-zinc-800/60 text-zinc-300',
  };

  const dotClasses: Record<Tone, string> = {
    ok: 'bg-emerald-400',
    info: 'bg-sky-400',
    warn: 'bg-amber-400',
    danger: 'bg-rose-400',
    neutral: 'bg-zinc-400',
  };
</script>

<span
  class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium whitespace-nowrap {pillClasses[
    tone
  ]}"
>
  <span class="relative flex size-2">
    {#if pulse}
      <span
        class="absolute inline-flex size-full animate-ping rounded-full opacity-60 motion-reduce:animate-none {dotClasses[
          tone
        ]}"
      ></span>
    {/if}
    <span class="relative inline-flex size-2 rounded-full {dotClasses[tone]}"></span>
  </span>
  {label}
</span>
