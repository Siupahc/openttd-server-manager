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
  import { t, tn } from '../lib/i18n.svelte';
  import { openttdView } from '../lib/status';
  import { system } from '../lib/system.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import { socketUrl, ws } from '../lib/ws.svelte';

  // Uptime is a point-in-time value, so fetch fresh data on every visit.
  onMount(() => {
    void system.refresh();
  });

  async function refresh(): Promise<void> {
    if (await system.refresh()) toasts.success(t('System info refreshed'));
    else toasts.error(t('Refresh failed'), system.error?.message);
  }

  const openttd = $derived(openttdView(system.info, system.error));

  const runtime = $derived.by((): Detail[] => {
    const info = system.info;
    if (!info) return [];
    const { start, end } = info.portRange;
    return [
      { label: t('Manager version'), value: formatVersion(info.version), mono: true },
      { label: t('Go version'), value: info.goVersion, mono: true },
      { label: t('OS / architecture'), value: `${info.os}/${info.arch}`, mono: true },
      { label: t('OpenTTD binary'), value: info.openttdBin, mono: true },
      {
        label: t('OpenTTD version'),
        value: info.openttdAvailable ? info.openttdVersion || t('Unknown') : t('Not detected'),
        mono: true,
      },
      {
        label: t('Game port range'),
        value: tn('{start}–{end} ({count} port)', '{start}–{end} ({count} ports)', end - start + 1, { start, end }),
        mono: true,
      },
      { label: t('Data directory'), value: info.dataDir, mono: true },
      { label: t('Uptime'), value: formatDuration(info.uptimeSeconds), mono: true },
      {
        label: t('Fetched at'),
        value: system.fetchedAt === null ? '—' : formatDateTime(system.fetchedAt),
      },
    ];
  });

  const connection = $derived.by((): Detail[] => {
    const pong = ws.lastPong;
    return [
      { label: t('Endpoint'), value: socketUrl(), mono: true },
      {
        label: t('Backend version'),
        value: ws.serverVersion ? formatVersion(ws.serverVersion) : '—',
        mono: true,
      },
      { label: t('Server time at hello'), value: ws.serverTime ? formatDateTime(ws.serverTime) : '—' },
      {
        label: t('Last event'),
        value: ws.lastEventAt === null ? '—' : formatClock(ws.lastEventAt),
        mono: true,
      },
      { label: t('Latency'), value: ws.latencyMs === null ? '—' : formatLatency(ws.latencyMs), mono: true },
      {
        label: t('Last pong'),
        value: !pong
          ? '—'
          : pong.serverTimestamp
            ? t('{time} (server: {timestamp})', {
                time: formatClock(pong.receivedAt),
                timestamp: pong.serverTimestamp,
              })
            : formatClock(pong.receivedAt),
        mono: true,
      },
      {
        label: t('Reconnection'),
        value:
          ws.status !== 'reconnecting'
            ? t('Idle')
            : ws.retryDelayMs === null
              ? t('Attempt {attempt}, in progress', { attempt: ws.reconnectAttempt })
              : t('Attempt {attempt}, after a {seconds}s backoff', {
                  attempt: ws.reconnectAttempt,
                  seconds: ws.retryDelayMs / 1000,
                }),
      },
    ];
  });
</script>

<div class="space-y-6">
  <TwoFactorCard />

  <div class="grid items-start gap-6 xl:grid-cols-2">
    <Card title={t('Runtime')} description={t('The manager and the OpenTTD build it uses by default')}>
      {#snippet actions()}
        <StatusPill tone={openttd.tone} label={t('OpenTTD: {status}', { status: openttd.label })} />
        <button type="button" class="btn btn-secondary" disabled={system.loading} onclick={refresh}>
          <RefreshCw class="size-4 {system.loading ? 'animate-spin' : ''}" />
          {t('Refresh')}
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
            {#if system.info}<br />{t('Showing the last known values.')}{/if}
          </p>
        </div>
      {/if}

      {#if system.info}
        <DetailList items={runtime} />
      {:else}
        <p class="px-5 py-10 text-center text-sm text-subtle">
          {system.loading ? t('Loading system information…') : t('System information is unavailable.')}
        </p>
      {/if}
    </Card>

    <Card title={t('Live connection')} description={t('Pushes server states, logs and players to this page')}>
      {#snippet actions()}
        <ConnectionBadge />
        {#if ws.status === 'disconnected'}
          <button type="button" class="btn btn-secondary" onclick={() => ws.connect()}>
            <Plug class="size-4" />
            {t('Connect')}
          </button>
        {:else}
          <button type="button" class="btn btn-secondary" onclick={() => ws.disconnect()}>
            <Unplug class="size-4" />
            {t('Disconnect')}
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
