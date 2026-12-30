<script lang="ts">
  import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import X from '@lucide/svelte/icons/x';
  import { formatVersion, webUrl } from '../lib/format';
  import { rich, t } from '../lib/i18n.svelte';
  import { system } from '../lib/system.svelte';
  import { UPDATE_COMMAND } from '../lib/update';
  import CopyCommand from './CopyCommand.svelte';

  const DISMISSED_KEY = 'ottd.update.dismissed';

  function readDismissed(): string | null {
    try {
      return sessionStorage.getItem(DISMISSED_KEY);
    } catch {
      return null;
    }
  }

  let dismissed = $state(readDismissed());

  const update = $derived(system.info?.update);
  const releaseUrl = $derived(webUrl(update?.releaseUrl));

  function dismiss(version: string): void {
    dismissed = version;
    try {
      sessionStorage.setItem(DISMISSED_KEY, version);
    } catch {
      // The banner then comes back after a reload.
    }
  }
</script>

{#if update?.updateAvailable && update.latestVersion !== dismissed}
  <div
    role="status"
    class="mb-4 flex items-start gap-3 rounded-xl border border-accent/30 bg-linear-to-r from-accent/10 to-warn/10 p-3 text-sm text-accent-fg sm:mb-6"
  >
    <CircleArrowUp class="mt-0.5 size-4.5 shrink-0 text-accent-fg" />
    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-2">
      <p class="min-w-0 break-words">
        {#each rich(t('New version available: {version}')) as part, index (index)}
          {#if part.slot === 'version'}<strong class="font-mono">{formatVersion(update.latestVersion)}</strong>
          {:else}{part.text}{/if}
        {/each}
        <span class="text-muted">
          {#each rich(t('(current: {version})')) as part, index (index)}
            {#if part.slot === 'version'}<span class="font-mono">{formatVersion(update.currentVersion)}</span>
            {:else}{part.text}{/if}
          {/each}
        </span>
      </p>
      {#if releaseUrl}
        <a
          href={releaseUrl}
          target="_blank"
          rel="noopener noreferrer"
          class="inline-flex items-center gap-1 text-info-fg underline underline-offset-2"
        >
          {t('GitHub release')}
          <ExternalLink class="size-3.5" />
        </a>
      {/if}
      <CopyCommand command={UPDATE_COMMAND} />
    </div>
    <button
      type="button"
      class="rounded-md p-1 text-muted hover:bg-raised hover:text-fg-strong"
      aria-label={t('Dismiss the update notice')}
      title={t('Dismiss')}
      onclick={() => dismiss(update.latestVersion)}
    >
      <X class="size-4" />
    </button>
  </div>
{/if}
