<script lang="ts">
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatDateTime, formatVersion, webUrl } from '../lib/format';
  import { rich, t } from '../lib/i18n.svelte';
  import type { StatusView } from '../lib/status';
  import { system } from '../lib/system.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import { UPDATE_COMMAND } from '../lib/update';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import CopyCommand from './CopyCommand.svelte';
  import DetailList, { type Detail } from './DetailList.svelte';
  import StatusPill from './StatusPill.svelte';

  let checking = $state(false);

  const update = $derived(system.info?.update);
  const releaseUrl = $derived(webUrl(update?.releaseUrl));

  const status = $derived.by((): StatusView => {
    if (!update) return { label: t('Unknown'), tone: 'neutral' };
    if (update.updateAvailable) return { label: t('Update available'), tone: 'info' };
    if (!update.enabled) return { label: t('Checks disabled'), tone: 'neutral' };
    if (update.error) return { label: t('Check failed'), tone: 'warn' };
    return update.latestVersion
      ? { label: t('Up to date'), tone: 'ok' }
      : { label: t('Not checked yet'), tone: 'neutral' };
  });

  const details = $derived.by((): Detail[] => {
    if (!update) return [];
    return [
      { label: t('Current version'), value: formatVersion(update.currentVersion), mono: true },
      {
        label: t('Latest release'),
        value: update.latestVersion ? formatVersion(update.latestVersion) : '—',
        mono: true,
      },
      { label: t('Published'), value: update.publishedAt ? formatDateTime(update.publishedAt) : '—' },
      { label: t('Last checked'), value: update.checkedAt ? formatDateTime(update.checkedAt) : t('Never') },
    ];
  });

  async function check(): Promise<void> {
    if (checking) return;
    checking = true;
    try {
      const result = await system.checkUpdate();
      if (result.error) toasts.warning(t('Update check failed'), result.error);
      else if (result.updateAvailable) {
        toasts.info(t('Update available'), formatVersion(result.latestVersion));
      } else if (result.enabled) toasts.success(t('The manager is up to date'));
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Update check failed'), errorMessage(error));
    } finally {
      checking = false;
    }
  }
</script>

<Card title={t('Manager Updates')} description={t('Releases of this control panel')}>
  {#snippet actions()}
    <StatusPill tone={status.tone} label={status.label} />
    <button
      type="button"
      class="btn btn-secondary"
      disabled={checking || update?.enabled === false}
      onclick={check}
    >
      <RefreshCw class="size-4 {checking ? 'animate-spin' : ''}" />
      {t('Check now')}
    </button>
  {/snippet}

  {#if update}
    <DetailList items={details} />
    <div class="space-y-3 border-t border-line p-4 text-sm sm:px-5">
      {#if update.error}
        <Alert tone="warn" title={t('The last check failed')}>{update.error}</Alert>
      {/if}
      {#if !update.enabled}
        <p class="text-muted">{t('Update checks are disabled on this manager.')}</p>
      {/if}
      {#if releaseUrl}
        <a
          href={releaseUrl}
          target="_blank"
          rel="noopener noreferrer"
          class="inline-flex items-center gap-1 text-info-fg underline underline-offset-2"
        >
          {t('View the release on GitHub')}
          <ExternalLink class="size-3.5" />
        </a>
      {/if}
      {#if update.updateAvailable && update.releaseNotes}
        <details>
          <summary class="text-fg-soft">{t('Release notes')}</summary>
          <p class="mt-2 max-h-60 overflow-y-auto text-xs break-words whitespace-pre-wrap text-muted">{update.releaseNotes}</p>
        </details>
      {/if}
      <div class="space-y-1.5">
        <p class="text-xs text-subtle">
          {#each rich(t('To upgrade a Docker deployment, run next to your {file}:')) as part, index (index)}
            {#if part.slot === 'file'}<code class="font-mono">docker-compose.yml</code>
            {:else}{part.text}{/if}
          {/each}
        </p>
        <CopyCommand command={UPDATE_COMMAND} />
      </div>
    </div>
  {:else}
    <p class="px-5 py-8 text-center text-sm text-subtle">
      {system.loading ? t('Loading the update status…') : t('The update status is unavailable.')}
    </p>
  {/if}
</Card>
