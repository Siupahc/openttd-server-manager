<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import MapIcon from '@lucide/svelte/icons/map';
  import type { SaveFile, ServerView, UpdateServerRequest } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { rich, t } from '../lib/i18n.svelte';
  import { startupLabel } from '../lib/server-meta';
  import { saveMetadata } from '../lib/server-actions';
  import { toasts } from '../lib/toasts.svelte';
  import Card from './Card.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    server: ServerView;
    /** The savegames, `null` while unknown. */
    files: readonly SaveFile[] | null;
  }

  let { server, files }: Props = $props();

  const id = $props.id();

  let busy = $state(false);

  const missing = $derived(
    server.startupSave !== '' &&
      files !== null &&
      !files.some((file) => file.path === server.startupSave),
  );

  async function update(request: UpdateServerRequest, success: string): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      await saveMetadata(server.id, request);
      toasts.success(success);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not change the startup policy'), errorMessage(error));
    } finally {
      busy = false;
    }
  }
</script>

<Card title={t('Startup policy')} description={t('What the server runs when it starts')}>
  <div class="space-y-4 p-4 sm:p-5">
    <div class="flex items-start justify-between gap-4">
      <div class="min-w-0 text-sm">
        <p id="{id}-latest" class="font-medium text-fg">{t('Always resume latest autosave on start')}</p>
        <p id="{id}-latest-help" class="text-xs text-subtle">
          {t('The startup save below is only used while there is no autosave.')}
        </p>
      </div>
      <div class="flex items-center gap-2">
        {#if busy}
          <LoaderCircle class="size-4 animate-spin text-subtle" />
        {/if}
        <Switch
          labelledby="{id}-latest"
          describedby="{id}-latest-help"
          checked={server.loadLatestAutosave}
          disabled={busy}
          onchange={(checked) =>
            update(
              { loadLatestAutosave: checked },
              checked ? t('The latest autosave will be resumed') : t('Latest autosave resume turned off'),
            )}
        />
      </div>
    </div>

    <div class="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-3">
      <div class="min-w-0 flex-1 basis-48">
        <p class="label text-subtle">{t('Next start')}</p>
        <p class="font-mono text-sm break-all text-fg-strong">{startupLabel(server)}</p>
      </div>
      {#if server.startupSave}
        <button
          type="button"
          class="btn btn-secondary"
          disabled={busy}
          onclick={() => update({ startupSave: '' }, t('Startup save cleared'))}
        >
          <MapIcon class="size-4" />
          {t('Use new map')}
        </button>
      {/if}
    </div>

    {#if missing}
      <p class="text-xs text-warn-fg" role="alert">
        {#each rich(t('The startup save {file} is not in the list any more.')) as part, index (index)}
          {#if part.slot === 'file'}<code class="font-mono break-all">{server.startupSave}</code>
          {:else}{part.text}{/if}
        {/each}
      </p>
    {/if}
  </div>
</Card>
