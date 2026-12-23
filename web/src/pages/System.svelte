<script lang="ts">
  import Plug from '@lucide/svelte/icons/plug';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import Unplug from '@lucide/svelte/icons/unplug';
  import { onMount } from 'svelte';
  import AppearanceCard from '../components/AppearanceCard.svelte';
  import Card from '../components/Card.svelte';
  import ConnectionBadge from '../components/ConnectionBadge.svelte';
  import DetailList, { type Detail } from '../components/DetailList.svelte';
  import EventInspector from '../components/EventInspector.svelte';
  import ManagerUpdateCard from '../components/ManagerUpdateCard.svelte';
  import OpenTTDVersionsCard from '../components/OpenTTDVersionsCard.svelte';
  import StatusPill from '../components/StatusPill.svelte';
  import TwoFactorCard from '../components/TwoFactorCard.svelte';
  import { formatClock, formatDateTime, formatDuration, formatLatency, formatVersion } from '../lib/format';
  import { openttdView } from '../lib/status';
  import { system } from '../lib/system.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import { socketUrl, ws } from '../lib/ws.svelte';

  // Uptime is a point-in-time value, so fetch fresh data on every visit.
  onMount(() => {
    void system.refresh();
  });

  async function refresh(): Promise<void> {
    if (await system.refresh()) toasts.success('System info refreshed');
    else toasts.error('Refresh failed', system.error?.message);
  }

  const openttd = $derived(openttdView(system.info, system.error));

  const runtime = $derived.by((): Detail[] => {
    const info = system.info;
    if (!info) return [];
    const { start, end } = info.portRange;
    return [
      { label: 'Manager version', value: formatVersion(info.version), mono: true },
      { label: 'Go version', value: info.goVersion, mono: true },
      { label: 'OS / architecture', value: `${info.os}/${info.arch}`, mono: true },
      { label: 'OpenTTD binary', value: info.openttdBin, mono: true },
      {
        label: 'OpenTTD version',
        value: info.openttdAvailable ? info.openttdVersion || 'Unknown' : 'Not detected',
        mono: true,
      },
      { label: 'Game port range', value: `${start}–${end} (${end - start + 1} ports)`, mono: true },
      { label: 'Data directory', value: info.dataDir, mono: true },
      { label: 'Uptime', value: formatDuration(info.uptimeSeconds), mono: true },
      {
        label: 'Fetched at',
        value: system.fetchedAt === null ? '—' : formatDateTime(system.fetchedAt),
      },
    ];
  });

  const connection = $derived.by((): Detail[] => {
    const pong = ws.lastPong;
    return [
      { label: 'Endpoint', value: socketUrl(), mono: true },
      {
        label: 'Backend version',
        value: ws.serverVersion ? formatVersion(ws.serverVersion) : '—',
        mono: true,
      },
      { label: 'Server time at hello', value: ws.serverTime ? formatDateTime(ws.serverTime) : '—' },
      {
        label: 'Last event',
        value: ws.lastEventAt === null ? '—' : formatClock(ws.lastEventAt),
        mono: true,
      },
      { label: 'Latency', value: ws.latencyMs === null ? '—' : formatLatency(ws.latencyMs), mono: true },
      {
        label: 'Last pong',
        value: pong
          ? `${formatClock(pong.receivedAt)}${pong.serverTimestamp ? ` (server: ${pong.serverTimestamp})` : ''}`
          : '—',
        mono: true,
      },
      {
        label: 'Reconnection',
        value:
          ws.status === 'reconnecting'
            ? `Attempt ${ws.reconnectAttempt}${ws.retryDelayMs === null ? ', in progress' : `, after a ${ws.retryDelayMs / 1000}s backoff`}`
            : 'Idle',
      },
    ];
  });
</script>

<div class="space-y-6">
  <TwoFactorCard />

  <div class="grid items-start gap-6 xl:grid-cols-2">
    <Card title="Runtime" description="The manager and the OpenTTD build it uses by default">
      {#snippet actions()}
        <StatusPill tone={openttd.tone} label="OpenTTD: {openttd.label}" />
        <button type="button" class="btn btn-secondary" disabled={system.loading} onclick={refresh}>
          <RefreshCw class="size-4 {system.loading ? 'animate-spin' : ''}" />
          Refresh
        </button>
      {/snippet}

      {#if system.error}
        <div
          class="flex items-start gap-3 border-b border-warn/20 bg-warn/10 px-4 py-3 text-sm text-warn-fg sm:px-5"
          role="alert"
        >
          <TriangleAlert class="mt-0.5 size-4 shrink-0" />
          <p>
            {system.error.message}
            <span class="font-mono text-xs text-warn-fg/70">({system.error.code})</span>
            {#if system.info}<br />Showing the last known values.{/if}
          </p>
        </div>
      {/if}

      {#if system.info}
        <DetailList items={runtime} />
      {:else}
        <p class="px-5 py-10 text-center text-sm text-subtle">
          {system.loading ? 'Loading system information…' : 'System information is unavailable.'}
        </p>
      {/if}
    </Card>

    <Card title="Live connection" description="Pushes server states, logs and players to this page">
      {#snippet actions()}
        <ConnectionBadge />
        {#if ws.status === 'disconnected'}
          <button type="button" class="btn btn-secondary" onclick={() => ws.connect()}>
            <Plug class="size-4" />
            Connect
          </button>
        {:else}
          <button type="button" class="btn btn-secondary" onclick={() => ws.disconnect()}>
            <Unplug class="size-4" />
            Disconnect
          </button>
        {/if}
      {/snippet}

      <DetailList items={connection} />
    </Card>
  </div>

  <AppearanceCard />

  <ManagerUpdateCard />

  <OpenTTDVersionsCard />

  <EventInspector />
</div>
