<script lang="ts">
  import { link } from '../lib/router.svelte';
  import { openttdView, type Tone } from '../lib/status';
  import { system } from '../lib/system.svelte';

  const view = $derived(openttdView(system.info, system.error));
  const detail = $derived(
    !system.error && system.info?.openttdAvailable
      ? // The reported version already starts with the product name.
        system.info.openttdVersion.replace(/^OpenTTD\s+/, '') || view.label
      : view.label,
  );

  const textClasses: Record<Tone, string> = {
    ok: 'text-emerald-300',
    info: 'text-sky-300',
    warn: 'text-amber-300',
    danger: 'text-rose-300',
    neutral: 'text-zinc-400',
  };
</script>

<a
  href="/system"
  use:link
  title="OpenTTD runtime: {detail}"
  class="flex min-w-0 items-center gap-2 rounded-lg border border-zinc-800 bg-zinc-900 px-2.5 py-1 text-xs transition-colors hover:border-zinc-700"
>
  <span class="text-zinc-500">OpenTTD</span>
  <span class="max-w-32 truncate font-mono {textClasses[view.tone]}">{detail}</span>
</a>
