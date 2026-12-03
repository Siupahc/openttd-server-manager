<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    title: string;
    description?: string;
    actions?: Snippet;
    children: Snippet;
  }

  let { title, description, actions, children }: Props = $props();
</script>

<section class="min-w-0 rounded-xl border border-zinc-800 bg-zinc-900/60">
  <header class="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-800 px-4 py-3 sm:px-5">
    <div class="min-w-0">
      <h2 class="text-sm font-semibold text-zinc-100">{title}</h2>
      {#if description}
        <p class="text-xs text-zinc-500">{description}</p>
      {/if}
    </div>
    {#if actions}
      <div class="flex flex-wrap items-center gap-2">{@render actions()}</div>
    {/if}
  </header>
  {@render children()}
</section>
