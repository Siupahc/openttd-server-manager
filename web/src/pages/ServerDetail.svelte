<script lang="ts">
  import Archive from '@lucide/svelte/icons/archive';
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import Blocks from '@lucide/svelte/icons/blocks';
  import Building2 from '@lucide/svelte/icons/building-2';
  import HardDrive from '@lucide/svelte/icons/hard-drive';
  import History from '@lucide/svelte/icons/history';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import MessagesSquare from '@lucide/svelte/icons/messages-square';
  import SearchX from '@lucide/svelte/icons/search-x';
  import SlidersHorizontal from '@lucide/svelte/icons/sliders-horizontal';
  import SquareTerminal from '@lucide/svelte/icons/square-terminal';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import Users from '@lucide/svelte/icons/users';
  import { onMount, untrack } from 'svelte';
  import ActivityFeed from '../components/ActivityFeed.svelte';
  import Alert from '../components/Alert.svelte';
  import BackupsPanel from '../components/BackupsPanel.svelte';
  import ChatPanel from '../components/ChatPanel.svelte';
  import CompaniesPanel from '../components/CompaniesPanel.svelte';
  import ConfigCard from '../components/ConfigCard.svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import ConsoleTerminal from '../components/ConsoleTerminal.svelte';
  import LifecycleControls from '../components/LifecycleControls.svelte';
  import NewGRFsPanel from '../components/NewGRFsPanel.svelte';
  import PendingRestartBanner from '../components/PendingRestartBanner.svelte';
  import PlayersModerationPanel from '../components/PlayersModerationPanel.svelte';
  import PlayersPanel from '../components/PlayersPanel.svelte';
  import PortBadge from '../components/PortBadge.svelte';
  import SavegamesPanel from '../components/SavegamesPanel.svelte';
  import ServerStatePill from '../components/ServerStatePill.svelte';
  import SettingsPanel from '../components/SettingsPanel.svelte';
  import TabBar from '../components/TabBar.svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { ChatSession } from '../lib/chat.svelte';
  import { now } from '../lib/clock';
  import { formatBytes, formatDateTime, formatDuration } from '../lib/format';
  import { lifecycle } from '../lib/lifecycle.svelte';
  import { link, router } from '../lib/router.svelte';
  import { isActive, mapLabel } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';

  /** The parent recreates this page when the id changes. */
  let { id }: { id: string } = $props();

  const server = $derived(servers.byId(id));
  const active = $derived(server ? isActive(server.runtime.state) : false);
  const pending = $derived(lifecycle.pending(id));
  const awaitingRestart = $derived(server?.runtime.pendingRestart.length ?? 0);
  const showRestartBanner = $derived(
    (server?.runtime.state === 'starting' || server?.runtime.state === 'running') &&
      awaitingRestart > 0,
  );

  const TABS = [
    'console',
    'chat',
    'players',
    'companies',
    'settings',
    'newgrfs',
    'saves',
    'backups',
    'activity',
  ] as const;
  type Tab = (typeof TABS)[number];

  function parseTab(search: string): Tab {
    const requested = new URLSearchParams(search).get('tab');
    return TABS.find((candidate) => candidate === requested) ?? 'console';
  }

  const tab = $derived(parseTab(router.search));

  // Owned by the page, so that unread messages are counted from any tab.
  const chat = untrack(() => new ChatSession(id));
  onMount(() => chat.start());
  $effect(() => chat.setViewing(tab === 'chat'));

  const tabs = $derived([
    { value: 'console' as const, label: 'Console', icon: SquareTerminal },
    {
      value: 'chat' as const,
      label: 'Chat',
      icon: MessagesSquare,
      badge: chat.unread,
      badgeLabel: 'unread messages',
      badgeTone: 'new' as const,
    },
    {
      value: 'players' as const,
      label: 'Players',
      icon: Users,
      badge: server?.runtime.playerCount,
      badgeLabel: 'players online',
      badgeTone: 'neutral' as const,
    },
    {
      value: 'companies' as const,
      label: 'Companies',
      icon: Building2,
      badge: server?.runtime.companies.length,
      badgeLabel: 'companies',
      badgeTone: 'neutral' as const,
    },
    {
      value: 'settings' as const,
      label: 'Settings',
      icon: SlidersHorizontal,
      badge: awaitingRestart,
      badgeLabel: 'changes pending restart',
    },
    { value: 'newgrfs' as const, label: 'NewGRFs', icon: Blocks },
    { value: 'saves' as const, label: 'Savegames', icon: HardDrive },
    { value: 'backups' as const, label: 'Backups', icon: Archive },
    { value: 'activity' as const, label: 'Activity', icon: History },
  ]);

  // A panel is built on first use, then only hidden so that unsaved edits and
  // uploads survive a change of tab.
  const opened = new SvelteSet<Tab>();
  $effect(() => {
    opened.add(tab);
  });

  function selectTab(next: Tab): void {
    router.setQuery('tab', next === 'console' ? null : next);
  }

  let confirming = $state(false);
  let force = $state(false);

  const stats = $derived.by((): { label: string; value: string; title?: string }[] => {
    if (!server) return [];
    const { runtime, config } = server;
    const sampled = active && runtime.metrics.memoryBytes > 0;
    const startedAt = active ? runtime.startedAt : null;
    return [
      { label: 'Players', value: `${runtime.playerCount} / ${config.maxClients || '—'}` },
      { label: 'Game date', value: runtime.gameDate || '—' },
      { label: 'Map', value: mapLabel(server) },
      { label: 'CPU', value: sampled ? `${runtime.metrics.cpuPercent.toFixed(1)}%` : '—' },
      { label: 'Memory', value: sampled ? formatBytes(runtime.metrics.memoryBytes) : '—' },
      {
        label: 'Uptime',
        value: startedAt ? formatDuration((now() - Date.parse(startedAt)) / 1_000) : '—',
        title: startedAt ? `Started ${formatDateTime(startedAt)}` : undefined,
      },
    ];
  });

  function askDelete(): void {
    force = false;
    confirming = true;
  }

  async function confirmDelete(): Promise<void> {
    if (!server) return;
    const target = server.id;
    const deleted = await lifecycle.delete(server, active && force);
    confirming = false;
    const { route } = router;
    if (deleted && route.name === 'server-detail' && route.params.id === target) {
      router.navigate('/', { replace: true });
    }
  }
</script>

{#if !server}
  <section class="py-20 text-center">
    {#if !servers.hydrated || pending === 'delete'}
      <LoaderCircle class="mx-auto size-8 animate-spin text-zinc-600" />
      <p class="mt-4 text-sm text-zinc-400" role="status">
        {pending === 'delete' ? 'Deleting server…' : 'Waiting for live data…'}
      </p>
    {:else}
      <SearchX class="mx-auto size-10 text-zinc-600" />
      <h2 class="mt-4 text-xl font-semibold text-zinc-50">Server not found</h2>
      <p class="mt-2 text-sm text-zinc-400">It may have been deleted.</p>
      <a href="/" use:link class="btn btn-secondary mt-6">Back to Dashboard</a>
    {/if}
  </section>
{:else}
  <div class="space-y-6">
    <div class="space-y-3">
      <a href="/" use:link class="inline-flex items-center gap-1.5 text-sm text-zinc-400 hover:text-zinc-100">
        <ArrowLeft class="size-4" />
        Dashboard
      </a>
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="min-w-0 space-y-2">
          <h2 class="text-2xl font-semibold break-words text-zinc-50">{server.name}</h2>
          <div class="flex flex-wrap items-center gap-2">
            <ServerStatePill state={server.runtime.state} />
            <PortBadge port={server.gamePort} />
            {#if active && server.runtime.openttdVersion}
              <span class="badge font-mono">
                OpenTTD {server.runtime.openttdVersion.replace(/^OpenTTD\s+/, '')}
              </span>
            {/if}
          </div>
          {#if server.description}
            <p class="max-w-2xl text-sm break-words text-zinc-400">{server.description}</p>
          {/if}
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <LifecycleControls {server} />
          <button
            type="button"
            class="btn btn-secondary !text-rose-300"
            disabled={pending !== undefined}
            onclick={askDelete}
          >
            <Trash2 class="size-4" />
            Delete
          </button>
        </div>
      </div>
    </div>

    {#if server.runtime.lastError}
      <Alert title="Last error">
        <p class="font-mono text-xs break-all whitespace-pre-wrap">{server.runtime.lastError}</p>
        {#if server.runtime.exitCode !== null}
          <p class="mt-1 text-xs text-rose-300/70">Exit code {server.runtime.exitCode}</p>
        {/if}
      </Alert>
    {/if}

    <dl class="grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-zinc-800 bg-zinc-800 md:grid-cols-3 2xl:grid-cols-6">
      {#each stats as stat (stat.label)}
        <div class="min-w-0 bg-zinc-900 px-4 py-3" title={stat.title}>
          <dt class="text-xs font-medium tracking-wide text-zinc-500 uppercase">{stat.label}</dt>
          <dd class="mt-1 truncate font-mono text-sm text-zinc-100 tabular-nums" title={stat.title ?? stat.value}>
            {stat.value}
          </dd>
        </div>
      {/each}
    </dl>

    <div class="space-y-4">
      <TabBar label="Server sections" idPrefix="server" {tabs} value={tab} onselect={selectTab} />

      {#if showRestartBanner}
        <PendingRestartBanner {server} />
      {/if}

      <!-- The console stays mounted: it also feeds the CPU and memory figures. -->
      <div id="server-panel-console" role="tabpanel" aria-labelledby="server-tab-console" hidden={tab !== 'console'}>
        <div class="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_20rem]">
          <ConsoleTerminal {server} />
          <div class="grid min-w-0 items-start gap-6 md:grid-cols-2 xl:grid-cols-1">
            <PlayersPanel {server} />
            <ConfigCard {server} />
          </div>
        </div>
      </div>

      <div id="server-panel-chat" role="tabpanel" aria-labelledby="server-tab-chat" hidden={tab !== 'chat'}>
        {#if tab === 'chat' || opened.has('chat')}
          <ChatPanel {server} session={chat} />
        {/if}
      </div>

      <div id="server-panel-players" role="tabpanel" aria-labelledby="server-tab-players" hidden={tab !== 'players'}>
        {#if tab === 'players' || opened.has('players')}
          <PlayersModerationPanel {server} />
        {/if}
      </div>

      <div id="server-panel-companies" role="tabpanel" aria-labelledby="server-tab-companies" hidden={tab !== 'companies'}>
        {#if tab === 'companies' || opened.has('companies')}
          <CompaniesPanel {server} />
        {/if}
      </div>

      <div id="server-panel-settings" role="tabpanel" aria-labelledby="server-tab-settings" hidden={tab !== 'settings'}>
        {#if tab === 'settings' || opened.has('settings')}
          <SettingsPanel {server} />
        {/if}
      </div>

      <div id="server-panel-newgrfs" role="tabpanel" aria-labelledby="server-tab-newgrfs" hidden={tab !== 'newgrfs'}>
        {#if tab === 'newgrfs' || opened.has('newgrfs')}
          <NewGRFsPanel {server} />
        {/if}
      </div>

      <div id="server-panel-saves" role="tabpanel" aria-labelledby="server-tab-saves" hidden={tab !== 'saves'}>
        {#if tab === 'saves' || opened.has('saves')}
          <SavegamesPanel {server} />
        {/if}
      </div>

      <div id="server-panel-backups" role="tabpanel" aria-labelledby="server-tab-backups" hidden={tab !== 'backups'}>
        {#if tab === 'backups' || opened.has('backups')}
          <BackupsPanel {server} />
        {/if}
      </div>

      <div id="server-panel-activity" role="tabpanel" aria-labelledby="server-tab-activity" hidden={tab !== 'activity'}>
        {#if tab === 'activity' || opened.has('activity')}
          <ActivityFeed serverId={server.id} />
        {/if}
      </div>
    </div>
  </div>

  {#if confirming}
    <ConfirmModal
      title="Delete “{server.name}”?"
      confirmLabel={active ? 'Force stop and delete' : 'Delete server'}
      busy={pending === 'delete'}
      confirmDisabled={(active && !force) || (pending !== undefined && pending !== 'delete')}
      onconfirm={confirmDelete}
      oncancel={() => (confirming = false)}
    >
      <p>
        This permanently deletes the server, including its
        <strong class="text-zinc-200">configuration and savegames</strong>. It cannot be undone.
      </p>
      {#if active}
        <label class="flex cursor-pointer items-start gap-3 rounded-lg border border-rose-500/30 bg-rose-500/10 p-3 text-rose-200">
          <input type="checkbox" class="checkbox mt-0.5" disabled={pending === 'delete'} bind:checked={force} />
          <span>The server is active. Force stop it and delete it; connected players are dropped.</span>
        </label>
      {/if}
    </ConfirmModal>
  {/if}
{/if}
