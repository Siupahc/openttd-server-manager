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
  import Users from '@lucide/svelte/icons/users';
  import { onMount, untrack } from 'svelte';
  import ActivityFeed from '../components/ActivityFeed.svelte';
  import Alert from '../components/Alert.svelte';
  import BackupsPanel from '../components/BackupsPanel.svelte';
  import ChatPanel from '../components/ChatPanel.svelte';
  import CompaniesPanel from '../components/CompaniesPanel.svelte';
  import ConfigCard from '../components/ConfigCard.svelte';
  import ConsoleTerminal from '../components/ConsoleTerminal.svelte';
  import CopyInviteButton from '../components/CopyInviteButton.svelte';
  import DeleteServerButton from '../components/DeleteServerButton.svelte';
  import LifecycleControls from '../components/LifecycleControls.svelte';
  import NewGRFsPanel from '../components/NewGRFsPanel.svelte';
  import PendingRestartBanner from '../components/PendingRestartBanner.svelte';
  import PlayersModerationPanel from '../components/PlayersModerationPanel.svelte';
  import PlayersPanel from '../components/PlayersPanel.svelte';
  import PortBadge from '../components/PortBadge.svelte';
  import SavegamesPanel from '../components/SavegamesPanel.svelte';
  import PausedBadge from '../components/PausedBadge.svelte';
  import ServerStatePill from '../components/ServerStatePill.svelte';
  import SettingsPanel from '../components/SettingsPanel.svelte';
  import TabBar from '../components/TabBar.svelte';
  import VersionBadge from '../components/VersionBadge.svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { ChatSession } from '../lib/chat.svelte';
  import { now } from '../lib/clock';
  import { formatBytes, formatDateTime, formatDuration } from '../lib/format';
  import { i18n, t, tn } from '../lib/i18n.svelte';
  import { lifecycle } from '../lib/lifecycle.svelte';
  import { link, router } from '../lib/router.svelte';
  import { isActive, mapLabel } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { serverVersionLabel } from '../lib/versions.svelte';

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
    { value: 'console' as const, label: t('Console'), icon: SquareTerminal },
    {
      value: 'chat' as const,
      label: t('Chat'),
      icon: MessagesSquare,
      badge: chat.unread,
      badgeLabel: tn('unread message', 'unread messages', chat.unread),
      badgeTone: 'new' as const,
    },
    {
      value: 'players' as const,
      label: t('Players'),
      icon: Users,
      badge: server?.runtime.playerCount,
      badgeLabel: tn('player online', 'players online', server?.runtime.playerCount ?? 0),
      badgeTone: 'neutral' as const,
    },
    {
      value: 'companies' as const,
      label: t('Companies'),
      icon: Building2,
      badge: server?.runtime.companies.length,
      badgeLabel: tn('company', 'companies', server?.runtime.companies.length ?? 0),
      badgeTone: 'neutral' as const,
    },
    {
      value: 'settings' as const,
      label: t('Settings'),
      icon: SlidersHorizontal,
      badge: awaitingRestart,
      badgeLabel: tn('change pending restart', 'changes pending restart', awaitingRestart),
    },
    { value: 'newgrfs' as const, label: t('NewGRFs'), icon: Blocks },
    { value: 'saves' as const, label: t('Savegames'), icon: HardDrive },
    { value: 'backups' as const, label: t('Backups'), icon: Archive },
    { value: 'activity' as const, label: t('Activity'), icon: History },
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

  const stats = $derived.by((): { label: string; value: string; title?: string }[] => {
    if (!server) return [];
    const { runtime, config } = server;
    const sampled = active && runtime.metrics.memoryBytes > 0;
    const startedAt = active ? runtime.startedAt : null;
    const percent = new Intl.NumberFormat(i18n.tag, {
      style: 'percent',
      minimumFractionDigits: 1,
      maximumFractionDigits: 1,
    });
    return [
      { label: t('Players'), value: `${runtime.playerCount} / ${config.maxClients || '—'}` },
      { label: t('Game date'), value: runtime.gameDate || '—' },
      { label: t('Map'), value: mapLabel(server) },
      { label: t('CPU'), value: sampled ? percent.format(runtime.metrics.cpuPercent / 100) : '—' },
      { label: t('Memory'), value: sampled ? formatBytes(runtime.metrics.memoryBytes) : '—' },
      {
        label: t('Uptime'),
        value: startedAt ? formatDuration((now() - Date.parse(startedAt)) / 1_000) : '—',
        title: startedAt ? t('Started {time}', { time: formatDateTime(startedAt) }) : undefined,
      },
    ];
  });

  /** Leaves the page once its server is deleted, unless the user moved on. */
  function leaveDeleted(target: string): void {
    const { route } = router;
    if (route.name === 'server-detail' && route.params.id === target) {
      router.navigate('/', { replace: true, force: true });
    }
  }
</script>

{#if !server}
  <section class="py-20 text-center">
    {#if !servers.hydrated || pending === 'delete'}
      <LoaderCircle class="mx-auto size-8 animate-spin text-faint" />
      <p class="mt-4 text-sm text-muted" role="status">
        {pending === 'delete' ? t('Deleting server…') : t('Waiting for live data…')}
      </p>
    {:else}
      <SearchX class="mx-auto size-10 text-faint" />
      <h2 class="mt-4 text-xl title font-semibold text-fg-strong">{t('Server not found')}</h2>
      <p class="mt-2 text-sm text-muted">{t('It may have been deleted.')}</p>
      <a href="/" use:link class="btn btn-secondary mt-6">{t('Back to Dashboard')}</a>
    {/if}
  </section>
{:else}
  <div class="space-y-6">
    <div class="space-y-3">
      <a href="/" use:link class="inline-flex items-center gap-1.5 text-sm text-muted hover:text-fg-strong">
        <ArrowLeft class="size-4" />
        {t('Dashboard')}
      </a>
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="min-w-0 space-y-2">
          <!-- The top bar has room for the name from `sm` up. -->
          <h2 class="text-2xl title font-semibold break-words text-fg-strong sm:hidden">{server.name}</h2>
          <div class="flex flex-wrap items-center gap-2">
            <ServerStatePill state={server.runtime.state} />
            <PausedBadge runtime={server.runtime} />
            <PortBadge port={server.gamePort} />
            <VersionBadge label={serverVersionLabel(server)} flavor={server.flavor} mono />
          </div>
          {#if server.description}
            <p class="max-w-2xl text-sm break-words text-muted">{server.description}</p>
          {/if}
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <CopyInviteButton {server} />
          <LifecycleControls {server} />
          <DeleteServerButton {server} ondeleted={leaveDeleted} />
        </div>
      </div>
    </div>

    {#if server.runtime.lastError}
      <Alert title={t('Last error')}>
        <p class="font-mono text-xs break-all whitespace-pre-wrap">{server.runtime.lastError}</p>
        {#if server.runtime.exitCode !== null}
          <p class="mt-1 text-xs text-danger-fg/70">{t('Exit code {code}', { code: server.runtime.exitCode })}</p>
        {/if}
      </Alert>
    {/if}

    <dl class="grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-line bg-raised md:grid-cols-3 xl:grid-cols-[repeat(2,minmax(0,1fr))_minmax(0,1.6fr)_repeat(3,minmax(0,1fr))]">
      {#each stats as stat (stat.label)}
        <div class="min-w-0 bg-surface px-4 py-3" title={stat.title}>
          <dt class="label text-subtle">{stat.label}</dt>
          <dd class="mt-1 truncate font-mono text-sm text-fg-strong tabular-nums" title={stat.title ?? stat.value}>
            {stat.value}
          </dd>
        </div>
      {/each}
    </dl>

    <div class="space-y-4">
      <TabBar label={t('Server sections')} idPrefix="server" {tabs} value={tab} onselect={selectTab} />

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
          <CompaniesPanel {server} active={tab === 'companies'} />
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

{/if}
