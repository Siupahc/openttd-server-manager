<script lang="ts">
  import CircleAlert from '@lucide/svelte/icons/circle-alert';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import type { Snippet } from 'svelte';

  interface Props {
    tone?: 'danger' | 'warn';
    title?: string;
    children: Snippet;
  }

  let { tone = 'danger', title, children }: Props = $props();

  const Icon = $derived(tone === 'danger' ? CircleAlert : TriangleAlert);
</script>

<div
  role="alert"
  class="flex items-start gap-3 rounded-xl border p-3 text-sm {tone === 'danger'
    ? 'border-rose-500/30 bg-rose-500/10 text-rose-200'
    : 'border-amber-500/30 bg-amber-500/10 text-amber-200'}"
>
  <Icon class="mt-0.5 size-4.5 shrink-0" />
  <div class="min-w-0 flex-1 break-words">
    {#if title}
      <p class="font-semibold">{title}</p>
    {/if}
    {@render children()}
  </div>
</div>
