<script lang="ts">
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatDateTime, formatVersion, webUrl } from '../lib/format';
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
    if (!update) return { label: 'Unknown', tone: 'neutral' };
    if (update.updateAvailable) return { label: 'Update available', tone: 'info' };
    if (!update.enabled) return { label: 'Checks disabled', tone: 'neutral' };
    if (update.error) return { label: 'Check failed', tone: 'warn' };
    return update.latestVersion
      ? { label: 'Up to date', tone: 'ok' }
      : { label: 'Not checked yet', tone: 'neutral' };
  });

  const details = $derived.by((): Detail[] => {
    if (!update) return [];
    return [
      { label: 'Current version', value: formatVersion(update.currentVersion), mono: true },
      {
        label: 'Latest release',
        value: update.latestVersion ? formatVersion(update.latestVersion) : '—',
        mono: true,
      },
      { label: 'Published', value: update.publishedAt ? formatDateTime(update.publishedAt) : '—' },
      { label: 'Last checked', value: update.checkedAt ? formatDateTime(update.checkedAt) : 'Never' },
    ];
  });

  async function check(): Promise<void> {
    if (checking) return;
    checking = true;
    try {
      const result = await system.checkUpdate();
      if (result.error) toasts.warning('Update check failed', result.error);
      else if (result.updateAvailable) {
        toasts.info('Update available', formatVersion(result.latestVersion));
      } else if (result.enabled) toasts.success('The manager is up to date');
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error('Update check failed', errorMessage(error));
    } finally {
      checking = false;
    }
  }
</script>

<Card title="Manager Updates" description="Releases of this control panel">
  {#snippet actions()}
    <StatusPill tone={status.tone} label={status.label} />
    <button
      type="button"
      class="btn btn-secondary"
      disabled={checking || update?.enabled === false}
      onclick={check}
    >
      <RefreshCw class="size-4 {checking ? 'animate-spin' : ''}" />
      Check now
    </button>
  {/snippet}

  {#if update}
    <DetailList items={details} />
    <div class="space-y-3 border-t border-zinc-800 p-4 text-sm sm:px-5">
      {#if update.error}
        <Alert tone="warn" title="The last check failed">{update.error}</Alert>
      {/if}
      {#if !update.enabled}
        <p class="text-zinc-400">Update checks are disabled on this manager.</p>
      {/if}
      {#if releaseUrl}
        <a
          href={releaseUrl}
          target="_blank"
          rel="noopener noreferrer"
          class="inline-flex items-center gap-1 text-sky-300 underline underline-offset-2"
        >
          View the release on GitHub
          <ExternalLink class="size-3.5" />
        </a>
      {/if}
      {#if update.updateAvailable && update.releaseNotes}
        <details>
          <summary class="text-zinc-300">Release notes</summary>
          <p class="mt-2 max-h-60 overflow-y-auto text-xs break-words whitespace-pre-wrap text-zinc-400">{update.releaseNotes}</p>
        </details>
      {/if}
      <div class="space-y-1.5">
        <p class="text-xs text-zinc-500">
          To upgrade a Docker deployment, run next to your <code class="font-mono">docker-compose.yml</code>:
        </p>
        <CopyCommand command={UPDATE_COMMAND} />
      </div>
    </div>
  {:else}
    <p class="px-5 py-8 text-center text-sm text-zinc-500">
      {system.loading ? 'Loading the update status…' : 'The update status is unavailable.'}
    </p>
  {/if}
</Card>
