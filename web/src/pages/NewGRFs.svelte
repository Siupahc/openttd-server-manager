<script lang="ts">
  import Blocks from '@lucide/svelte/icons/blocks';
  import Globe from '@lucide/svelte/icons/globe';
  import HardDrive from '@lucide/svelte/icons/hard-drive';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Search from '@lucide/svelte/icons/search';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import { onMount } from 'svelte';
  import Alert from '../components/Alert.svelte';
  import BananasBrowser from '../components/BananasBrowser.svelte';
  import Card from '../components/Card.svelte';
  import Checksum from '../components/Checksum.svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import NewGRFUploader from '../components/NewGRFUploader.svelte';
  import TabBar from '../components/TabBar.svelte';
  import { deleteNewGRF, type LibraryNewGRF, type ServerRef } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes, formatDateTime } from '../lib/format';
  import { libraryResource } from '../lib/newgrfs';
  import { link, router, serverHref } from '../lib/router.svelte';
  import { toasts } from '../lib/toasts.svelte';

  const library = libraryResource();

  type Tab = 'library' | 'browse';

  const TABS = [
    { value: 'library' as const, label: 'Installed Library', icon: HardDrive },
    { value: 'browse' as const, label: 'Browse BaNaNaS Online', icon: Globe },
  ];

  const tab = $derived<Tab>(
    new URLSearchParams(router.search).get('tab') === 'browse' ? 'browse' : 'library',
  );
  /** The browser loads on first use, then stays so that the search survives. */
  let browsed = $state(false);
  $effect(() => {
    if (tab === 'browse') browsed = true;
  });

  function selectTab(next: Tab): void {
    router.setQuery('tab', next === 'library' ? null : next);
  }

  let query = $state('');
  /** The file whose deletion is being confirmed. */
  let deleting = $state<string | null>(null);
  let force = $state(false);
  let busy = $state(false);

  const items = $derived(library.data ?? []);
  const needle = $derived(query.trim().toLowerCase());
  const visible = $derived(
    needle
      ? items.filter((item) =>
          [item.name, item.grfid, item.filename, item.entryPath ?? ''].some((text) =>
            text.toLowerCase().includes(needle),
          ),
        )
      : items,
  );
  /** Deleting a file removes every NewGRF an archive holds. */
  const doomed = $derived(items.filter((item) => item.filename === deleting));
  const users = $derived.by((): ServerRef[] => {
    const refs = doomed.flatMap((item) => item.usedBy);
    return [...new Map(refs.map((ref) => [ref.id, ref])).values()];
  });

  onMount(() => library.start());

  function askDelete(item: LibraryNewGRF): void {
    force = false;
    deleting = item.filename;
  }

  async function confirmDelete(): Promise<void> {
    if (deleting === null || busy) return;
    const filename = deleting;
    busy = true;
    try {
      await deleteNewGRF(filename, users.length > 0 && force);
      toasts.success('NewGRF deleted', filename);
      library.changed();
      deleting = null;
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not delete ${filename}`, errorMessage(error));
      // The usage may have changed since the list was loaded.
      void library.load();
      deleting = null;
    } finally {
      busy = false;
    }
  }

  /** A file dropped beside the dropzone must not make the browser navigate to it. */
  function ignoreFileDrop(event: DragEvent): void {
    if (event.dataTransfer?.types.includes('Files')) event.preventDefault();
  }
</script>

<svelte:window ondragover={ignoreFileDrop} ondrop={ignoreFileDrop} />

<div class="space-y-4">
  <TabBar label="NewGRF sources" idPrefix="newgrfs" tabs={TABS} value={tab} onselect={selectTab} />

  <div
    id="newgrfs-panel-library"
    role="tabpanel"
    aria-labelledby="newgrfs-tab-library"
    class="space-y-4"
    hidden={tab !== 'library'}
  >
    <p class="max-w-2xl text-sm text-zinc-400">
      NewGRFs add vehicles, industries, stations and more. Files uploaded here are shared by all servers;
      activate them in the NewGRFs tab of a server.
    </p>

    <NewGRFUploader onuploaded={() => library.changed()} />

    {#if library.error}
      <Alert title={library.data ? 'The list may be out of date' : 'Could not load the library'}>
        {library.error}
        <button type="button" class="ml-2 underline underline-offset-2" onclick={() => library.load()}>
          Retry
        </button>
      </Alert>
    {/if}

    <Card title="Library" description="Updated live">
      {#snippet actions()}
        <label class="relative">
          <span class="sr-only">Search by name, GRF ID or filename</span>
          <Search class="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-zinc-500" />
          <input type="search" class="input !w-44 !py-1 !pl-8 text-xs sm:!w-64" placeholder="Name, GRF ID or file…" bind:value={query} />
        </label>
        <button
          type="button"
          class="btn btn-secondary !px-2 !py-1.5"
          aria-label="Refresh the library"
          title="Refresh"
          disabled={library.loading}
          onclick={() => library.load()}
        >
          <RefreshCw class="size-3.5 {library.loading ? 'animate-spin' : ''}" />
        </button>
      {/snippet}

      {#if library.data === null}
        <p class="flex items-center justify-center gap-2 py-10 text-sm text-zinc-500" role="status">
          {#if library.loading}
            <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
            Loading NewGRFs…
          {:else}
            The library is not available.
          {/if}
        </p>
      {:else if visible.length === 0}
        <div class="px-4 py-10 text-center text-sm text-zinc-500">
          <Blocks class="mx-auto mb-2 size-6 text-zinc-700" />
          {items.length === 0 ? 'No NewGRF yet. Upload a .grf or .tar file.' : 'No NewGRF matches this search.'}
        </div>
      {:else}
        <ul class="divide-y divide-zinc-800/70">
          {#each visible as item (item.id)}
            <li class="flex items-start gap-4 px-4 py-3 sm:px-5">
              <div class="min-w-0 flex-1 space-y-1.5">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="min-w-0 text-sm font-medium break-words text-zinc-100">{item.name || item.filename}</span>
                  <span class="badge font-mono" title="GRF ID">{item.grfid}</span>
                  <span class="badge font-mono" title="Version">v{item.version}</span>
                </div>
                {#if item.description}
                  <p class="line-clamp-2 text-xs break-words text-zinc-400" title={item.description}>{item.description}</p>
                {/if}
                <p class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-zinc-500">
                  <span class="font-mono break-all">
                    {item.filename}{#if item.entryPath && item.entryPath !== item.filename}<span class="text-zinc-600"> › </span>{item.entryPath}{/if}
                  </span>
                  <span class="font-mono tabular-nums">{formatBytes(item.sizeBytes)}</span>
                  <span>MD5 <Checksum md5={item.md5} /></span>
                  <time datetime={item.uploadedAt}>{formatDateTime(item.uploadedAt)}</time>
                </p>
                <div class="flex flex-wrap items-center gap-1.5 text-xs text-zinc-500">
                  {#if item.usedBy.length === 0}
                    Not used by any server
                  {:else}
                    Used by
                    {#each item.usedBy as ref (ref.id)}
                      <a href="{serverHref(ref.id)}?tab=newgrfs" use:link class="badge max-w-48 hover:border-emerald-500/50 hover:text-emerald-300">
                        <span class="truncate">{ref.name}</span>
                      </a>
                    {/each}
                  {/if}
                </div>
              </div>
              <button
                type="button"
                class="btn btn-secondary !px-2 !py-1.5 !text-rose-300"
                aria-label="Delete {item.filename}"
                title="Delete"
                disabled={busy}
                onclick={() => askDelete(item)}
              >
                <Trash2 class="size-3.5" />
              </button>
            </li>
          {/each}
        </ul>
      {/if}
    </Card>
  </div>

  <div id="newgrfs-panel-browse" role="tabpanel" aria-labelledby="newgrfs-tab-browse" hidden={tab !== 'browse'}>
    {#if browsed}
      <BananasBrowser oninstalled={() => library.changed()} />
    {/if}
  </div>
</div>

{#if deleting !== null}
  <ConfirmModal
    title="Delete “{deleting}”?"
    confirmLabel="Delete file"
    {busy}
    confirmDisabled={users.length > 0 && !force}
    onconfirm={confirmDelete}
    oncancel={() => {
      if (!busy) deleting = null;
    }}
  >
    <p><code class="font-mono break-all text-zinc-200">{deleting}</code> is removed from the library permanently.</p>
    {#if doomed.length > 1}
      <p class="text-amber-300">This archive holds {doomed.length} NewGRFs; all of them are removed.</p>
    {/if}
    {#if users.length > 0}
      <div class="space-y-2 rounded-lg border border-rose-500/30 bg-rose-500/10 p-3 text-rose-200">
        <p class="break-words">In use by {users.map((ref) => ref.name).join(', ')}.</p>
        <label class="flex cursor-pointer items-start gap-3">
          <input type="checkbox" class="checkbox mt-0.5" disabled={busy} bind:checked={force} />
          <span>Delete anyway. These servers will list it as missing from the library.</span>
        </label>
      </div>
    {/if}
  </ConfirmModal>
{/if}
