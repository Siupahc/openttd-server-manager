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
    ok: 'text-emerald-300',
    info: 'text-sky-300',
    warn: 'text-amber-300',
    danger: 'text-rose-300',
    neutral: 'text-zinc-50',
  };
</script>

<div class="min-w-0 rounded-xl border border-zinc-800 bg-zinc-900/60 p-4">
  <div class="flex items-center justify-between gap-2 text-zinc-500">
    <span class="text-xs font-medium tracking-wide uppercase">{label}</span>
    <Icon class="size-4 shrink-0" />
  </div>
  <p class="mt-2 truncate text-2xl font-semibold tabular-nums {valueClasses[tone]}">{value}</p>
  <p class="mt-1 truncate font-mono text-xs text-zinc-500" title={hint}>{hint}</p>
</div>
