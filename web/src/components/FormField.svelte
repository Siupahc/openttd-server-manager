<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    /** Id of the control rendered by `children`; help text is `<id>-help`. */
    id: string;
    label: string;
    hint?: string;
    error?: string;
    optional?: boolean;
    class?: string;
    children: Snippet;
  }

  let { id, label, hint, error, optional = false, class: className = '', children }: Props = $props();
</script>

<div class="min-w-0 {className}">
  <label for={id} class="mb-1 block text-sm font-medium text-zinc-300">
    {label}
    {#if optional}
      <span class="font-normal text-zinc-500">(optional)</span>
    {/if}
  </label>
  {@render children()}
  <p id="{id}-help" class="mt-1 text-xs {error ? 'text-rose-300' : 'text-zinc-500'}">
    {error ?? hint ?? ''}
  </p>
</div>
