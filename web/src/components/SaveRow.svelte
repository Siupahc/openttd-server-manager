<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Download from '@lucide/svelte/icons/download';
  import Flag from '@lucide/svelte/icons/flag';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Pencil from '@lucide/svelte/icons/pencil';
  import Play from '@lucide/svelte/icons/play';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import { tick } from 'svelte';
  import { renameSave, saveDownloadUrl, type SaveFile, type ServerView } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes, formatDateTime } from '../lib/format';
  import { msg, t } from '../lib/i18n.svelte';
  import { saveMetadata } from '../lib/server-actions';
  import { checkSaveStem, extensionOf, SAVE_KINDS, splitSaveName } from '../lib/saves.svelte';
  import { toasts } from '../lib/toasts.svelte';

  interface Props {
    server: ServerView;
    file: SaveFile;
    /** Why the file cannot be loaded into the game right now. */
    loadBlocker: string | null;
    onload: () => void;
    ondelete: () => void;
    onrenamed: () => void;
  }

  let { server, file, loadBlocker, onload, ondelete, onrenamed }: Props = $props();

  const id = $props.id();

  let renaming = $state(false);
  let stem = $state('');
  let busy = $state<'rename' | 'startup' | null>(null);
  let failure = $state<string | null>(null);
  let input = $state<HTMLInputElement>();
  let renameButton = $state<HTMLButtonElement>();

  const kind = $derived(SAVE_KINDS[file.kind]);
  const startup = $derived(file.path === server.startupSave);
  const extension = $derived(extensionOf(file));
  const invalid = $derived(renaming ? checkSaveStem(stem) : undefined);
  /** Vanilla OpenTTD cannot read what JGRPP wrote. */
  const incompatible = $derived(file.flavor === 'jgrpp' && server.flavor === 'vanilla');
  const INCOMPATIBLE = msg('JGRPP savegames cannot be loaded on Vanilla OpenTTD');

  async function startRename(): Promise<void> {
    stem = splitSaveName(file.name)?.stem ?? file.name;
    failure = null;
    renaming = true;
    await tick();
    input?.focus();
    input?.select();
  }

  async function stopRename(): Promise<void> {
    renaming = false;
    failure = null;
    await tick();
    renameButton?.focus();
  }

  async function submitRename(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy || invalid) return;
    const newName = `${stem}${extension}`;
    if (newName === file.name) {
      await stopRename();
      return;
    }
    busy = 'rename';
    failure = null;
    try {
      const renamed = await renameSave(server.id, file.path, newName);
      toasts.success(t('Savegame renamed'), `${file.name} → ${renamed.name}`);
      renaming = false;
      onrenamed();
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      busy = null;
    }
  }

  async function toggleStartup(): Promise<void> {
    if (busy) return;
    const next = startup ? '' : file.path;
    busy = 'startup';
    try {
      await saveMetadata(server.id, { startupSave: next });
      toasts.success(next ? t('Startup save set') : t('Startup save cleared'), next || undefined);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not change the startup save'), errorMessage(error));
    } finally {
      busy = null;
    }
  }
</script>

<li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
  <div class="min-w-0 flex-1 basis-64 space-y-1">
    {#if renaming}
      <form class="space-y-1" novalidate onsubmit={submitRename}>
        <div class="flex flex-wrap items-center gap-2">
          <label for="{id}-name" class="sr-only">{t('New name for {name}', { name: file.name })}</label>
          <input
            bind:this={input}
            id="{id}-name"
            type="text"
            class="input flex-1 basis-40 !py-1 font-mono"
            autocomplete="off"
            spellcheck="false"
            aria-invalid={invalid !== undefined || failure !== null}
            aria-describedby="{id}-help"
            disabled={busy !== null}
            bind:value={stem}
            oninput={() => (failure = null)}
            onkeydown={(event) => {
              if (event.key === 'Escape') void stopRename();
            }}
          />
          <span class="font-mono text-sm text-subtle">{extension}</span>
          <button type="submit" class="btn btn-primary !px-2.5 !py-1 text-xs" disabled={busy !== null || invalid !== undefined}>
            {#if busy === 'rename'}
              <LoaderCircle class="size-3.5 animate-spin" />
            {/if}
            {t('Rename')}
          </button>
          <button type="button" class="btn btn-secondary !px-2.5 !py-1 text-xs" disabled={busy !== null} onclick={stopRename}>
            {t('Cancel')}
          </button>
        </div>
        <p id="{id}-help" class="text-xs break-words text-danger-fg" role="alert">{failure ?? invalid ?? ''}</p>
      </form>
    {:else}
      <div class="flex flex-wrap items-center gap-2">
        <span class="min-w-0 font-mono text-sm break-all text-fg-strong">{file.name}</span>
        <span class="badge {kind.classes}">{t(kind.label)}</span>
        {#if file.flavor === 'jgrpp'}
          <span class="badge !tone-special" title={t("Written by JGR's Patch Pack")}>JGRPP</span>
        {/if}
        {#if startup}
          <span class="badge !border-accent/40 !bg-accent/15 !text-accent-fg">
            <Flag class="size-3" />
            {t('Startup')}
          </span>
        {/if}
      </div>
    {/if}
    <p class="text-xs text-subtle">
      <span class="font-mono tabular-nums">{formatBytes(file.sizeBytes)}</span>
      · <time datetime={file.modifiedAt}>{formatDateTime(file.modifiedAt)}</time>
    </p>
    {#if incompatible}
      <p class="text-xs text-warn-fg">{t(INCOMPATIBLE)}.</p>
    {/if}
  </div>

  <div class="flex flex-wrap items-center gap-1.5">
    <button
      type="button"
      class="btn btn-secondary !px-2.5 !py-1 text-xs {startup ? '!text-accent-fg' : ''}"
      title={startup
        ? t('Start with a new map instead')
        : incompatible
          ? t(INCOMPATIBLE)
          : t('Load this file when the server starts')}
      disabled={busy !== null || (incompatible && !startup)}
      onclick={toggleStartup}
    >
      {#if busy === 'startup'}
        <LoaderCircle class="size-3.5 animate-spin" />
      {:else if startup}
        <Check class="size-3.5" />
      {:else}
        <Flag class="size-3.5" />
      {/if}
      {startup ? t('Clear startup') : t('Set as startup')}
    </button>
    <button
      type="button"
      class="btn btn-secondary !px-2.5 !py-1 text-xs"
      title={incompatible ? t(INCOMPATIBLE) : (loadBlocker ?? t('Replace the running game with this file'))}
      disabled={loadBlocker !== null || incompatible || busy !== null}
      onclick={onload}
    >
      <Play class="size-3.5" />
      {t('Load now')}
    </button>
    <a
      class="btn btn-secondary !px-2 !py-1.5"
      href={saveDownloadUrl(server.id, file.path)}
      download={file.name}
      aria-label={t('Download {name}', { name: file.name })}
      title={t('Download')}
    >
      <Download class="size-3.5" />
    </a>
    <button
      bind:this={renameButton}
      type="button"
      class="btn btn-secondary !px-2 !py-1.5"
      aria-label={t('Rename {name}', { name: file.name })}
      title={t('Rename')}
      disabled={renaming || busy !== null}
      onclick={startRename}
    >
      <Pencil class="size-3.5" />
    </button>
    <button
      type="button"
      class="btn btn-secondary !px-2 !py-1.5 !text-danger-fg"
      aria-label={t('Delete {name}', { name: file.name })}
      title={t('Delete')}
      disabled={busy !== null}
      onclick={ondelete}
    >
      <Trash2 class="size-3.5" />
    </button>
  </div>
</li>
