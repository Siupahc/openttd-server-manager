<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import { t } from '../lib/i18n.svelte';
  import { THEMES, theme } from '../lib/theme.svelte';
  import Card from './Card.svelte';
  import LanguagePicker from './LanguagePicker.svelte';
</script>

<Card title={t('Appearance')} description={t('Theme and language of the control panel')}>
  <div class="space-y-5 p-4 sm:p-5">
    <div>
      <p class="label mb-2 text-subtle">{t('Theme')}</p>
      <div class="grid gap-3 sm:grid-cols-2" role="group" aria-label={t('Theme')}>
        {#each THEMES as option (option.value)}
          {@const selected = theme.current === option.value}
          <button
            type="button"
            aria-pressed={selected}
            class="flex items-start gap-3 rounded-lg border p-3 text-left transition-colors {selected
              ? 'border-accent/60 bg-accent/10'
              : 'border-line-strong hover:border-line-hover'}"
            onclick={() => theme.set(option.value)}
          >
            <span class="flex shrink-0 overflow-hidden rounded-md border border-line-strong" aria-hidden="true">
              {#each option.swatches as swatch (swatch)}
                <span class="h-10 w-4" style:background-color={swatch}></span>
              {/each}
            </span>
            <span class="min-w-0 flex-1">
              <span class="flex items-center gap-2 font-semibold text-fg-strong">
                {option.label}
                {#if selected}<Check class="size-4 text-accent-fg" />{/if}
              </span>
              <span class="mt-0.5 block text-xs text-muted">{t(option.description)}</span>
            </span>
          </button>
        {/each}
      </div>
      <p class="mt-2 text-xs text-subtle">{t('The theme is saved in this browser.')}</p>
    </div>

    <div class="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-4">
      <div class="min-w-0 text-sm">
        <p class="font-medium text-fg">{t('Language')}</p>
        <p class="text-xs text-subtle">
          {t('Saved with your account. OpenTTD settings use the wording of the game itself.')}
        </p>
      </div>
      <LanguagePicker />
    </div>
  </div>
</Card>
