<script lang="ts">
  import Archive from '@lucide/svelte/icons/archive';
  import ArchiveRestore from '@lucide/svelte/icons/archive-restore';
  import Download from '@lucide/svelte/icons/download';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import { onMount, untrack } from 'svelte';
  import {
    backupDownloadUrl,
    createBackup,
    deleteBackup,
    getBackups,
    restoreBackup,
    type BackupsResponse,
    type ServerView,
  } from '../lib/api';
  import { now } from '../lib/clock';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes, formatDateTime, formatRelative } from '../lib/format';
  import { msg, rich, t, tn } from '../lib/i18n.svelte';
  import { LiveResource } from '../lib/live.svelte';
  import { isActive } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import BackupScheduleCard from './BackupScheduleCard.svelte';
  import Card from './Card.svelte';
  import ConfirmModal from './ConfirmModal.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  const session = untrack(() => {
    const serverId = server.id;
    return new LiveResource<BackupsResponse>({
      fetch: async () => {
        const { schedule, backups } = await getBackups(serverId);
        return { schedule, backups: backups ?? [] };
      },
      events: ['server.backups_changed'],
      serverId,
    });
  });

  let includeAutosaves = $state(false);
  let creating = $state(false);
  let deleting = $state<string | null>(null);
  let busy = $state(false);
  /** The archive whose restoration is being confirmed. */
  let restoring = $state<string | null>(null);
  let restoreBusy = $state(false);

  const STOP_FIRST = msg('Stop the server before restoring a backup');
  const active = $derived(isActive(server.runtime.state));

  const backups = $derived(
    [...(session.data?.backups ?? [])].sort(
      (a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt) || b.name.localeCompare(a.name),
    ),
  );

  onMount(() => session.start());

  async function create(): Promise<void> {
    if (creating) return;
    creating = true;
    try {
      const file = await createBackup(server.id, includeAutosaves);
      toasts.success(t('Backup created'), `${file.name} · ${formatBytes(file.sizeBytes)}`);
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not create the backup'), errorMessage(error));
    } finally {
      creating = false;
    }
  }

  async function confirmRestore(): Promise<void> {
    if (restoring === null || restoreBusy || active) return;
    const name = restoring;
    restoreBusy = true;
    const since = servers.mark();
    try {
      const result = await restoreBackup(server.id, name);
      servers.upsert(result.server, since);
      const count = result.restoredFiles?.length ?? 0;
      toasts.success(
        t('Backup restored'),
        tn('{count} file restored from {name}', '{count} files restored from {name}', count, { name }),
      );
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not restore {name}', { name }), errorMessage(error));
    } finally {
      restoreBusy = false;
      restoring = null;
    }
  }

  async function confirmDelete(): Promise<void> {
    if (deleting === null || busy) return;
    const name = deleting;
    busy = true;
    try {
      await deleteBackup(server.id, name);
      toasts.success(t('Backup deleted'), name);
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not delete {name}', { name }), errorMessage(error));
    } finally {
      busy = false;
      deleting = null;
    }
  }
</script>

<div class="space-y-4">
  {#if session.error}
    <Alert title={session.data ? t('The backups may be out of date') : t('Could not load the backups')}>
      {session.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
        {t('Retry')}
      </button>
    </Alert>
  {/if}

  <div class="grid items-start gap-4 lg:grid-cols-2">
    <Card title={t('Backup now')} description={t('Archive the configuration, savegames and NewGRFs')}>
      <div class="space-y-3 p-4 sm:p-5">
        <label class="flex cursor-pointer items-center gap-2 text-sm text-fg-soft">
          <input type="checkbox" class="checkbox" disabled={creating} bind:checked={includeAutosaves} />
          {t('Include autosaves')}
        </label>
        <button type="button" class="btn btn-primary" disabled={creating} onclick={create}>
          {#if creating}
            <LoaderCircle class="size-4 animate-spin" />
            {t('Creating backup…')}
          {:else}
            <Archive class="size-4" />
            {t('Backup now')}
          {/if}
        </button>
        <p class="flex items-start gap-2 text-xs text-subtle">
          <ShieldCheck class="mt-px size-3.5 shrink-0 text-ok-fg" />
          <span>
            {#each rich(t('<code>secrets.cfg</code> is never included in backups, so keep your passwords elsewhere.')) as part, index (index)}
              {#if part.slot === 'code'}<code class="font-mono">{part.text}</code>{:else}{part.text}{/if}
            {/each}
          </span>
        </p>
      </div>
    </Card>

    {#if session.data}
      <BackupScheduleCard
        schedule={session.data.schedule}
        onsaved={(schedule) => {
          session.apply((current) => ({ ...current, schedule }));
          session.changed();
        }}
      />
    {/if}
  </div>

  <Card title={t('Archives')} description={t('Updated live')}>
    {#snippet actions()}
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

    {#if session.data === null}
      <p class="flex items-center justify-center gap-2 py-10 text-sm text-subtle" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          {t('Loading backups…')}
        {:else}
          {t('The backups are not available.')}
        {/if}
      </p>
    {:else if backups.length === 0}
      <div class="px-4 py-10 text-center text-sm text-subtle">
        <Archive class="mx-auto mb-2 size-6 text-faint" />
        {t('No backup yet.')}
      </div>
    {:else}
      {#if active}
        <p class="border-b border-line px-4 py-2 text-xs text-subtle sm:px-5">{t(STOP_FIRST)}.</p>
      {/if}
      <ul class="divide-y divide-line/70">
        {#each backups as file (file.name)}
          <li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
            <div class="min-w-0 flex-1 basis-64 space-y-1">
              <p class="font-mono text-sm break-all text-fg-strong">{file.name}</p>
              <p class="text-xs text-subtle">
                <span class="font-mono tabular-nums">{formatBytes(file.sizeBytes)}</span>
                · {formatRelative(file.createdAt, now())}
                · <time datetime={file.createdAt}>{formatDateTime(file.createdAt)}</time>
              </p>
            </div>
            <div class="flex items-center gap-1.5">
              <a
                class="btn btn-secondary !px-2.5 !py-1 text-xs"
                href={backupDownloadUrl(server.id, file.name)}
                download={file.name}
                aria-label={t('Download {name}', { name: file.name })}
              >
                <Download class="size-3.5" />
                {t('Download .tar.gz')}
              </a>
              <!-- Disabled buttons do not reliably show their own tooltip. -->
              <span title={active ? t(STOP_FIRST) : t('Restore this backup')}>
                <button
                  type="button"
                  class="btn btn-secondary !px-2.5 !py-1 text-xs"
                  aria-label={t('Restore {name}', { name: file.name })}
                  disabled={active || busy || restoreBusy}
                  onclick={() => (restoring = file.name)}
                >
                  <ArchiveRestore class="size-3.5" />
                  {t('Restore')}
                </button>
              </span>
              <button
                type="button"
                class="btn btn-secondary !px-2 !py-1.5 !text-danger-fg"
                aria-label={t('Delete {name}', { name: file.name })}
                title={t('Delete')}
                disabled={busy || restoreBusy}
                onclick={() => (deleting = file.name)}
              >
                <Trash2 class="size-3.5" />
              </button>
            </div>
          </li>
        {/each}
      </ul>
    {/if}
  </Card>
</div>

{#if deleting !== null}
  <ConfirmModal
    title={t('Delete this backup?')}
    confirmLabel={t('Delete backup')}
    {busy}
    onconfirm={confirmDelete}
    oncancel={() => {
      if (!busy) deleting = null;
    }}
  >
    <p>
      {#each rich(t('{file} is deleted permanently.')) as part, index (index)}
        {#if part.slot === 'file'}<code class="font-mono break-all text-fg">{deleting}</code>{:else}{part.text}{/if}
      {/each}
    </p>
  </ConfirmModal>
{/if}

{#if restoring !== null}
  <ConfirmModal
    title={t('Restore this backup?')}
    confirmLabel={restoreBusy ? t('Restoring…') : t('Restore backup')}
    busy={restoreBusy}
    confirmDisabled={active}
    onconfirm={confirmRestore}
    oncancel={() => {
      if (!restoreBusy) restoring = null;
    }}
  >
    <p>
      {#each rich(t('{file} is restored onto this server.')) as part, index (index)}
        {#if part.slot === 'file'}<code class="font-mono break-all text-fg">{restoring}</code>{:else}{part.text}{/if}
      {/each}
    </p>
    <p class="text-warn-fg">
      {#each rich(t('<strong>Replaces</strong> <code>openttd.cfg</code>, <code>private.cfg</code>, <code>save/</code>, <code>scenario/</code> and <code>newgrf/</code> with the contents of this archive.')) as part, index (index)}
        {#if part.slot === 'strong'}<strong>{part.text}</strong>
        {:else if part.slot === 'code'}<code class="font-mono">{part.text}</code>
        {:else}{part.text}{/if}
      {/each}
    </p>
    <p>
      {#each rich(t('<strong>Preserves</strong> <code>secrets.cfg</code> (passwords), the allocated ports and the bind addresses.')) as part, index (index)}
        {#if part.slot === 'strong'}<strong class="text-fg">{part.text}</strong>
        {:else if part.slot === 'code'}<code class="font-mono">{part.text}</code>
        {:else}{part.text}{/if}
      {/each}
    </p>
    {#if active}
      <p class="text-danger-fg" role="alert">{t(STOP_FIRST)}.</p>
    {/if}
  </ConfirmModal>
{/if}
