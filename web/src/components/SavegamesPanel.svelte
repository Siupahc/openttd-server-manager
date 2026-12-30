<script lang="ts">
  import HardDrive from '@lucide/svelte/icons/hard-drive';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Search from '@lucide/svelte/icons/search';
  import { onMount, untrack } from 'svelte';
  import { deleteSave, loadSave, type SaveFile, type SaveKind, type ServerView } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { rich, t, tn } from '../lib/i18n.svelte';
  import { SAVE_KINDS, SavesSession } from '../lib/saves.svelte';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import PillGroup from './PillGroup.svelte';
  import SaveNowCard from './SaveNowCard.svelte';
  import SaveRow from './SaveRow.svelte';
  import SaveUploader from './SaveUploader.svelte';
  import StartupPolicyCard from './StartupPolicyCard.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  type Filter = 'all' | SaveKind;
  type Action = 'load' | 'delete';

  const KINDS: readonly SaveKind[] = ['manual', 'autosave', 'scenario'];

  const session = untrack(() => new SavesSession(server.id));

  let filter = $state<Filter>('all');
  let query = $state('');
  let confirming = $state.raw<{ action: Action; file: SaveFile } | null>(null);
  let busy = $state(false);

  const files = $derived(session.files ?? []);
  const needle = $derived(query.trim().toLowerCase());
  const visible = $derived(
    files.filter(
      (file) =>
        (filter === 'all' || file.kind === filter) &&
        (!needle || file.name.toLowerCase().includes(needle)),
    ),
  );
  const pills = $derived([
    { value: 'all' as Filter, label: t('All'), count: files.length },
    ...KINDS.map((kind) => ({
      value: kind as Filter,
      label: t(SAVE_KINDS[kind].plural),
      count: files.filter((file) => file.kind === kind).length,
    })),
  ]);
  const loadBlocker = $derived.by((): string | null => {
    if (server.runtime.state !== 'running') return t('The server is not running.');
    return server.runtime.adminConnected ? null : t('Waiting for the Admin Port connection…');
  });

  /** Shown before the startup save is deleted. */
  const startupWarning = $derived(
    server.loadLatestAutosave
      ? t('This is the <strong>startup save</strong>. Without it, the server starts with a new map when there is no autosave.')
      : t('This is the <strong>startup save</strong>. Without it, the server starts with a new map.'),
  );

  onMount(() => session.start());

  function ask(action: Action, file: SaveFile): void {
    confirming = { action, file };
  }

  async function confirm(): Promise<void> {
    if (!confirming || busy) return;
    const { action, file } = confirming;
    busy = true;
    try {
      if (action === 'load') {
        const since = servers.mark();
        servers.upsert(await loadSave(server.id, file.path), since);
        toasts.success(t('Loading savegame'), file.path);
      } else {
        await deleteSave(server.id, file.path);
        toasts.success(t('Savegame deleted'), file.path);
        session.changed();
      }
    } catch (error) {
      if (!isUnauthorized(error)) {
        const title =
          action === 'load'
            ? t('Could not load {name}', { name: file.name })
            : t('Could not delete {name}', { name: file.name });
        toasts.error(title, errorMessage(error));
      }
    } finally {
      busy = false;
      confirming = null;
    }
  }

  /** A file dropped beside the dropzone must not make the browser navigate to it. */
  function ignoreFileDrop(event: DragEvent): void {
    if (event.dataTransfer?.types.includes('Files')) event.preventDefault();
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (only guards against stray file drops) -->
<div class="space-y-4" ondragover={ignoreFileDrop} ondrop={ignoreFileDrop}>
  <StartupPolicyCard {server} files={session.files} />

  <div class="grid items-start gap-4 lg:grid-cols-2">
    <SaveNowCard {server} files={session.files} onsaved={() => session.changed()} />
    <SaveUploader serverId={server.id} onuploaded={() => session.changed()} />
  </div>

  {#if session.error}
    <Alert title={session.files ? t('The list may be out of date') : t('Could not load the savegames')}>
      {session.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
        {t('Retry')}
      </button>
    </Alert>
  {/if}

  <Card title={t('Savegames')} description={t('Updated live')}>
    {#snippet actions()}
      <label class="relative">
        <span class="sr-only">{t('Search savegames by filename')}</span>
        <Search class="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-subtle" />
        <input type="search" class="input !w-44 !py-1 !pl-8 text-xs sm:!w-56" placeholder={t('Search filenames…')} bind:value={query} />
      </label>
      <button
        type="button"
        class="btn btn-secondary !px-2 !py-1.5"
        aria-label={t('Refresh the list')}
        title={t('Refresh')}
        disabled={session.loading}
        onclick={() => session.load()}
      >
        <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
      </button>
    {/snippet}

    <div class="border-b border-line px-4 py-3 sm:px-5">
      <PillGroup label={t('Savegame kind')} options={pills} value={filter} onselect={(next) => (filter = next)} />
    </div>

    {#if session.files === null}
      <p class="flex items-center justify-center gap-2 py-10 text-sm text-subtle" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          {t('Loading savegames…')}
        {:else}
          {t('The savegames are not available.')}
        {/if}
      </p>
    {:else if visible.length === 0}
      <div class="px-4 py-10 text-center text-sm text-subtle">
        <HardDrive class="mx-auto mb-2 size-6 text-faint" />
        {files.length === 0
          ? t('No savegame yet. Save the running game or upload a file.')
          : t('No savegame matches these filters.')}
      </div>
    {:else}
      <ul class="divide-y divide-line/70">
        {#each visible as file (file.path)}
          <SaveRow
            {server}
            {file}
            {loadBlocker}
            onload={() => ask('load', file)}
            ondelete={() => ask('delete', file)}
            onrenamed={() => session.changed()}
          />
        {/each}
      </ul>
    {/if}
  </Card>
</div>

{#if confirming}
  {@const { action, file } = confirming}
  <ConfirmModal
    title={action === 'load'
      ? t('Load “{name}” now?', { name: file.name })
      : t('Delete “{name}”?', { name: file.name })}
    confirmLabel={action === 'load' ? t('Load now') : t('Delete savegame')}
    {busy}
    confirmDisabled={action === 'load' && loadBlocker !== null}
    onconfirm={confirm}
    oncancel={() => {
      if (!busy) confirming = null;
    }}
  >
    {#if action === 'load'}
      <p>
        {#each rich(t('This <strong>replaces the active game</strong> for all connected players. Progress since the last save is lost.')) as part, index (index)}
          {#if part.slot === 'strong'}<strong class="text-fg">{part.text}</strong>{:else}{part.text}{/if}
        {/each}
      </p>
      {#if server.runtime.playerCount > 0}
        <p class="text-warn-fg">
          {tn('{count} player is connected.', '{count} players are connected.', server.runtime.playerCount)}
        </p>
      {/if}
      {#if loadBlocker}
        <p class="text-danger-fg">{loadBlocker}</p>
      {/if}
    {:else}
      <p>
        {#each rich(t('{file} is deleted permanently.')) as part, index (index)}
          {#if part.slot === 'file'}<code class="font-mono break-all text-fg">{file.path}</code>{:else}{part.text}{/if}
        {/each}
      </p>
      {#if file.path === server.startupSave}
        <p class="rounded-lg border border-warn/30 bg-warn/10 p-3 text-warn-fg">
          {#each rich(startupWarning) as part, index (index)}
            {#if part.slot === 'strong'}<strong>{part.text}</strong>{:else}{part.text}{/if}
          {/each}
        </p>
      {/if}
    {/if}
  </ConfirmModal>
{/if}
