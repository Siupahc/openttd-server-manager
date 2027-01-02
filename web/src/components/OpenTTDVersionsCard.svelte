<script lang="ts">
  import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
  import Download from '@lucide/svelte/icons/download';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import { onMount } from 'svelte';
  import { deleteVersion, type Flavor, type ReleaseChannel, type ServerRef } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes, formatDateTime } from '../lib/format';
  import { rich, t, tn } from '../lib/i18n.svelte';
  import { link, serverHref } from '../lib/router.svelte';
  import { isActive } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import {
    channelOf,
    compareVersions,
    flavorLabel,
    flavorOf,
    formatVersionLabel,
    installations,
    versionsResource,
  } from '../lib/versions.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import PillGroup from './PillGroup.svelte';
  import Switch from './Switch.svelte';

  interface Row {
    version: string;
    flavor: Flavor;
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

  /** `null` follows the flavor of the default binary. */
  let chosen = $state<Flavor | null>(null);
  let showTesting = $state(false);
  let deleting = $state<string | null>(null);
  let force = $state(false);
  let busy = $state(false);

  const data = $derived(catalog.data);
  const flavor = $derived<Flavor>(chosen ?? data?.defaultFlavor ?? 'vanilla');
  const jgrpp = $derived(flavor === 'jgrpp');
  const flavorOptions = $derived(
    (['vanilla', 'jgrpp'] as const).map((value) => ({
      value,
      label: value === 'jgrpp' ? 'JGRPP' : 'Vanilla OpenTTD',
      count: (data?.installed ?? []).filter((entry) => entry.flavor === value).length,
    })),
  );
  const latestStable = $derived(jgrpp ? (data?.latestJgrppStable ?? '') : (data?.latestStable ?? ''));
  const latestTesting = $derived(jgrpp ? (data?.latestJgrppTesting ?? '') : (data?.latestTesting ?? ''));
  const fetchError = $derived(jgrpp ? data?.jgrppFetchError : data?.fetchError);
  const bundled = $derived(data?.bundledVersion ?? '');
  /** The release of the image, else the default binary of this installation. */
  const baseTile = $derived(
    bundled
      ? { label: t('Bundled in image'), version: bundled }
      : { label: t('Default binary'), version: data?.defaultVersion ?? '' },
  );
  const checkedAt = $derived(jgrpp ? data?.jgrppCheckedAt : data?.checkedAt);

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
        flavor: local.flavor,
        channel: known?.channel ?? channelOf(local.version),
        installed: true,
        installing: false,
        sizeBytes: local.sizeBytes,
        installedAt: local.installedAt,
        usedBy: data.usedBy[local.version] ?? [],
      });
    }
    if (bundled && !merged.has(bundled)) {
      merged.set(bundled, {
        version: bundled,
        flavor: flavorOf(bundled),
        channel: channelOf(bundled),
        installed: false,
        installing: installations.has(bundled),
        usedBy: data.usedBy[bundled] ?? [],
      });
    }
    return [...merged.values()].sort((a, b) => compareVersions(b.version, a.version));
  });

  // Installed and bundled releases stay listed, so that they can always be removed or restored.
  const visible = $derived(
    rows.filter(
      (row) =>
        row.flavor === flavor &&
        (showTesting || row.channel === 'stable' || row.installed || row.installing || row.version === bundled),
    ),
  );

  /** The latest stable release of this flavor, if it is newer than every one of it at hand. */
  const upgrade = $derived.by((): string | null => {
    if (!data || !latestStable) return null;
    const present = data.installed.filter((entry) => entry.flavor === flavor).map((entry) => entry.version);
    if (data.defaultFlavor === flavor) present.push(data.defaultVersion);
    return present.every((version) => !version || compareVersions(latestStable, version) > 0)
      ? latestStable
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
      toasts.success(t('{version} deleted', { version: formatVersionLabel(version) }));
      catalog.changed();
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.error(t('Could not delete {version}', { version: formatVersionLabel(version) }), errorMessage(error));
      }
      // The usage may have changed since the catalog was loaded.
      void catalog.load();
    } finally {
      busy = false;
      deleting = null;
    }
  }
</script>

<Card
  title={t('OpenTTD Versions')}
  description={t('Install other releases, vanilla or JGRPP, and pin servers to them')}
>
  {#snippet actions()}
    <button type="button" class="btn btn-secondary" disabled={catalog.loading} onclick={refresh}>
      <RefreshCw class="size-4 {catalog.loading ? 'animate-spin' : ''}" />
      {t('Check releases')}
    </button>
  {/snippet}

  {#if catalog.error}
    <div class="p-4 sm:px-5">
      <Alert title={data ? t('The versions may be out of date') : t('Could not load the versions')}>
        {catalog.error}
        <button type="button" class="ml-2 underline underline-offset-2" onclick={() => catalog.load()}>
          {t('Retry')}
        </button>
      </Alert>
    </div>
  {/if}

  {#if !data}
    <p class="flex items-center justify-center gap-2 py-10 text-sm text-subtle" role="status">
      {#if catalog.loading}
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        {t('Loading versions…')}
      {:else}
        {t('The versions are not available.')}
      {/if}
    </p>
  {:else}
    <div class="space-y-3 border-b border-line p-4 sm:px-5">
      <PillGroup
        label={t('OpenTTD flavor')}
        variant="segmented"
        options={flavorOptions}
        value={flavor}
        onselect={(next) => (chosen = next)}
      />

      <dl class="grid gap-3 sm:grid-cols-3">
        {#each [[baseTile.label, baseTile.version], [t('Latest stable'), latestStable], [t('Latest testing'), latestTesting]] as [label, value], index (label)}
          <div class="min-w-0 rounded-lg border border-line bg-canvas/60 px-3 py-2">
            <dt class="label flex items-center gap-1.5 text-subtle">
              {label}
              {#if index === 0 && value}
                <span class="badge !px-1.5 !py-0 text-[0.65rem] {flavorOf(value) === 'jgrpp' ? '!tone-special' : ''}">
                  {flavorLabel(flavorOf(value))}
                </span>
              {/if}
            </dt>
            <dd class="mt-1 truncate font-mono text-sm text-fg-strong">{value || '—'}</dd>
          </div>
        {/each}
      </dl>

      {#if !data.supportedPlatform}
        <Alert tone="warn" title={t('Downloads are not supported on this platform')}>
          {#each rich(t(
            'Automatic downloads, of both Vanilla OpenTTD and JGRPP, need {amd64} or {arm64}; releases cannot be installed on {platform}. Servers run the default binary.',
          )) as part, index (index)}
            {#if part.slot === 'amd64'}<code class="font-mono">linux/amd64</code>
            {:else if part.slot === 'arm64'}<code class="font-mono">linux/arm64</code>
            {:else if part.slot === 'platform'}<code class="font-mono">{data.platform || t('this system')}</code>
            {:else}{part.text}{/if}
          {/each}
        </Alert>
      {:else if upgrade}
        <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-accent/30 bg-accent/10 p-3 text-sm text-accent-fg">
          <p class="flex min-w-0 flex-1 basis-60 items-start gap-2">
            <CircleArrowUp class="mt-0.5 size-4 shrink-0 text-accent-fg" />
            <span>
              {#each rich(t("{version} is available. Once installed, pick it in a server's settings.")) as part, index (index)}
                {#if part.slot === 'version'}<strong class="font-mono">{formatVersionLabel(upgrade, flavor)}</strong>
                {:else}{part.text}{/if}
              {/each}
            </span>
          </p>
          <button type="button" class="btn btn-primary" disabled={upgrading} onclick={() => install(upgrade)}>
            {#if upgrading}
              <LoaderCircle class="size-4 animate-spin" />
              {t('Installing…')}
            {:else}
              <Download class="size-4" />
              {t('Install latest stable')}
            {/if}
          </button>
        </div>
      {/if}

      {#if fetchError}
        <Alert
          tone="warn"
          title={data.platform === 'linux/arm64'
            ? t('Could not reach the ARM64 releases on GitHub')
            : jgrpp
              ? t('Could not reach the JGRPP releases on GitHub')
              : t('Could not reach the release server')}
        >
          {fetchError}
        </Alert>
      {/if}

      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-2 text-sm text-fg-soft">
          <Switch labelledby="{id}-testing" checked={showTesting} onchange={(checked) => (showTesting = checked)} />
          <span id="{id}-testing">{t('Show testing / RC releases')}</span>
        </div>
        <p class="text-xs text-subtle">
          {#each rich(t('Platform {platform}')) as part, index (index)}
            {#if part.slot === 'platform'}<span class="font-mono">{data.platform}</span>
            {:else}{part.text}{/if}
          {/each}
          {#if checkedAt}{t('· checked {time}', { time: formatDateTime(checkedAt) })}{/if}
        </p>
      </div>
    </div>

    {#if visible.length === 0}
      <p class="px-4 py-10 text-center text-sm text-subtle">
        {t('No {flavor} release to show.', { flavor: jgrpp ? 'JGRPP' : 'Vanilla OpenTTD' })}
      </p>
    {:else}
      <ul class="max-h-112 divide-y divide-line/70 overflow-y-auto">
        {#each visible as row (row.version)}
          <li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
            <div class="min-w-0 flex-1 basis-56 space-y-1">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-mono text-sm text-fg-strong">{row.version}</span>
                {#if row.channel === 'testing'}
                  <span class="badge !tone-warn">{t('Testing')}</span>
                {/if}
                {#if row.version === latestStable}
                  <span class="badge !tone-info">{t('Latest stable')}</span>
                {/if}
                {#if row.version === bundled}
                  <span class="badge" title={t('Shipped with the container image and installed again on every start')}>
                    {t('Bundled')}
                  </span>
                {/if}
                {#if row.installed}
                  <span class="badge !tone-ok">{t('Installed')}</span>
                {/if}
              </div>
              {#if row.installed}
                <p class="text-xs text-subtle">
                  <span class="font-mono tabular-nums">{formatBytes(row.sizeBytes ?? 0)}</span>
                  {#if row.installedAt}{t('· installed {time}', { time: formatDateTime(row.installedAt) })}{/if}
                </p>
              {/if}
              {#if row.usedBy.length > 0}
                <div class="flex flex-wrap items-center gap-1.5 text-xs text-subtle">
                  {tn('Used by', 'Used by', row.usedBy.length)}
                  {#each row.usedBy as ref (ref.id)}
                    <a href="{serverHref(ref.id)}?tab=settings" use:link class="badge max-w-48 hover:border-accent/50 hover:text-accent-fg">
                      <span class="truncate">{ref.name}</span>
                    </a>
                  {/each}
                </div>
              {/if}
            </div>
            {#if row.installed}
              <button
                type="button"
                class="btn btn-secondary !px-2 !py-1.5 !text-danger-fg"
                aria-label={t('Delete {version}', { version: formatVersionLabel(row.version, row.flavor) })}
                title={t('Delete')}
                disabled={busy}
                onclick={() => askDelete(row.version)}
              >
                <Trash2 class="size-3.5" />
              </button>
            {:else}
              <button
                type="button"
                class="btn btn-secondary !px-2.5 !py-1 text-xs"
                aria-label={t('Install {version}', { version: formatVersionLabel(row.version, row.flavor) })}
                disabled={row.installing || (!data.supportedPlatform && row.version !== bundled)}
                onclick={() => install(row.version)}
              >
                {#if row.installing}
                  <LoaderCircle class="size-3.5 animate-spin" />
                  {t('Installing…')}
                {:else}
                  <Download class="size-3.5" />
                  {t('Install')}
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
    title={t('Delete {version}?', { version: formatVersionLabel(deleting) })}
    confirmLabel={t('Delete version')}
    {busy}
    confirmDisabled={activeUsers.length > 0 || (users.length > 0 && !force)}
    onconfirm={confirmDelete}
    oncancel={() => {
      if (!busy) deleting = null;
    }}
  >
    <p>{t('The files of this release are removed. It can be installed again later.')}</p>
    {#if deleting === bundled}
      <p class="text-subtle">
        {t(
          'This release is bundled in the container image: installing it again, or the next restart of the manager, restores it from there without a download.',
        )}
      </p>
    {/if}
    {#if activeUsers.length > 0}
      <p class="break-words text-danger-fg" role="alert">
        {t('In use by active servers: {names}. Stop them first.', { names: activeUsers.map((ref) => ref.name).join(', ') })}
      </p>
    {:else if users.length > 0}
      <div class="space-y-2 rounded-lg border border-danger/30 bg-danger/10 p-3 text-danger-fg">
        <p class="break-words">{t('Pinned by {names}.', { names: users.map((ref) => ref.name).join(', ') })}</p>
        <label class="flex cursor-pointer items-start gap-3">
          <input type="checkbox" class="checkbox mt-0.5" disabled={busy} bind:checked={force} />
          <span>{t('Delete anyway. These servers need this version reinstalled, or another one, to start.')}</span>
        </label>
      </div>
    {/if}
  </ConfirmModal>
{/if}
