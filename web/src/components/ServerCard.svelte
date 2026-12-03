<script lang="ts">
  import Building2 from '@lucide/svelte/icons/building-2';
  import Lock from '@lucide/svelte/icons/lock';
  import SquareTerminal from '@lucide/svelte/icons/square-terminal';
  import type { ServerView } from '../lib/api';
  import { link, serverHref } from '../lib/router.svelte';
  import { gameTypeLabel, isActive, mapLabel } from '../lib/server-meta';
  import LifecycleControls from './LifecycleControls.svelte';
  import PortBadge from './PortBadge.svelte';
  import ServerStatePill from './ServerStatePill.svelte';

  let { server }: { server: ServerView } = $props();

  const href = $derived(serverHref(server.id));
  const companyCount = $derived(isActive(server.runtime.state) ? server.runtime.companies.length : 0);
</script>

<article class="flex min-w-0 flex-col rounded-xl border border-zinc-800 bg-zinc-900/60">
  <div class="flex-1 space-y-3 p-4">
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <h3 class="truncate text-base font-semibold text-zinc-50">
          <a {href} use:link class="hover:text-emerald-300" title={server.name}>{server.name}</a>
        </h3>
        {#if server.description}
          <p class="line-clamp-2 text-sm break-words text-zinc-500">{server.description}</p>
        {/if}
      </div>
      <ServerStatePill state={server.runtime.state} />
    </div>

    <div class="flex flex-wrap items-center gap-1.5">
      <PortBadge port={server.gamePort} />
      {#if server.config.hasServerPassword}
        <span class="badge" title="A password is required to join">
          <Lock class="size-3" />
          Password
        </span>
      {/if}
      <span class="badge" title="Server visibility">{gameTypeLabel(server.config.serverGameType)}</span>
      {#if companyCount > 0}
        <span class="badge">
          <Building2 class="size-3" />
          {companyCount === 1 ? '1 company' : `${companyCount} companies`}
        </span>
      {/if}
    </div>

    <dl class="grid grid-cols-[auto_auto_minmax(0,1fr)] gap-x-4 gap-y-0.5 text-sm">
      <dt class="order-1 text-xs text-zinc-500">Players</dt>
      <dt class="order-2 text-xs text-zinc-500">Game date</dt>
      <dt class="order-3 text-xs text-zinc-500">Map</dt>
      <dd class="order-4 font-mono text-zinc-200 tabular-nums">
        {server.runtime.playerCount} / {server.config.maxClients || '—'}
      </dd>
      <dd class="order-5 font-mono whitespace-nowrap text-zinc-200 tabular-nums">
        {server.runtime.gameDate || '—'}
      </dd>
      <dd class="order-6 truncate text-zinc-200" title={mapLabel(server)}>{mapLabel(server)}</dd>
    </dl>

    {#if server.runtime.lastError}
      <p
        class="line-clamp-2 rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 font-mono text-xs break-all text-rose-200"
        title={server.runtime.lastError}
      >
        {server.runtime.lastError}
      </p>
    {/if}
  </div>

  <div class="flex flex-wrap items-center gap-2 border-t border-zinc-800 px-4 py-3">
    <LifecycleControls {server} />
    <a {href} use:link class="btn btn-secondary ml-auto">
      <SquareTerminal class="size-4" />
      Console
    </a>
  </div>
</article>
