<script lang="ts">
  import ArrowDown from '@lucide/svelte/icons/arrow-down';
  import ArrowUp from '@lucide/svelte/icons/arrow-up';
  import Blocks from '@lucide/svelte/icons/blocks';
  import Info from '@lucide/svelte/icons/info';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Plus from '@lucide/svelte/icons/plus';
  import Save from '@lucide/svelte/icons/save';
  import Search from '@lucide/svelte/icons/search';
  import X from '@lucide/svelte/icons/x';
  import { onMount, untrack } from 'svelte';
  import {
    getServerNewGRFs,
    putServerNewGRFs,
    type LibraryNewGRF,
    type NewGRFSelection,
    type ServerNewGRFEntry,
    type ServerView,
  } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { rich, t } from '../lib/i18n.svelte';
  import { LiveResource } from '../lib/live.svelte';
  import {
    formatParams,
    libraryResource,
    MAX_ACTIVE_NEWGRFS,
    newGRFKey,
    parseParams,
  } from '../lib/newgrfs';
  import { link, router } from '../lib/router.svelte';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import Checksum from './Checksum.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  const id = $props.id();

  type Row = Omit<ServerNewGRFEntry, 'params'> & {
    /** Keeps list items apart, even duplicates from a hand edited config. */
    uid: string;
    paramsText: string;
  };

  const active = untrack(() => {
    const serverId = server.id;
    return new LiveResource<readonly ServerNewGRFEntry[]>({
      fetch: async () => (await getServerNewGRFs(serverId)).entries ?? [],
      events: ['newgrfs.changed', 'server.config_changed'],
      serverId,
    });
  });
  const library = libraryResource();

  /** Unsaved edits, along with the saved list they started from. */
  let draft = $state.raw<{ rows: readonly Row[]; base: string } | null>(null);
  let saving = $state(false);
  let query = $state('');

  function toRow(entry: ServerNewGRFEntry, index: number): Row {
    const { params, ...rest } = entry;
    return { ...rest, uid: `saved-${index}`, paramsText: formatParams(params ?? []) };
  }

  function signature(rows: readonly Row[]): string {
    return JSON.stringify(rows.map((row) => [newGRFKey(row), row.paramsText]));
  }

  const saved = $derived((active.data ?? []).map(toRow));
  const savedSignature = $derived(signature(saved));
  const rows = $derived(draft?.rows ?? saved);
  const dirty = $derived(draft !== null);
  $effect(() => router.guard(() => dirty));
  const outdated = $derived(draft !== null && draft.base !== savedSignature);
  const libraryKeys = $derived(library.data ? new Set(library.data.map(newGRFKey)) : null);
  const parsed = $derived(rows.map((row) => parseParams(row.paramsText)));
  const invalid = $derived(parsed.some((result) => 'error' in result));
  const missingCount = $derived(rows.filter(isMissing).length);
  const usedIds = $derived(new Set(rows.map((row) => row.grfid.toUpperCase())));
  const available = $derived(
    (library.data ?? []).filter((item) => !usedIds.has(item.grfid.toUpperCase())),
  );
  const needle = $derived(query.trim().toLowerCase());
  const matches = $derived(
    needle
      ? available.filter((item) =>
          [item.name, item.grfid, item.filename].some((text) => text.toLowerCase().includes(needle)),
        )
      : available,
  );
  const full = $derived(rows.length >= MAX_ACTIVE_NEWGRFS);

  onMount(() => {
    const cleanups = [library.start(), active.start()];
    return () => {
      for (const cleanup of cleanups) cleanup();
    };
  });

  function isMissing(row: Row): boolean {
    return libraryKeys ? !libraryKeys.has(newGRFKey(row)) : !row.inLibrary;
  }

  function edit(next: readonly Row[]): void {
    const base = draft?.base ?? savedSignature;
    draft = signature(next) === savedSignature ? null : { rows: next, base };
  }

  function move(index: number, offset: -1 | 1): void {
    const next = [...rows];
    const [row] = next.splice(index, 1);
    next.splice(index + offset, 0, row);
    edit(next);
  }

  function remove(index: number): void {
    edit(rows.filter((_, position) => position !== index));
  }

  function setParams(index: number, paramsText: string): void {
    edit(rows.map((row, position) => (position === index ? { ...row, paramsText } : row)));
  }

  function add(item: LibraryNewGRF): void {
    if (full || saving) return;
    const { grfid, md5, filename, name } = item;
    const uid = `added-${newGRFKey(item)}`;
    edit([...rows, { uid, grfid, md5, filename, name, inLibrary: true, paramsText: '' }]);
  }

  async function save(): Promise<void> {
    if (saving || !dirty || invalid || missingCount > 0) return;
    const entries: NewGRFSelection[] = [];
    for (const [index, row] of rows.entries()) {
      const result = parsed[index];
      if ('error' in result) return;
      entries.push({ grfid: row.grfid, md5: row.md5, params: result.params });
    }
    saving = true;
    try {
      const since = servers.mark();
      const response = await putServerNewGRFs(server.id, entries);
      servers.upsert(response.server, since);
      active.apply(() => response.entries ?? []);
      draft = null;
      library.changed();
      toasts.success(t('NewGRFs saved'), t('They apply to newly generated games.'));
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not save the NewGRFs'), errorMessage(error));
    } finally {
      saving = false;
    }
  }
</script>

<div class="space-y-4">
  <div class="flex items-start gap-3 rounded-xl border border-info/30 bg-info/10 p-3 text-sm text-info-fg">
    <Info class="mt-0.5 size-4.5 shrink-0" />
    <p class="min-w-0">
      {#each rich(t('NewGRF changes apply when a <strong>new game is generated</strong>. Existing savegames carry their own NewGRFs and keep using them.')) as part, index (index)}
        {#if part.slot === 'strong'}<strong>{part.text}</strong>{:else}{part.text}{/if}
      {/each}
    </p>
  </div>

  {#if active.error}
    <Alert title={active.data ? t('The list may be out of date') : t('Could not load the active NewGRFs')}>
      {active.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => active.load()}>
        {t('Retry')}
      </button>
    </Alert>
  {/if}

  <div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_24rem]">
    <Card title={t('Active NewGRFs')} description={t('Loaded from top to bottom')}>
      {#snippet actions()}
        {#if dirty}
          <span class="badge !tone-warn">{t('Unsaved changes')}</span>
          <button type="button" class="btn btn-secondary !px-2.5 !py-1 text-xs" disabled={saving} onclick={() => (draft = null)}>
            {t('Discard')}
          </button>
        {/if}
        <button
          type="button"
          class="btn btn-primary !px-2.5 !py-1 text-xs"
          disabled={!dirty || saving || invalid || missingCount > 0}
          onclick={save}
        >
          {#if saving}
            <LoaderCircle class="size-3.5 animate-spin" />
          {:else}
            <Save class="size-3.5" />
          {/if}
          {t('Save Changes')}
        </button>
      {/snippet}

      {#if outdated}
        <p class="border-b border-warn/20 bg-warn/10 px-4 py-2 text-xs text-warn-fg sm:px-5" role="alert">
          {t('The saved list changed while you were editing. Saving overwrites it; discard to see it.')}
        </p>
      {/if}
      {#if dirty && missingCount > 0}
        <p class="border-b border-danger/20 bg-danger/10 px-4 py-2 text-xs text-danger-fg sm:px-5" role="alert">
          {t('Remove the NewGRFs missing from the library, or upload them again, before saving.')}
        </p>
      {/if}

      {#if active.data === null}
        <p class="flex items-center justify-center gap-2 py-10 text-sm text-subtle" role="status">
          {#if active.loading}
            <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
            {t('Loading NewGRFs…')}
          {:else}
            {t('The active NewGRFs are not available.')}
          {/if}
        </p>
      {:else if rows.length === 0}
        <div class="px-4 py-10 text-center text-sm text-subtle">
          <Blocks class="mx-auto mb-2 size-6 text-faint" />
          {t('No NewGRF is active on this server.')}
        </div>
      {:else}
        <ol class="divide-y divide-line/70">
          {#each rows as row, index (row.uid)}
            {@const result = parsed[index]}
            {@const problem = 'error' in result ? result.error : undefined}
            <li class="flex items-start gap-3 px-4 py-3 sm:px-5">
              <span class="mt-0.5 w-6 shrink-0 text-right font-mono text-xs text-subtle tabular-nums">{index + 1}</span>
              <div class="min-w-0 flex-1 space-y-1.5">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="min-w-0 text-sm font-medium break-words text-fg-strong">{row.name || row.filename || row.grfid}</span>
                  <span class="badge font-mono" title="GRF ID">{row.grfid}</span>
                  {#if isMissing(row)}
                    <span class="badge !border-danger/40 !bg-danger/15 !text-danger-fg">{t('Missing from library')}</span>
                  {/if}
                </div>
                <p class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-subtle">
                  <span class="font-mono break-all">{row.filename}</span>
                  {#if row.md5}
                    <span>MD5 <Checksum md5={row.md5} /></span>
                  {/if}
                </p>
                <div class="flex flex-wrap items-center gap-2">
                  <label for="{id}-params-{index}" class="text-xs text-subtle">{t('Parameters')}</label>
                  <input
                    id="{id}-params-{index}"
                    type="text"
                    class="input flex-1 basis-40 !py-1 font-mono text-xs"
                    placeholder={t('None, or e.g. 1, 0, 42')}
                    autocomplete="off"
                    spellcheck="false"
                    aria-invalid={problem !== undefined}
                    aria-describedby={problem ? `${id}-problem-${index}` : undefined}
                    disabled={saving}
                    value={row.paramsText}
                    oninput={(event) => setParams(index, event.currentTarget.value)}
                  />
                </div>
                {#if problem}
                  <p id="{id}-problem-{index}" class="text-xs text-danger-fg" role="alert">{problem}</p>
                {/if}
              </div>
              <div class="flex shrink-0 flex-col gap-1 sm:flex-row">
                <button type="button" class="btn btn-secondary !px-2 !py-1.5" aria-label={t('Move {name} up', { name: row.name })} title={t('Move up')} disabled={saving || index === 0} onclick={() => move(index, -1)}>
                  <ArrowUp class="size-3.5" />
                </button>
                <button type="button" class="btn btn-secondary !px-2 !py-1.5" aria-label={t('Move {name} down', { name: row.name })} title={t('Move down')} disabled={saving || index === rows.length - 1} onclick={() => move(index, 1)}>
                  <ArrowDown class="size-3.5" />
                </button>
                <button type="button" class="btn btn-secondary !px-2 !py-1.5 !text-danger-fg" aria-label={t('Remove {name}', { name: row.name })} title={t('Remove')} disabled={saving} onclick={() => remove(index)}>
                  <X class="size-3.5" />
                </button>
              </div>
            </li>
          {/each}
        </ol>
      {/if}
    </Card>

    <Card
      title={t('Add from library')}
      description={full ? t('At most {max} can be active', { max: MAX_ACTIVE_NEWGRFS }) : t('NewGRFs not active yet')}
    >
      {#snippet actions()}
        <a href="/newgrfs" use:link class="text-xs text-accent-fg underline underline-offset-2">{t('Manage library')}</a>
      {/snippet}

      {#if library.error}
        <p class="border-b border-warn/20 bg-warn/10 px-4 py-2 text-xs text-warn-fg sm:px-5" role="alert">
          {library.error}
          <button type="button" class="ml-2 underline underline-offset-2" onclick={() => library.load()}>{t('Retry')}</button>
        </p>
      {/if}

      {#if library.data === null}
        <p class="py-8 text-center text-sm text-subtle" role="status">
          {library.loading ? t('Loading the library…') : t('The library is not available.')}
        </p>
      {:else if library.data.length === 0}
        <p class="px-4 py-8 text-center text-sm text-subtle">
          {t('The library is empty.')}
          <a href="/newgrfs" use:link class="text-accent-fg underline underline-offset-2">{t('Upload NewGRFs')}</a>
        </p>
      {:else}
        <div class="border-b border-line px-4 py-3 sm:px-5">
          <label class="relative block">
            <span class="sr-only">{t('Search the library')}</span>
            <Search class="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-subtle" />
            <input type="search" class="input !py-1 !pl-8 text-xs" placeholder={t('Name, GRF ID or file…')} bind:value={query} />
          </label>
        </div>
        {#if matches.length === 0}
          <p class="px-4 py-8 text-center text-sm text-subtle">
            {available.length === 0 ? t('Every NewGRF of the library is active.') : t('No NewGRF matches this search.')}
          </p>
        {:else}
          <ul class="max-h-96 divide-y divide-line/70 overflow-y-auto">
            {#each matches as item (item.id)}
              <li class="flex items-center gap-3 px-4 py-2 sm:px-5">
                <div class="min-w-0 flex-1">
                  <p class="truncate text-sm text-fg" title={item.name}>{item.name || item.filename}</p>
                  <p class="truncate font-mono text-xs text-subtle" title={item.filename}>
                    {item.grfid} · v{item.version} · {item.filename}
                  </p>
                </div>
                <button type="button" class="btn btn-secondary !px-2.5 !py-1 text-xs" aria-label={t('Add {name}', { name: item.name })} disabled={full || saving || active.data === null} onclick={() => add(item)}>
                  <Plus class="size-3.5" />
                  {t('Add')}
                </button>
              </li>
            {/each}
          </ul>
        {/if}
      {/if}
    </Card>
  </div>
</div>
