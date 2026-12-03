<script lang="ts">
  import Cpu from '@lucide/svelte/icons/cpu';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Plus from '@lucide/svelte/icons/plus';
  import Radio from '@lucide/svelte/icons/radio';
  import Server from '@lucide/svelte/icons/server';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import Users from '@lucide/svelte/icons/users';
  import { onMount } from 'svelte';
  import ActivityFeed from '../components/ActivityFeed.svelte';
  import ServerCard from '../components/ServerCard.svelte';
  import StatCard from '../components/StatCard.svelte';
  import { formatLatency, formatVersion } from '../lib/format';
  import { link } from '../lib/router.svelte';
  import { connectionView, openttdView } from '../lib/status';
  import { servers } from '../lib/servers.svelte';
  import { system } from '../lib/system.svelte';
  import { ws } from '../lib/ws.svelte';

  onMount(() => system.load());

  const serversHint = $derived.by(() => {
    if (!servers.hydrated) return 'Waiting for live data';
    if (servers.totalCount === 0) return 'No servers configured';
    return `${servers.runningCount} running of ${servers.totalCount}`;
  });

  const connection = $derived(connectionView(ws.status));
  const connectionHint = $derived.by(() => {
    if (!ws.isConnected) return 'Waiting for the backend';
    const parts: string[] = [];
    if (ws.serverVersion) parts.push(formatVersion(ws.serverVersion));
    if (ws.latencyMs !== null) parts.push(formatLatency(ws.latencyMs));
    return parts.join(' · ') || 'Connected';
  });

  const openttd = $derived(openttdView(system.info, system.error));
  const openttdHint = $derived.by(() => {
    if (system.error) return system.error.message;
    if (!system.info) return 'Querying the manager';
    if (!system.info.openttdAvailable) return system.info.openttdBin;
    return system.info.openttdVersion || system.info.openttdBin;
  });
</script>

<div class="space-y-6">
  <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
    <StatCard
      label="Active servers"
      value={servers.hydrated ? `${servers.runningCount} / ${servers.totalCount}` : '—'}
      hint={serversHint}
      tone={servers.runningCount > 0 ? 'ok' : 'neutral'}
      icon={Server}
    />
    <StatCard
      label="Online players"
      value={servers.hydrated ? String(servers.totalPlayers) : '—'}
      hint="Across all servers"
      icon={Users}
    />
    <StatCard
      label="WebSocket"
      value={connection.label}
      hint={connectionHint}
      tone={connection.tone}
      icon={Radio}
    />
    <StatCard
      label="OpenTTD binary"
      value={openttd.label}
      hint={openttdHint}
      tone={openttd.tone}
      icon={Cpu}
    />
  </div>

  {#if !system.error && system.info && !system.info.openttdAvailable}
    <div
      class="flex items-start gap-3 rounded-xl border border-rose-500/30 bg-rose-500/10 p-4 text-sm text-rose-200"
      role="alert"
    >
      <TriangleAlert class="mt-0.5 size-4.5 shrink-0" />
      <p>
        The OpenTTD binary <code class="font-mono break-all">{system.info.openttdBin}</code> was not
        found. Check the <code class="font-mono">OPENTTD_BIN</code> environment variable, then see
        <a href="/system" use:link class="underline underline-offset-2">System &amp; Diagnostics</a>.
      </p>
    </div>
  {/if}

  <section class="space-y-4" aria-labelledby="servers-heading">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 id="servers-heading" class="text-lg font-semibold text-zinc-50">Servers</h2>
      <a href="/servers/new" use:link class="btn btn-primary">
        <Plus class="size-4" />
        Create Server
      </a>
    </div>

    {#if !servers.hydrated}
      <div class="rounded-2xl border border-zinc-800 bg-zinc-900/40 px-6 py-14 text-center">
        <LoaderCircle class="mx-auto size-7 animate-spin text-zinc-600 motion-reduce:animate-none" />
        <p class="mt-3 text-sm text-zinc-400" role="status">Waiting for live data…</p>
      </div>
    {:else if servers.totalCount === 0}
      <div
        class="rounded-2xl border border-dashed border-zinc-700 bg-linear-to-b from-zinc-900/80 to-zinc-900/20 px-6 py-14 text-center"
      >
        <div
          class="mx-auto flex size-14 items-center justify-center rounded-2xl border border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
        >
          <Server class="size-7" />
        </div>
        <h3 class="mt-5 text-xl font-semibold text-zinc-50">No OpenTTD servers yet</h3>
        <p class="mx-auto mt-2 max-w-md text-sm text-zinc-400">
          Your dedicated servers will appear here with their state, players and ports, all updated
          live.
        </p>
        <a href="/servers/new" use:link class="btn btn-primary mt-6">
          <Plus class="size-4" />
          Create Server
        </a>
      </div>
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
