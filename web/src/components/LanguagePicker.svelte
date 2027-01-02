<script lang="ts">
  import Languages from '@lucide/svelte/icons/languages';
  import { auth } from '../lib/auth.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { i18n, isLocale, LOCALES, t } from '../lib/i18n.svelte';
  import { toasts } from '../lib/toasts.svelte';

  interface Props {
    /** A bare select for tight spots such as the sign in page. */
    compact?: boolean;
  }

  let { compact = false }: Props = $props();

  const id = $props.id();

  async function choose(event: Event & { currentTarget: HTMLSelectElement }): Promise<void> {
    const { value } = event.currentTarget;
    if (!isLocale(value) || value === i18n.current) return;
    try {
      await auth.setLanguage(value);
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.warning(t('Language not saved to your account'), errorMessage(error));
      }
    }
  }
</script>

<div class="flex items-center gap-2 {compact ? 'justify-center text-xs text-subtle' : 'text-sm'}">
  <label for="{id}-language" class="flex items-center gap-1.5 {compact ? '' : 'sr-only'}">
    <Languages class="size-3.5" aria-hidden="true" />
    <span class="sr-only">{t('Language')}</span>
  </label>
  <select
    id="{id}-language"
    class={compact
      ? 'rounded-md border border-line-strong bg-surface px-2 py-1 text-xs text-fg'
      : 'input w-auto min-w-40'}
    value={i18n.current}
    onchange={choose}
  >
    {#each LOCALES as option (option.value)}
      <option value={option.value} lang={option.value}>{option.label}</option>
    {/each}
  </select>
</div>
