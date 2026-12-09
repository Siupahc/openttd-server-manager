<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Copy from '@lucide/svelte/icons/copy';
  import Lock from '@lucide/svelte/icons/lock';
  import Palette from '@lucide/svelte/icons/palette';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import SearchX from '@lucide/svelte/icons/search-x';
  import { onDestroy, untrack } from 'svelte';
  import Alert from '../components/Alert.svelte';
  import BrandMark from '../components/BrandMark.svelte';
  import Card from '../components/Card.svelte';
  import CompanySwatch from '../components/CompanySwatch.svelte';
  import StatusPill from '../components/StatusPill.svelte';
  import { ApiError, getPublicServerStatus, type PublicServerStatus } from '../lib/api';
  import { copyText } from '../lib/clipboard';
  import { affiliation, companyName, companyNumber } from '../lib/companies';
  import { errorMessage } from '../lib/errors';
  import { capitalize, formatCurrency, formatNumber, formatTime } from '../lib/format';
  import { formatConnectAddress } from '../lib/invite';
  import type { Tone } from '../lib/status';
  import { theme } from '../lib/theme.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import { formatVersionLabel } from '../lib/versions.svelte';

  interface Props {
    id: string;
    /** Reports the document title this page wants. */
    ontitle?: (title: string) => void;
  }

  let { id, ontitle }: Props = $props();

  type Phase = 'loading' | 'ready' | 'unavailable' | 'error';

  // Read once per request and again on demand: there is no polling.
  let status = $state.raw<PublicServerStatus | null>(null);
  let phase = $state<Phase>('loading');
  let failure = $state<string | null>(null);
  let refreshing = $state(false);
  let requests = 0;

  async function load(target: string): Promise<void> {
    const request = ++requests;
    refreshing = true;
    try {
      const next = await getPublicServerStatus(target);
      if (request !== requests) return;
      status = next;
      phase = 'ready';
      failure = null;
    } catch (error) {
      if (request !== requests) return;
      if (error instanceof ApiError && error.status === 404) {
        status = null;
        phase = 'unavailable';
        failure = null;
      } else {
        failure = errorMessage(error);
        // What is on screen stays, marked as possibly stale.
        if (status === null) phase = 'error';
      }
    } finally {
      if (request === requests) refreshing = false;
    }
  }

  $effect(() => {
    const target = id;
    untrack(() => {
      status = null;
      phase = 'loading';
      failure = null;
      void load(target);
    });
  });

  $effect(() => {
    ontitle?.(
      phase === 'ready' && status
        ? `${status.name} · Server status`
        : phase === 'unavailable'
          ? 'Status page unavailable'
          : 'Server status',
    );
  });

  const address = $derived(
    status ? formatConnectAddress(status.publicHost, status.gamePort, window.location.hostname) : '',
  );
  const version = $derived(status ? formatVersionLabel(status.openttdVersion, status.flavor) : '');
  const isJgrpp = $derived(status?.flavor === 'jgrpp');
  const offline = $derived(status !== null && status.state !== 'running');

  const stateView = $derived.by((): { label: string; tone: Tone; pulse: boolean } => {
    switch (status?.state) {
      case 'running':
        return status.paused
          ? { label: 'Paused', tone: 'warn', pulse: false }
          : { label: 'Running', tone: 'ok', pulse: true };
      case 'starting':
        return { label: 'Starting', tone: 'info', pulse: true };
      case 'stopping':
        return { label: 'Stopping', tone: 'warn', pulse: false };
      default:
        return { label: 'Offline', tone: 'neutral', pulse: false };
    }
  });

  const mapLabel = $derived.by(() => {
    if (!status) return '—';
    const parts: string[] = [];
    if (status.mapWidth && status.mapHeight) parts.push(`${status.mapWidth}×${status.mapHeight}`);
    if (status.landscape) parts.push(capitalize(status.landscape));
    return parts.join(' · ') || '—';
  });

  const stats = $derived(
    status
      ? [
          { label: 'Players', value: `${status.playerCount} / ${status.maxClients || '—'}` },
          { label: 'Game date', value: status.gameDate || '—' },
          { label: 'Map', value: mapLabel },
        ]
      : [],
  );

  let copied = $state(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => clearTimeout(timer));

  async function copyAddress(): Promise<void> {
    if (!(await copyText(address))) {
      toasts.error('Could not copy', `The server address is ${address}`);
      return;
    }
    toasts.success('Address copied', address);
    copied = true;
    clearTimeout(timer);
    timer = setTimeout(() => (copied = false), 1_500);
  }
</script>

<div class="min-h-screen">
  <header class="border-b border-line bg-surface">
    <div class="mx-auto flex max-w-5xl items-center justify-between gap-3 px-4 py-3 sm:px-6">
      <div class="flex min-w-0 items-center gap-3">
        <BrandMark class="size-8 shrink-0" />
        <p class="label truncate text-subtle">OpenTTD Server Manager</p>
      </div>
      <div class="flex shrink-0 items-center gap-2">
        <button
          type="button"
          class="btn btn-secondary"
          title="Switch theme"
          aria-label="Theme: {theme.option.label}. Switch theme"
          onclick={() => theme.cycle()}
        >
          <Palette class="size-4" />
          <span class="hidden sm:inline">{theme.option.label}</span>
        </button>
        <button type="button" class="btn btn-secondary" disabled={refreshing} onclick={() => load(id)}>
          <RefreshCw class="size-4 {refreshing ? 'animate-spin motion-reduce:animate-none' : ''}" />
          Refresh
        </button>
      </div>
    </div>
  </header>

  <main class="mx-auto max-w-5xl space-y-6 px-4 py-6 sm:px-6 sm:py-8">
    {#if phase === 'loading'}
      <p class="py-20 text-center text-sm text-muted" role="status">Loading server status…</p>
    {:else if phase === 'unavailable'}
      <section class="py-16 text-center">
        <SearchX class="mx-auto size-10 text-faint" />
        <h1 class="mt-4 text-xl title font-semibold text-fg-strong">Status page unavailable</h1>
        <p class="mx-auto mt-2 max-w-md text-sm text-muted">
          This server either does not exist or its public status page is disabled.
        </p>
      </section>
    {:else if phase === 'error'}
      <div class="mx-auto max-w-md py-12">
        <Alert title="Could not load the status">{failure}</Alert>
      </div>
    {:else if status}
      {#if failure}
        <Alert title="Could not refresh">{failure}</Alert>
      {/if}

      <section class="space-y-3">
        <div class="flex flex-wrap items-center gap-3">
          <h1 class="min-w-0 text-2xl title font-semibold break-words text-fg-strong">{status.name}</h1>
          <StatusPill tone={stateView.tone} label={stateView.label} pulse={stateView.pulse} />
        </div>
        {#if status.description}
          <p class="max-w-2xl text-sm break-words whitespace-pre-line text-muted">{status.description}</p>
        {/if}
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="badge font-mono hover:border-line-hover hover:text-fg-strong"
            title="Copy {address}"
            aria-label="Server address {address}, copy it"
            onclick={copyAddress}
          >
            {address}
            {#if copied}
              <Check class="size-3 text-ok-fg" />
            {:else}
              <Copy class="size-3 text-subtle" />
            {/if}
          </button>
          {#if status.openttdVersion || isJgrpp}
            <span class="badge font-mono {isJgrpp ? '!tone-special' : ''}">{version}</span>
          {/if}
          {#if status.hasServerPassword}
            <span class="badge !tone-warn" title="You need the password to join">
              <Lock class="size-3" />
              Password required
            </span>
          {/if}
        </div>
      </section>

      <dl class="grid grid-cols-1 gap-px overflow-hidden rounded-xl border border-line bg-raised sm:grid-cols-3">
        {#each stats as stat (stat.label)}
          <div class="min-w-0 bg-surface px-4 py-3">
            <dt class="label text-subtle">{stat.label}</dt>
            <dd class="mt-1 truncate font-mono text-sm text-fg-strong tabular-nums" title={stat.value}>
              {stat.value}
            </dd>
          </div>
        {/each}
      </dl>

      <Card title="Players online" description="{status.playerCount} connected">
        {#if status.players.length === 0}
          <p class="px-4 py-6 text-center text-sm text-muted sm:px-5">
            {offline ? 'The server is offline.' : 'Nobody is online right now.'}
          </p>
        {:else}
          <ul class="divide-y divide-line">
            {#each status.players as player, index (`${index}:${player.name}`)}
              {@const where = affiliation(player.companyId, status.companies)}
              <li class="flex items-center justify-between gap-3 px-4 py-2.5 sm:px-5">
                <span class="min-w-0 truncate text-sm font-medium text-fg-strong">{player.name}</span>
                <span class="flex shrink-0 items-center gap-2 text-sm text-muted">
                  <CompanySwatch colour={where.colour} />
                  {where.label}
                </span>
              </li>
            {/each}
          </ul>
        {/if}
      </Card>

      <Card title="Companies" description="{status.companies.length} in the game">
        {#if status.companies.length === 0}
          <p class="px-4 py-6 text-center text-sm text-muted sm:px-5">
            {offline ? 'The server is offline.' : 'No companies yet.'}
          </p>
        {:else}
          <ul class="grid gap-4 p-4 sm:grid-cols-2 sm:p-5">
            {#each status.companies as company (company.id)}
              {@const performance = Math.max(0, Math.min(1000, company.performance))}
              <li class="sunken min-w-0 space-y-3 rounded-lg p-4">
                <div class="flex items-start justify-between gap-3">
                  <div class="flex min-w-0 items-center gap-2">
                    <CompanySwatch colour={company.colour} class="size-3.5" />
                    <div class="min-w-0">
                      <h3 class="truncate text-sm font-semibold text-fg-strong">
                        {companyName(company, company.id)}
                      </h3>
                      <p class="truncate text-xs text-subtle">
                        {company.isAI ? 'Computer player' : company.managerName || `Company ${companyNumber(company.id)}`}
                        {#if company.inauguratedYear}
                          · {status.wallclock ? `period ${company.inauguratedYear}` : `since ${company.inauguratedYear}`}
                        {/if}
                      </p>
                    </div>
                  </div>
                  <div class="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
                    {#if company.protected}
                      <span class="badge !tone-warn" title="This company is protected by a password">
                        <Lock class="size-3" />
                        Password
                      </span>
                    {/if}
                    {#if company.isAI}
                      <span class="badge !tone-special">AI</span>
                    {/if}
                  </div>
                </div>

                <dl class="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                  <div>
                    <dt class="label text-subtle">Company value</dt>
                    <dd class="font-mono text-fg-strong tabular-nums">{formatCurrency(company.companyValue)}</dd>
                  </div>
                  <div>
                    <dt class="label text-subtle">Online</dt>
                    <dd class="font-mono text-fg-strong tabular-nums">{formatNumber(company.playerCount)}</dd>
                  </div>
                  <div>
                    <dt class="label text-subtle">Vehicles</dt>
                    <dd class="font-mono text-fg-strong tabular-nums">{formatNumber(company.vehiclesTotal)}</dd>
                  </div>
                  <div>
                    <dt class="label text-subtle">Stations</dt>
                    <dd class="font-mono text-fg-strong tabular-nums">{formatNumber(company.stationsTotal)}</dd>
                  </div>
                </dl>

                <div>
                  <div class="mb-1 flex items-center justify-between text-xs">
                    <span class="label text-subtle">Performance</span>
                    <span class="font-mono text-fg tabular-nums">{performance} / 1000</span>
                  </div>
                  <div
                    class="h-1.5 overflow-hidden rounded-pill bg-raised"
                    role="meter"
                    aria-label="Performance"
                    aria-valuemin={0}
                    aria-valuemax={1000}
                    aria-valuenow={performance}
                  >
                    <div class="h-full rounded-pill bg-accent" style:width="{performance / 10}%"></div>
                  </div>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
      </Card>

      <p class="text-center text-xs text-subtle">
        Updated {formatTime(status.serverTime)} · Use Refresh for the latest status.
      </p>
    {/if}
  </main>
</div>
