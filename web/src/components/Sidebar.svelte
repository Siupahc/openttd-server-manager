<script lang="ts">
  import Activity from '@lucide/svelte/icons/activity';
  import Bell from '@lucide/svelte/icons/bell';
  import Blocks from '@lucide/svelte/icons/blocks';
  import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
  import LogOut from '@lucide/svelte/icons/log-out';
  import Palette from '@lucide/svelte/icons/palette';
  import PanelLeftClose from '@lucide/svelte/icons/panel-left-close';
  import PanelLeftOpen from '@lucide/svelte/icons/panel-left-open';
  import Plus from '@lucide/svelte/icons/plus';
  import UserRound from '@lucide/svelte/icons/user-round';
  import X from '@lucide/svelte/icons/x';
  import { auth } from '../lib/auth.svelte';
  import { formatVersion } from '../lib/format';
  import { msg, t } from '../lib/i18n.svelte';
  import type { IconComponent } from '../lib/icons';
  import { link, router, serverHref, type RouteName } from '../lib/router.svelte';
  import { serverStateView } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { system } from '../lib/system.svelte';
  import { theme } from '../lib/theme.svelte';
  import { ws } from '../lib/ws.svelte';
  import BrandMark from './BrandMark.svelte';
  import StatusLamp from './StatusLamp.svelte';

  interface Props {
    /** Whether the off-canvas drawer is shown on small screens. */
    open: boolean;
    /** Whether the sidebar is reduced to an icon rail on large screens. */
    collapsed: boolean;
    onclose: () => void;
    ontogglecollapse: () => void;
  }

  let { open, collapsed, onclose, ontogglecollapse }: Props = $props();

  const navigation: { href: string; route: RouteName; label: string; icon: IconComponent }[] = [
    { href: '/', route: 'dashboard', label: msg('Dashboard'), icon: LayoutDashboard },
    { href: '/newgrfs', route: 'newgrfs', label: msg('NewGRFs'), icon: Blocks },
    { href: '/webhooks', route: 'webhooks', label: msg('Webhooks'), icon: Bell },
    { href: '/system', route: 'system', label: msg('System'), icon: Activity },
  ];

  /** The current page in the navigation and the server list. */
  const ACTIVE =
    'border-accent/25 bg-accent/10 text-accent-fg signal:border-transparent signal:bg-transparent signal:bg-linear-to-r signal:from-accent/20 signal:to-transparent signal:text-fg-strong pixel:border-2 pixel:border-black pixel:bg-accent pixel:text-on-accent pixel:shadow-[inset_2px_2px_0_var(--accent-bevel-hi),inset_-2px_-2px_0_var(--accent-bevel-lo)]';
  const IDLE = 'border-transparent text-muted hover:bg-raised/70 hover:text-fg-strong';

  let panel = $state<HTMLElement>();
  let closeButton = $state<HTMLButtonElement>();

  // The open drawer takes the focus, then gives it back unless it went elsewhere.
  $effect(() => {
    if (!open) return;
    const opener = document.activeElement;
    closeButton?.focus();
    return () => {
      const { activeElement } = document;
      const elsewhere = activeElement !== document.body && !panel?.contains(activeElement);
      if (!elsewhere && opener instanceof HTMLElement) opener.focus();
    };
  });

  const activeServer = $derived(
    router.route.name === 'server-detail' ? router.route.params.id : null,
  );
  const version = $derived(ws.serverVersion ?? system.info?.version ?? null);
  const hideWhenCollapsed = $derived(collapsed ? 'lg:hidden' : '');
  const centerWhenCollapsed = $derived(collapsed ? 'lg:justify-center lg:px-0' : '');
</script>

{#if open}
  <button
    type="button"
    class="fixed inset-0 z-30 bg-black/60 backdrop-blur-sm lg:hidden"
    aria-label={t('Close navigation')}
    onclick={onclose}
  ></button>
{/if}

<aside
  bind:this={panel}
  id="sidebar"
  class="fixed inset-y-0 left-0 z-40 flex w-64 flex-col border-r border-line bg-surface duration-200 motion-reduce:transition-none lg:visible lg:translate-x-0 {open
    ? 'translate-x-0 transition-[translate,width]'
    : 'invisible -translate-x-full transition-[translate,width,visibility]'} {collapsed ? 'lg:w-16' : ''}"
>
  <span class="pointer-events-none absolute inset-y-0 left-0 hidden w-1 bg-accent signal:block" aria-hidden="true"></span>
  <div class="flex h-16 shrink-0 items-center gap-3 border-b border-line px-4 {centerWhenCollapsed}">
    <BrandMark class="size-8 shrink-0" />
    <div class="min-w-0 flex-1 leading-tight {hideWhenCollapsed}">
      <div class="title truncate text-sm font-semibold text-fg-strong signal:text-lg signal:font-extrabold pixel:text-base">OpenTTD Manager</div>
      <div class="truncate text-xs text-subtle">{t('Server control panel')}</div>
    </div>
    <button
      bind:this={closeButton}
      type="button"
      class="rounded-md p-1 text-muted hover:bg-raised hover:text-fg-strong lg:hidden"
      aria-label={t('Close navigation')}
      onclick={onclose}
    >
      <X class="size-5" />
    </button>
  </div>

  <nav class="flex-1 space-y-6 overflow-y-auto p-3" aria-label={t('Main')}>
    <ul class="space-y-1">
      {#each navigation as item (item.href)}
        {@const active = router.route.name === item.route}
        <li>
          <a
            href={item.href}
            use:link
            onclick={onclose}
            title={collapsed ? t(item.label) : undefined}
            aria-label={t(item.label)}
            aria-current={active ? 'page' : undefined}
            class="flex items-center gap-3 rounded-lg border px-3 py-2 text-sm font-medium transition-colors signal:font-label signal:text-base signal:font-semibold signal:tracking-wider signal:uppercase pixel:font-display pixel:text-base {centerWhenCollapsed} {active
              ? ACTIVE
              : IDLE}"
          >
            <item.icon class="size-4.5 shrink-0" />
            <span class={hideWhenCollapsed}>{t(item.label)}</span>
          </a>
        </li>
      {/each}
    </ul>

    <div class={hideWhenCollapsed}>
      <div class="mb-1 flex items-center justify-between gap-2 pr-1 pl-3">
        <p class="label text-subtle">{t('Servers')}</p>
        <a
          href="/servers/new"
          use:link
          onclick={onclose}
          class="rounded-md p-1 hover:bg-raised hover:text-fg-strong {router.route.name ===
          'server-create'
            ? 'text-accent-fg'
            : 'text-subtle'}"
          title={t('Create Server')}
          aria-label={t('Create Server')}
        >
          <Plus class="size-4" />
        </a>
      </div>
      {#if servers.totalCount === 0}
        <p class="px-3 py-1 text-xs text-subtle">
          {servers.hydrated ? t('No servers yet') : t('Loading…')}
        </p>
      {:else}
        <ul class="space-y-0.5">
          {#each servers.list as server (server.id)}
            {@const view = serverStateView(server.runtime.state, servers.stale)}
            {@const active = activeServer === server.id}
            <li>
              <a
                href={serverHref(server.id)}
                use:link
                onclick={onclose}
                title="{server.name} · {view.label}"
                aria-current={active ? 'page' : undefined}
                class="flex items-center gap-3 rounded-lg border px-3 py-1.5 text-sm transition-colors {active
                  ? ACTIVE
                  : IDLE}"
              >
                <span class="flex w-4.5 shrink-0 justify-center">
                  <StatusLamp tone={view.tone} pulse={view.pulse && view.tone !== 'ok'} />
                </span>
                <span class="min-w-0 flex-1 truncate">{server.name}</span>
                <span class="sr-only">{view.label}</span>
                {#if server.runtime.playerCount > 0}
                  <span class="font-mono text-xs {active ? '' : 'text-subtle'}" title={t('Connected players')}>
                    {server.runtime.playerCount}
                  </span>
                {/if}
              </a>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  </nav>

  <div class="space-y-2 border-t border-line p-3">
    <div class="flex items-center gap-2 {collapsed ? 'lg:justify-center' : ''}">
      <UserRound class="ml-1 size-4.5 shrink-0 text-subtle {hideWhenCollapsed}" />
      <span
        class="min-w-0 flex-1 truncate text-sm font-medium text-fg {hideWhenCollapsed}"
        title={t('Signed in as {username}', { username: auth.user?.username ?? '' })}
      >
        {auth.user?.username}
      </span>
      <button
        type="button"
        class="flex items-center gap-1.5 rounded-md p-1.5 text-xs text-muted hover:bg-raised hover:text-fg-strong"
        title={t('Log out {username}', { username: auth.user?.username ?? '' })}
        aria-label={t('Log out')}
        onclick={() => auth.logout()}
      >
        <LogOut class="size-4.5" />
        <span class={hideWhenCollapsed}>{t('Logout')}</span>
      </button>
    </div>
    <div class="flex items-center justify-between gap-2 {centerWhenCollapsed}">
      <div class="min-w-0 px-1 text-xs text-subtle {hideWhenCollapsed}">
        {t('Backend')}
        <span class="ml-1 font-mono text-fg-soft">{version ? formatVersion(version) : '—'}</span>
      </div>
      <button
        type="button"
        class="ml-auto rounded-md p-1.5 text-subtle hover:bg-raised hover:text-fg-strong {hideWhenCollapsed}"
        title={t('Theme: {theme} (click to switch)', { theme: t(theme.option.label) })}
        aria-label={t('Switch theme, current theme {theme}', { theme: t(theme.option.label) })}
        onclick={() => theme.cycle()}
      >
        <Palette class="size-4.5" />
      </button>
      <button
        type="button"
        class="hidden rounded-md p-1.5 text-subtle hover:bg-raised hover:text-fg-strong lg:block"
        aria-label={collapsed ? t('Expand sidebar') : t('Collapse sidebar')}
        title={collapsed ? t('Expand sidebar') : t('Collapse sidebar')}
        onclick={ontogglecollapse}
      >
        {#if collapsed}
          <PanelLeftOpen class="size-4.5" />
        {:else}
          <PanelLeftClose class="size-4.5" />
        {/if}
      </button>
    </div>
  </div>
</aside>
