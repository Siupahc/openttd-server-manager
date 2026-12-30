<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Plus from '@lucide/svelte/icons/plus';
  import Server from '@lucide/svelte/icons/server';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import Users from '@lucide/svelte/icons/users';
  import { onMount } from 'svelte';
  import ActivityFeed from '../components/ActivityFeed.svelte';
  import PillGroup from '../components/PillGroup.svelte';
  import ServerCard from '../components/ServerCard.svelte';
  import ServerTable from '../components/ServerTable.svelte';
  import StatCard from '../components/StatCard.svelte';
  import TwoFactorBanner from '../components/TwoFactorBanner.svelte';
  import { msg, rich, t } from '../lib/i18n.svelte';
  import { link } from '../lib/router.svelte';
  import { servers } from '../lib/servers.svelte';
  import { system } from '../lib/system.svelte';

  onMount(() => system.load());

  type ServerLayout = 'table' | 'cards';
  const LAYOUT_KEY = 'ottd.dashboard.layout';
  const LAYOUTS = [
    { value: 'table', label: msg('Table') },
    { value: 'cards', label: msg('Cards') },
  ] as const;
  const layouts = $derived(LAYOUTS.map((option) => ({ ...option, label: t(option.label) })));

  function readLayout(): ServerLayout {
    try {
      return localStorage.getItem(LAYOUT_KEY) === 'cards' ? 'cards' : 'table';
    } catch {
      return 'table';
    }
  }

  let layout = $state<ServerLayout>(readLayout());

  function selectLayout(next: ServerLayout): void {
    layout = next;
    try {
      localStorage.setItem(LAYOUT_KEY, next);
    } catch {
      // Only a convenience; the choice holds until the page reloads.
    }
  }

  // The table needs room of its own, whatever the sidebar leaves of the screen.
  // Narrower lists always get cards.
  const TABLE_MIN_REM = 56;
  let listWidth = $state(0);
  const wide = $derived(
    listWidth >= TABLE_MIN_REM * parseFloat(getComputedStyle(document.documentElement).fontSize),
  );
  const showTable = $derived(layout === 'table' && wide);

  const serversHint = $derived.by(() => {
    if (!servers.hydrated) return t('Waiting for live data');
    if (servers.stale) return t('Last known state');
    if (servers.totalCount === 0) return t('No servers configured');
    return t('{running} running of {total}', { running: servers.runningCount, total: servers.totalCount });
  });
</script>

<div class="space-y-6">
  <TwoFactorBanner />

  <div class="grid grid-cols-2 gap-4">
    <StatCard
      label={t('Active servers')}
      value={servers.hydrated ? `${servers.runningCount} / ${servers.totalCount}` : '—'}
      hint={serversHint}
      tone={servers.runningCount > 0 && !servers.stale ? 'ok' : 'neutral'}
      icon={Server}
    />
    <StatCard
      label={t('Online players')}
      value={servers.hydrated ? String(servers.totalPlayers) : '—'}
      hint={servers.stale ? t('Last known count') : t('On all servers')}
      icon={Users}
    />
  </div>

  {#if !system.error && system.info && !system.info.openttdAvailable}
    <div
      class="hazard tone-danger flex items-start gap-3 rounded-xl border p-4 text-sm"
      role="alert"
    >
      <TriangleAlert class="mt-0.5 size-4.5 shrink-0" />
      <p>
        {#each rich(t('The OpenTTD binary {binary} was not found. Check the {variable} environment variable, then see <page>System & Diagnostics</page>.')) as part, index (index)}
          {#if part.slot === 'binary'}<code class="font-mono break-all">{system.info.openttdBin}</code>
          {:else if part.slot === 'variable'}<code class="font-mono">OPENTTD_BIN</code>
          {:else if part.slot === 'page'}<a href="/system" use:link class="underline underline-offset-2">{part.text}</a>
          {:else}{part.text}{/if}
        {/each}
      </p>
    </div>
  {/if}

  <section class="space-y-4" aria-labelledby="servers-heading" bind:clientWidth={listWidth}>
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 id="servers-heading" class="title text-lg font-semibold text-fg-strong signal:text-xl signal:font-bold">
        {t('Servers')}
      </h2>
      <div class="flex flex-wrap items-center gap-2">
        {#if wide && servers.totalCount > 0}
          <PillGroup label={t('Server layout')} variant="segmented" options={layouts} value={layout} onselect={selectLayout} />
        {/if}
        <a href="/servers/new" use:link class="btn btn-primary">
          <Plus class="size-4" />
          {t('Create Server')}
        </a>
      </div>
    </div>

    {#if !servers.hydrated}
      <div class="surface px-6 py-14 text-center">
        <LoaderCircle class="mx-auto size-7 animate-spin text-faint motion-reduce:animate-none" />
        <p class="mt-3 text-sm text-muted" role="status">{t('Waiting for live data…')}</p>
      </div>
    {:else if servers.totalCount === 0}
      <div
        class="rounded-2xl border border-dashed border-line-strong bg-linear-to-b from-surface/80 to-surface/20 px-6 py-14 text-center"
      >
        <div
          class="mx-auto flex size-14 items-center justify-center rounded-2xl border border-accent/30 bg-accent/10 text-accent-fg"
        >
          <Server class="size-7" />
        </div>
        <h3 class="mt-5 text-xl title font-semibold text-fg-strong">{t('No OpenTTD servers yet')}</h3>
        <p class="mx-auto mt-2 max-w-md text-sm text-muted">
          {t('Your dedicated servers will appear here with their state, players and ports, all updated live.')}
        </p>
        <a href="/servers/new" use:link class="btn btn-primary mt-6">
          <Plus class="size-4" />
          {t('Create Server')}
        </a>
      </div>
    {:else if showTable}
      <ServerTable servers={servers.list} />
    {:else}
      <div class="grid gap-4 lg:grid-cols-2 2xl:grid-cols-3">
        {#each servers.list as server (server.id)}
          <ServerCard {server} />
        {/each}
      </div>
    {/if}
  </section>

  <ActivityFeed />
</div>
