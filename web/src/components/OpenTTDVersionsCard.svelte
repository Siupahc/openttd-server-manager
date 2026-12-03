<script lang="ts">
  import Download from '@lucide/svelte/icons/download';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import { onMount } from 'svelte';
  import { deleteVersion, type ReleaseChannel, type ServerRef } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes, formatDateTime } from '../lib/format';
  import { link, serverHref } from '../lib/router.svelte';
  import { isActive } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import { compareVersions, installations, versionsResource } from '../lib/versions.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import Switch from './Switch.svelte';

  interface Row {
    version: string;
    channel: ReleaseChannel;
    installed: boolean;
    installing: boolean;
    sizeBytes?: number;
    installedAt?: string;
    usedBy: ServerRef[];
  }

  const id = $props.id();

  let forceRefresh = false;
  const catalog = versionsResource(() => {
    const refresh = forceRefresh;
    forceRefresh = false;
    return refresh;
  });

  let showTesting = $state(false);
  let deleting = $state<string | null>(null);
  let force = $state(false);
  let busy = $state(false);

  const data = $derived(catalog.data);

  /** The available releases, plus installed ones the release server does not list. */
  const rows = $derived.by((): Row[] => {
    if (!data) return [];
    const merged = new Map<string, Row>();
    for (const release of data.available) {
      merged.set(release.version, {
        ...release,
        installing: release.installing || installations.has(release.version),
        usedBy: data.usedBy[release.version] ?? [],
      });
    }
    for (const local of data.installed) {
      const known = merged.get(local.version);
      merged.set(local.version, {
        version: local.version,
        channel: known?.channel ?? (local.version.includes('-') ? 'testing' : 'stable'),
        installed: true,
        installing: false,
        sizeBytes: local.sizeBytes,
        installedAt: local.installedAt,
        usedBy: data.usedBy[local.version] ?? [],
      });
    }
    return [...merged.values()].sort((a, b) => compareVersions(b.version, a.version));
  });

  // Installed releases stay listed, so that they can always be removed.
  const visible = $derived(
    rows.filter((row) => showTesting || row.channel === 'stable' || row.installed || row.installing),
  );

  /** The latest stable release, if it is newer than everything at hand. */
  const upgrade = $derived.by((): string | null => {
    if (!data?.latestStable) return null;
    const present = [data.defaultVersion, ...data.installed.map((entry) => entry.version)];
    return present.every((version) => !version || compareVersions(data.latestStable, version) > 0)
      ? data.latestStable
      : null;
  });
  const upgrading = $derived(
    upgrade !== null &&
      (installations.has(upgrade) || rows.some((row) => row.version === upgrade && row.installing)),
  );

  const users = $derived(deleting === null ? [] : (data?.usedBy[deleting] ?? []));
  const activeUsers = $derived(
    users.filter((ref) => {
      const server = servers.byId(ref.id);
      return server !== undefined && isActive(server.runtime.state);
    }),
  );

  onMount(() => catalog.start());

  function refresh(): void {
    forceRefresh = true;
    void catalog.load();
  }

  async function install(version: string): Promise<void> {
    await installations.start(version);
    // Also after a failure, and for lack of a live connection.
    void catalog.load();
  }

  function askDelete(version: string): void {
    force = false;
    deleting = version;
  }

  async function confirmDelete(): Promise<void> {
    if (deleting === null || busy) return;
    const version = deleting;
    busy = true;
    try {
      await deleteVersion(version, users.length > 0 && force);
      toasts.success(`OpenTTD ${version} deleted`);
      catalog.changed();
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.error(`Could not delete OpenTTD ${version}`, errorMessage(error));
      }
      // The usage may have changed since the catalog was loaded.
      void catalog.load();
    } finally {
      busy = false;
      deleting = null;
    }
  }
</script>

<Card title="OpenTTD Versions" description="Install other releases and pin servers to them">
  {#snippet actions()}
    <button type="button" class="btn btn-secondary" disabled={catalog.loading} onclick={refresh}>
      <RefreshCw class="size-4 {catalog.loading ? 'animate-spin' : ''}" />
      Check releases
    </button>
  {/snippet}

  {#if catalog.error}
    <div class="p-4 sm:px-5">
      <Alert title={data ? 'The versions may be out of date' : 'Could not load the versions'}>
        {catalog.error}
        <button type="button" class="ml-2 underline underline-offset-2" onclick={() => catalog.load()}>
          Retry
        </button>
      </Alert>
    </div>
  {/if}

  {#if !data}
    <p class="flex items-center justify-center gap-2 py-10 text-sm text-zinc-500" role="status">
      {#if catalog.loading}
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        Loading versions…
      {:else}
        The versions are not available.
      {/if}
    </p>
  {:else}
    <div class="space-y-3 border-b border-zinc-800 p-4 sm:px-5">
      <dl class="grid gap-3 sm:grid-cols-3">
        {#each [['Default (bundled)', data.defaultVersion], ['Latest stable', data.latestStable], ['Latest testing', data.latestTesting]] as [label, value] (label)}
          <div class="min-w-0 rounded-lg border border-zinc-800 bg-zinc-950/60 px-3 py-2">
            <dt class="text-xs font-medium tracking-wide text-zinc-500 uppercase">{label}</dt>
            <dd class="mt-1 truncate font-mono text-sm text-zinc-100">{value || '—'}</dd>
          </div>
        {/each}
      </dl>

      {#if !data.supportedPlatform}
        <Alert tone="warn" title="Downloads are not supported on this platform">
          Official releases cannot be installed on <code class="font-mono">{data.platform || 'this system'}</code>.
          Servers run the default binary.
        </Alert>
      {:else if upgrade}
        <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-3 text-sm text-emerald-100">
          <p class="flex min-w-0 flex-1 basis-60 items-start gap-2">
            <Sparkles class="mt-0.5 size-4 shrink-0 text-emerald-300" />
            <span>
              OpenTTD <strong class="font-mono">{upgrade}</strong> is available. Once installed, pick it
              in a server's settings.
            </span>
          </p>
          <button type="button" class="btn btn-primary" disabled={upgrading} onclick={() => install(upgrade)}>
            {#if upgrading}
              <LoaderCircle class="size-4 animate-spin" />
              Installing…
            {:else}
              <Download class="size-4" />
              Install latest stable
            {/if}
          </button>
        </div>
      {/if}

      {#if data.fetchError}
        <Alert tone="warn" title="Could not reach the release server">{data.fetchError}</Alert>
      {/if}

      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-2 text-sm text-zinc-300">
          <Switch labelledby="{id}-testing" checked={showTesting} onchange={(checked) => (showTesting = checked)} />
          <span id="{id}-testing">Show testing / RC releases</span>
        </div>
        <p class="text-xs text-zinc-500">
          Platform <span class="font-mono">{data.platform}</span>
          {#if data.checkedAt}· checked {formatDateTime(data.checkedAt)}{/if}
        </p>
      </div>
    </div>

    {#if visible.length === 0}
      <p class="px-4 py-10 text-center text-sm text-zinc-500">No release to show.</p>
    {:else}
      <ul class="max-h-112 divide-y divide-zinc-800/70 overflow-y-auto">
        {#each visible as row (row.version)}
          <li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
            <div class="min-w-0 flex-1 basis-56 space-y-1">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-mono text-sm text-zinc-100">{row.version}</span>
                {#if row.channel === 'testing'}
                  <span class="badge !border-amber-500/30 !bg-amber-500/10 !text-amber-300">Testing</span>
                {/if}
                {#if row.version === data.latestStable}
                  <span class="badge !border-sky-500/30 !bg-sky-500/10 !text-sky-300">Latest stable</span>
                {/if}
                {#if row.installed}
                  <span class="badge !border-emerald-500/30 !bg-emerald-500/10 !text-emerald-300">Installed</span>
                {/if}
              </div>
              {#if row.installed}
                <p class="text-xs text-zinc-500">
                  <span class="font-mono tabular-nums">{formatBytes(row.sizeBytes ?? 0)}</span>
                  {#if row.installedAt}· installed {formatDateTime(row.installedAt)}{/if}
                </p>
              {/if}
              {#if row.usedBy.length > 0}
                <div class="flex flex-wrap items-center gap-1.5 text-xs text-zinc-500">
                  Used by
                  {#each row.usedBy as ref (ref.id)}
                    <a href="{serverHref(ref.id)}?tab=settings" use:link class="badge max-w-48 hover:border-emerald-500/50 hover:text-emerald-300">
                      <span class="truncate">{ref.name}</span>
                    </a>
                  {/each}
                </div>
              {/if}
            </div>
            {#if row.installed}
              <button
                type="button"
                class="btn btn-secondary !px-2 !py-1.5 !text-rose-300"
                aria-label="Delete OpenTTD {row.version}"
                title="Delete"
                disabled={busy}
                onclick={() => askDelete(row.version)}
              >
                <Trash2 class="size-3.5" />
              </button>
            {:else}
              <button
                type="button"
                class="btn btn-secondary !px-2.5 !py-1 text-xs"
                aria-label="Install OpenTTD {row.version}"
                disabled={row.installing || !data.supportedPlatform}
                onclick={() => install(row.version)}
              >
                {#if row.installing}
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
  {/if}
</Card>

{#if deleting !== null}
  <ConfirmModal
    title="Delete OpenTTD {deleting}?"
    confirmLabel="Delete version"
    {busy}
    confirmDisabled={activeUsers.length > 0 || (users.length > 0 && !force)}
    onconfirm={confirmDelete}
    oncancel={() => {
      if (!busy) deleting = null;
    }}
  >
    <p>The files of this release are removed. It can be installed again later.</p>
    {#if activeUsers.length > 0}
      <p class="break-words text-rose-300" role="alert">
        In use by active servers: {activeUsers.map((ref) => ref.name).join(', ')}. Stop them first.
      </p>
    {:else if users.length > 0}
      <div class="space-y-2 rounded-lg border border-rose-500/30 bg-rose-500/10 p-3 text-rose-200">
        <p class="break-words">Pinned by {users.map((ref) => ref.name).join(', ')}.</p>
        <label class="flex cursor-pointer items-start gap-3">
          <input type="checkbox" class="checkbox mt-0.5" disabled={busy} bind:checked={force} />
          <span>Delete anyway. These servers need this version reinstalled, or another one, to start.</span>
        </label>
      </div>
    {/if}
  </ConfirmModal>
{/if}
