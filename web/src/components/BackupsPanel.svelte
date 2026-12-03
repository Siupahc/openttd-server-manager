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

  const STOP_FIRST = 'Stop the server before restoring a backup';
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
      toasts.success('Backup created', `${file.name} · ${formatBytes(file.sizeBytes)}`);
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error('Could not create the backup', errorMessage(error));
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
      toasts.success('Backup restored', `${count} ${count === 1 ? 'file' : 'files'} restored from ${name}`);
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not restore ${name}`, errorMessage(error));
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
      toasts.success('Backup deleted', name);
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not delete ${name}`, errorMessage(error));
    } finally {
      busy = false;
      deleting = null;
    }
  }
</script>

<div class="space-y-4">
  {#if session.error}
    <Alert title={session.data ? 'The backups may be out of date' : 'Could not load the backups'}>
      {session.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
        Retry
      </button>
    </Alert>
  {/if}

  <div class="grid items-start gap-4 lg:grid-cols-2">
    <Card title="Backup now" description="Archive the configuration, savegames and NewGRFs">
      <div class="space-y-3 p-4 sm:p-5">
        <label class="flex cursor-pointer items-center gap-2 text-sm text-zinc-300">
          <input type="checkbox" class="checkbox" disabled={creating} bind:checked={includeAutosaves} />
          Include autosaves
        </label>
        <button type="button" class="btn btn-primary" disabled={creating} onclick={create}>
          {#if creating}
            <LoaderCircle class="size-4 animate-spin" />
            Creating backup…
          {:else}
            <Archive class="size-4" />
            Backup now
          {/if}
        </button>
        <p class="flex items-start gap-2 text-xs text-zinc-500">
          <ShieldCheck class="mt-px size-3.5 shrink-0 text-emerald-400" />
          <span><code class="font-mono">secrets.cfg</code> is never included in backups, so keep your passwords elsewhere.</span>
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

  <Card title="Archives" description="Updated live">
    {#snippet actions()}
      <button
        type="button"
        class="btn btn-secondary !px-2 !py-1.5"
        aria-label="Refresh the list"
        title="Refresh"
        disabled={session.loading}
        onclick={() => session.load()}
      >
        <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
      </button>
    {/snippet}

    {#if session.data === null}
      <p class="flex items-center justify-center gap-2 py-10 text-sm text-zinc-500" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          Loading backups…
        {:else}
          The backups are not available.
        {/if}
      </p>
    {:else if backups.length === 0}
      <div class="px-4 py-10 text-center text-sm text-zinc-500">
        <Archive class="mx-auto mb-2 size-6 text-zinc-700" />
        No backup yet.
      </div>
    {:else}
      {#if active}
        <p class="border-b border-zinc-800 px-4 py-2 text-xs text-zinc-500 sm:px-5">{STOP_FIRST}.</p>
      {/if}
      <ul class="divide-y divide-zinc-800/70">
        {#each backups as file (file.name)}
          <li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
            <div class="min-w-0 flex-1 basis-64 space-y-1">
              <p class="font-mono text-sm break-all text-zinc-100">{file.name}</p>
              <p class="text-xs text-zinc-500">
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
                aria-label="Download {file.name}"
              >
                <Download class="size-3.5" />
                Download .tar.gz
              </a>
              <!-- Disabled buttons do not reliably show their own tooltip. -->
              <span title={active ? STOP_FIRST : 'Restore this backup'}>
                <button
                  type="button"
                  class="btn btn-secondary !px-2.5 !py-1 text-xs"
                  aria-label="Restore {file.name}"
                  disabled={active || busy || restoreBusy}
                  onclick={() => (restoring = file.name)}
                >
                  <ArchiveRestore class="size-3.5" />
                  Restore
                </button>
              </span>
              <button
                type="button"
                class="btn btn-secondary !px-2 !py-1.5 !text-rose-300"
                aria-label="Delete {file.name}"
                title="Delete"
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
    title="Delete this backup?"
    confirmLabel="Delete backup"
    {busy}
    onconfirm={confirmDelete}
    oncancel={() => {
      if (!busy) deleting = null;
    }}
  >
    <p><code class="font-mono break-all text-zinc-200">{deleting}</code> is deleted permanently.</p>
  </ConfirmModal>
{/if}

{#if restoring !== null}
  <ConfirmModal
    title="Restore this backup?"
    confirmLabel={restoreBusy ? 'Restoring…' : 'Restore backup'}
    busy={restoreBusy}
    confirmDisabled={active}
    onconfirm={confirmRestore}
    oncancel={() => {
      if (!restoreBusy) restoring = null;
    }}
  >
    <p><code class="font-mono break-all text-zinc-200">{restoring}</code> is restored onto this server.</p>
    <p class="text-amber-300">
      <strong>Replaces</strong> <code class="font-mono">openttd.cfg</code>,
      <code class="font-mono">private.cfg</code>, <code class="font-mono">save/</code>,
      <code class="font-mono">scenario/</code> and <code class="font-mono">newgrf/</code> with the
      contents of this archive.
    </p>
    <p>
      <strong class="text-zinc-200">Preserves</strong> <code class="font-mono">secrets.cfg</code>
      (passwords), the allocated ports and the bind addresses.
    </p>
    {#if active}
      <p class="text-rose-300" role="alert">{STOP_FIRST}.</p>
    {/if}
  </ConfirmModal>
{/if}
