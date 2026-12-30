<script lang="ts">
  import type { Snippet } from 'svelte';
  import { t } from '../lib/i18n.svelte';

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
  <label for={id} class="mb-1 block text-sm font-medium text-fg-soft">
    {label}
    {#if optional}
      <span class="font-normal text-subtle">{t('(optional)')}</span>
    {/if}
  </label>
  {@render children()}
  <p id="{id}-help" class="mt-1 text-xs {error ? 'text-danger-fg' : 'text-subtle'}">
    {error ?? hint ?? ''}
  </p>
</div>
