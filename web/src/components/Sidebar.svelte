<script lang="ts">
  import Activity from '@lucide/svelte/icons/activity';
  import Archive from '@lucide/svelte/icons/archive';
  import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
  import LogOut from '@lucide/svelte/icons/log-out';
  import PanelLeftClose from '@lucide/svelte/icons/panel-left-close';
  import PanelLeftOpen from '@lucide/svelte/icons/panel-left-open';
  import Plus from '@lucide/svelte/icons/plus';
  import Settings from '@lucide/svelte/icons/settings';
  import UserRound from '@lucide/svelte/icons/user-round';
  import X from '@lucide/svelte/icons/x';
  import { auth } from '../lib/auth.svelte';
  import { formatVersion } from '../lib/format';
  import type { IconComponent } from '../lib/icons';
  import { link, router, serverHref, type RouteName } from '../lib/router.svelte';
  import { serverStateView } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import type { Tone } from '../lib/status';
  import { system } from '../lib/system.svelte';
  import { ws } from '../lib/ws.svelte';
  import BrandMark from './BrandMark.svelte';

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
    { href: '/', route: 'dashboard', label: 'Dashboard', icon: LayoutDashboard },
    { href: '/system', route: 'system', label: 'System', icon: Activity },
  ];

  const upcoming: { label: string; icon: IconComponent }[] = [
    { label: 'Savegames', icon: Archive },
    { label: 'Settings', icon: Settings },
  ];

  const dotClasses: Record<Tone, string> = {
    ok: 'bg-emerald-400',
    info: 'animate-pulse bg-sky-400 motion-reduce:animate-none',
    warn: 'bg-amber-400',
    danger: 'bg-rose-500',
    neutral: 'bg-zinc-600',
  };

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
    aria-label="Close navigation"
    onclick={onclose}
  ></button>
{/if}

<aside
  id="sidebar"
  class="fixed inset-y-0 left-0 z-40 flex w-64 flex-col border-r border-zinc-800 bg-zinc-900 transition-[translate,width,visibility] duration-200 motion-reduce:transition-none lg:visible lg:translate-x-0 {open
    ? 'translate-x-0'
    : 'invisible -translate-x-full'} {collapsed ? 'lg:w-16' : ''}"
>
  <div class="flex h-16 shrink-0 items-center gap-3 border-b border-zinc-800 px-4 {centerWhenCollapsed}">
    <BrandMark class="size-8 shrink-0" />
    <div class="min-w-0 flex-1 leading-tight {hideWhenCollapsed}">
      <div class="truncate text-sm font-semibold text-zinc-50">OpenTTD Manager</div>
      <div class="truncate text-xs text-zinc-500">Server control panel</div>
    </div>
    <button
      type="button"
      class="rounded-md p-1 text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100 lg:hidden"
      aria-label="Close navigation"
      onclick={onclose}
    >
      <X class="size-5" />
    </button>
  </div>

  <nav class="flex-1 space-y-6 overflow-y-auto p-3" aria-label="Main">
    <ul class="space-y-1">
      {#each navigation as item (item.href)}
        {@const active = router.route.name === item.route}
        <li>
          <a
            href={item.href}
            use:link
            onclick={onclose}
            title={collapsed ? item.label : undefined}
            aria-label={item.label}
            aria-current={active ? 'page' : undefined}
            class="flex items-center gap-3 rounded-lg border px-3 py-2 text-sm font-medium transition-colors {centerWhenCollapsed} {active
              ? 'border-emerald-500/25 bg-emerald-500/10 text-emerald-300'
              : 'border-transparent text-zinc-400 hover:bg-zinc-800/70 hover:text-zinc-100'}"
          >
            <item.icon class="size-4.5 shrink-0" />
            <span class={hideWhenCollapsed}>{item.label}</span>
          </a>
        </li>
      {/each}
    </ul>

    <div class={hideWhenCollapsed}>
      <div class="mb-1 flex items-center justify-between gap-2 pr-1 pl-3">
        <p class="text-[11px] font-semibold tracking-wider text-zinc-600 uppercase">Servers</p>
        <a
          href="/servers/new"
          use:link
          onclick={onclose}
          class="rounded-md p-1 hover:bg-zinc-800 hover:text-zinc-100 {router.route.name ===
          'server-create'
            ? 'text-emerald-300'
            : 'text-zinc-500'}"
          title="Create Server"
          aria-label="Create Server"
        >
          <Plus class="size-4" />
        </a>
      </div>
      {#if servers.totalCount === 0}
        <p class="px-3 py-1 text-xs text-zinc-600">
          {servers.hydrated ? 'No servers yet' : 'Loading…'}
        </p>
      {:else}
        <ul class="space-y-0.5">
          {#each servers.list as server (server.id)}
            {@const view = serverStateView(server.runtime.state)}
            {@const active = activeServer === server.id}
            <li>
              <a
                href={serverHref(server.id)}
                use:link
                onclick={onclose}
                title="{server.name} · {view.label}"
                aria-current={active ? 'page' : undefined}
                class="flex items-center gap-3 rounded-lg border px-3 py-1.5 text-sm transition-colors {active
                  ? 'border-emerald-500/25 bg-emerald-500/10 text-emerald-300'
                  : 'border-transparent text-zinc-400 hover:bg-zinc-800/70 hover:text-zinc-100'}"
              >
                <span class="mx-1.25 size-2 shrink-0 rounded-full {dotClasses[view.tone]}"></span>
                <span class="min-w-0 flex-1 truncate">{server.name}</span>
                <span class="sr-only">{view.label}</span>
                {#if server.runtime.playerCount > 0}
                  <span class="font-mono text-xs text-zinc-500" title="Connected players">
                    {server.runtime.playerCount}
                  </span>
                {/if}
              </a>
            </li>
          {/each}
        </ul>
      {/if}
    </div>

    <div>
      <p class="mb-1 px-3 text-[11px] font-semibold tracking-wider text-zinc-600 uppercase {hideWhenCollapsed}">
        Coming soon
      </p>
      <ul class="space-y-1">
        {#each upcoming as item (item.label)}
          <li
            title="{item.label} (coming soon)"
            class="flex cursor-not-allowed items-center gap-3 border border-transparent px-3 py-2 text-sm text-zinc-600 {centerWhenCollapsed}"
          >
            <item.icon class="size-4.5 shrink-0" />
            <span class="flex-1 {hideWhenCollapsed}">{item.label}</span>
            <span class="rounded border border-zinc-800 px-1.5 text-[10px] uppercase {hideWhenCollapsed}">
              Soon
            </span>
          </li>
        {/each}
      </ul>
    </div>
  </nav>

  <div class="space-y-2 border-t border-zinc-800 p-3">
    <div class="flex items-center gap-2 {collapsed ? 'lg:justify-center' : ''}">
      <UserRound class="ml-1 size-4.5 shrink-0 text-zinc-500 {hideWhenCollapsed}" />
      <span
        class="min-w-0 flex-1 truncate text-sm font-medium text-zinc-200 {hideWhenCollapsed}"
        title="Signed in as {auth.user?.username}"
      >
        {auth.user?.username}
      </span>
      <button
        type="button"
        class="flex items-center gap-1.5 rounded-md p-1.5 text-xs text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100"
        title="Log out {auth.user?.username}"
        aria-label="Log out"
        onclick={() => auth.logout()}
      >
        <LogOut class="size-4.5" />
        <span class={hideWhenCollapsed}>Logout</span>
      </button>
    </div>
    <div class="flex items-center justify-between gap-2 {centerWhenCollapsed}">
      <div class="min-w-0 px-1 text-xs text-zinc-500 {hideWhenCollapsed}">
        Backend
        <span class="ml-1 font-mono text-zinc-300">{version ? formatVersion(version) : '—'}</span>
      </div>
      <button
        type="button"
        class="hidden rounded-md p-1.5 text-zinc-500 hover:bg-zinc-800 hover:text-zinc-100 lg:block"
        aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
        title={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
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
