<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import ChevronLeft from '@lucide/svelte/icons/chevron-left';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import Download from '@lucide/svelte/icons/download';
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import Globe from '@lucide/svelte/icons/globe';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Search from '@lucide/svelte/icons/search';
  import { onMount } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { installBananas, searchBananas, type BananasEntry, type BananasSearchResult } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes, formatDateTime, formatNumber, webUrl } from '../lib/format';
  import { LiveResource } from '../lib/live.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';

  /** Called after content was added to the library. */
  let { oninstalled }: { oninstalled: () => void } = $props();

  const PAGE_SIZE = 50;
  const DEBOUNCE_MS = 300;

  let input = $state('');
  /** The search being shown, and the first result of its page. */
  let query = '';
  let offset = $state(0);
  let forceRefresh = false;
  let debounce: ReturnType<typeof setTimeout> | undefined;
  const installing = new SvelteSet<number>();

  const catalog = new LiveResource<BananasSearchResult>({
    fetch: async () => {
      const refresh = forceRefresh;
      forceRefresh = false;
      const result = await searchBananas({ type: 'newgrf', q: query, limit: PAGE_SIZE, offset, refresh });
      return {
        ...result,
        items: (result.items ?? []).map((entry) => ({
          ...entry,
          dependencies: entry.dependencies ?? [],
          tags: entry.tags ?? [],
        })),
      };
    },
    // Which entries are installed changes with the library.
    events: ['newgrfs.changed'],
  });

  const data = $derived(catalog.data);
  const total = $derived(data?.total ?? 0);

  onMount(() => {
    const stop = catalog.start();
    return () => {
      clearTimeout(debounce);
      stop();
    };
  });

  function search(): void {
    clearTimeout(debounce);
    const next = input.trim();
    if (next === query) return;
    query = next;
    offset = 0;
    void catalog.load();
  }

  function typed(): void {
    clearTimeout(debounce);
    debounce = setTimeout(search, DEBOUNCE_MS);
  }

  function submit(event: SubmitEvent): void {
    event.preventDefault();
    // Enter also retries a search that failed.
    if (input.trim() === query) void catalog.load();
    else search();
  }

  function refreshCatalog(): void {
    forceRefresh = true;
    void catalog.load();
  }

  function turnPage(next: number): void {
    offset = Math.max(0, next);
    void catalog.load();
    document.getElementById('bananas-results')?.scrollIntoView({ block: 'start' });
  }

  async function install(entry: BananasEntry): Promise<void> {
    if (installing.has(entry.contentId)) return;
    installing.add(entry.contentId);
    try {
      const result = await installBananas({
        contentId: entry.contentId,
        type: 'newgrf',
        includeDependencies: true,
      });
      const added = result.installed?.length ?? 0;
      const skipped = result.skipped > 0 ? ` · ${result.skipped} already in the library` : '';
      toasts.success(`Installed ${added} NewGRF(s)`, `${entry.name}${skipped}`);
      const done = new Set([entry.contentId, ...entry.dependencies]);
      catalog.apply((current) => ({
        ...current,
        items: current.items.map((item) =>
          done.has(item.contentId) ? { ...item, installed: true } : item,
        ),
      }));
      catalog.changed();
      oninstalled();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not install ${entry.name}`, errorMessage(error));
    } finally {
      installing.delete(entry.contentId);
    }
  }
</script>

<div class="space-y-4">
  <p class="max-w-2xl text-sm text-zinc-400">
    BaNaNaS is the online content service of OpenTTD. NewGRFs installed from here, along with their
    dependencies, join the shared library.
  </p>

  <div class="flex flex-wrap items-center gap-2">
    <form class="relative min-w-0 flex-1 basis-60" role="search" onsubmit={submit}>
      <label for="bananas-search" class="sr-only">Search BaNaNaS</label>
      <Search class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-zinc-500" />
      <input
        id="bananas-search"
        type="search"
        class="input !pl-9"
        placeholder="Search NewGRFs online…"
        bind:value={input}
        oninput={typed}
      />
    </form>
    <button type="button" class="btn btn-secondary" disabled={catalog.loading} onclick={refreshCatalog}>
      <RefreshCw class="size-4 {catalog.loading ? 'animate-spin' : ''}" />
      Refresh Catalog
    </button>
  </div>

  {#if catalog.error}
    <Alert title={data ? 'The results may be out of date' : 'Could not load the online catalog'}>
      {catalog.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => catalog.load()}>
        Retry
      </button>
    </Alert>
  {/if}

  <div id="bananas-results" class="scroll-mt-20">
    <Card
      title="Online NewGRFs"
      description={data
        ? `${formatNumber(total)} ${total === 1 ? 'result' : 'results'} · catalog of ${formatDateTime(data.updatedAt)}`
        : 'From BaNaNaS'}
    >
      {#snippet actions()}
        {#if catalog.loading}
          <span class="flex items-center gap-1.5 text-xs text-zinc-500" role="status">
            <LoaderCircle class="size-3.5 animate-spin motion-reduce:animate-none" />
            Loading…
          </span>
        {/if}
      {/snippet}

      {#if !data}
        <p class="px-4 py-10 text-center text-sm text-zinc-500">
          {catalog.loading
            ? 'Fetching the catalog. The first time can take a while…'
            : 'The catalog is not available.'}
        </p>
      {:else if data.items.length === 0}
        <div class="px-4 py-10 text-center text-sm text-zinc-500">
          <Globe class="mx-auto mb-2 size-6 text-zinc-700" />
          <p>{total > 0 ? 'This page is empty.' : 'No NewGRF matches this search.'}</p>
          {#if total > 0}
            <button type="button" class="btn btn-secondary mt-3" onclick={() => turnPage(0)}>First page</button>
          {/if}
        </div>
      {:else}
        <ul class="divide-y divide-zinc-800/70 {catalog.loading ? 'opacity-70' : ''}">
          {#each data.items as entry (entry.contentId)}
            {@const url = webUrl(entry.url)}
            <li class="flex flex-wrap items-start gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
              <div class="min-w-0 flex-1 basis-64 space-y-1.5">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="min-w-0 text-sm font-medium break-words text-zinc-100">{entry.name}</span>
                  {#if entry.version}
                    <span class="badge max-w-48 font-mono" title="Version">
                      <span class="truncate">{entry.version}</span>
                    </span>
                  {/if}
                  <span class="badge font-mono" title="GRF ID">{entry.uniqueId}</span>
                </div>
                {#if entry.description}
                  <p class="line-clamp-3 text-xs break-words text-zinc-400" title={entry.description}>{entry.description}</p>
                {/if}
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-zinc-500">
                  <span class="font-mono tabular-nums">{formatBytes(entry.fileSize)}</span>
                  {#if entry.dependencies.length > 0}
                    <span class="badge !border-sky-500/30 !bg-sky-500/10 !text-sky-300">
                      {entry.dependencies.length}
                      {entry.dependencies.length === 1 ? 'dependency' : 'dependencies'}
                    </span>
                  {/if}
                  {#each entry.tags as tag, index (index)}
                    <span class="badge max-w-40"><span class="truncate">{tag}</span></span>
                  {/each}
                  {#if url}
                    <a href={url} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 underline underline-offset-2 hover:text-emerald-300">
                      More info
                      <ExternalLink class="size-3" />
                    </a>
                  {/if}
                </div>
              </div>
              {#if entry.installed}
                <span class="badge !border-emerald-500/30 !bg-emerald-500/10 !px-2.5 !py-1 !text-emerald-300">
                  <Check class="size-3.5" />
                  Installed
                </span>
              {:else}
                <button
                  type="button"
                  class="btn btn-primary !px-2.5 !py-1 text-xs"
                  aria-label="Install {entry.name}"
                  disabled={installing.has(entry.contentId)}
                  onclick={() => install(entry)}
                >
                  {#if installing.has(entry.contentId)}
                    <LoaderCircle class="size-3.5 animate-spin" />
                    Installing…
                  {:else}
                    <Download class="size-3.5" />
                    Install
                  {/if}
                </button>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}

      {#if total > PAGE_SIZE}
        <nav class="flex flex-wrap items-center justify-between gap-3 border-t border-zinc-800 px-4 py-3 sm:px-5" aria-label="Result pages">
          <p class="text-xs text-zinc-500">
            Page {Math.floor(offset / PAGE_SIZE) + 1} of {Math.ceil(total / PAGE_SIZE)}
          </p>
          <div class="flex gap-2">
            <button
              type="button"
              class="btn btn-secondary"
              disabled={offset === 0 || catalog.loading}
              onclick={() => turnPage(offset - PAGE_SIZE)}
            >
              <ChevronLeft class="size-4" />
              Previous
            </button>
            <button
              type="button"
              class="btn btn-secondary"
              disabled={offset + PAGE_SIZE >= total || catalog.loading}
              onclick={() => turnPage(offset + PAGE_SIZE)}
            >
              Next
              <ChevronRight class="size-4" />
            </button>
          </div>
        </nav>
      {/if}
    </Card>
  </div>
</div>
