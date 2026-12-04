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

<section class="surface min-w-0">
  <header
    class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3 sm:px-5 pixel:border-b-2 pixel:border-black pixel:bg-raised pixel:shadow-[inset_2px_2px_0_var(--bevel-hi)]"
  >
    <div class="min-w-0">
      <h2 class="title text-sm font-semibold text-fg-strong signal:text-base signal:font-bold">{title}</h2>
      {#if description}
        <p class="text-xs text-subtle">{description}</p>
      {/if}
    </div>
    {#if actions}
      <div class="flex flex-wrap items-center gap-2">{@render actions()}</div>
    {/if}
  </header>
  {@render children()}
</section>
