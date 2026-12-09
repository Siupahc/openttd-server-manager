<script lang="ts">
  import Bot from '@lucide/svelte/icons/bot';
  import Eraser from '@lucide/svelte/icons/eraser';
  import Eye from '@lucide/svelte/icons/eye';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Lock from '@lucide/svelte/icons/lock';
  import LogOut from '@lucide/svelte/icons/log-out';
  import MessageSquare from '@lucide/svelte/icons/message-square';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import Users from '@lucide/svelte/icons/users';
  import { evictCompanyPlayers, movePlayer, type Company, type Player } from '../lib/api';
  import { companyName, companyNumber, SPECTATOR_ID, totalCount, VEHICLE_KINDS } from '../lib/companies';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatCurrency, formatNumber } from '../lib/format';
  import { companyColour } from '../lib/openttd-colors';
  import { toasts } from '../lib/toasts.svelte';
  import CompanySwatch from './CompanySwatch.svelte';

  interface Props {
    serverId: string;
    company: Company;
    /** The players connected to this company. */
    players: Player[];
    /** Why nothing can be asked of the running game right now. */
    blocker: string | null;
    /** Why the company cannot be reset right now. */
    resetBlocker: string | null;
    onreset: () => void;
    onmessage: () => void;
    /** JGRPP wallclock timekeeping: companies are founded in periods, not years. */
    wallclock?: boolean;
  }

  let {
    serverId,
    company,
    players,
    blocker,
    resetBlocker,
    onreset,
    onmessage,
    wallclock = false,
  }: Props = $props();

  /** Client IDs being moved to the spectators. */
  let moving = $state<number[]>([]);
  let evicting = $state(false);

  const colour = $derived(companyColour(company.colour));
  const name = $derived(companyName(company, company.id));
  const performance = $derived(Math.max(0, Math.min(1000, company.performance)));

  const money = $derived([
    { label: 'Cash', value: formatCurrency(company.money), classes: company.money < 0 ? 'text-danger-fg' : 'text-fg-strong' },
    { label: 'Loan', value: formatCurrency(company.loan), classes: 'text-fg-strong' },
    {
      label: 'Annual income',
      value: formatCurrency(company.income),
      classes: company.income > 0 ? 'text-ok-fg' : company.income < 0 ? 'text-danger-fg' : 'text-fg-strong',
    },
    { label: 'Company value', value: formatCurrency(company.companyValue), classes: 'text-fg-strong' },
  ]);

  const canMessage = $derived(!company.isAI && blocker === null);
  const canEvict = $derived(!company.isAI && company.playerCount > 0 && blocker === null);
  const footerNote = $derived(
    resetBlocker ??
      (company.playerCount > 0
        ? `${company.playerCount} player${company.playerCount === 1 ? ' is' : 's are'} online.`
        : 'This company is idle.'),
  );

  async function toSpectators(player: Player): Promise<void> {
    if (blocker || moving.includes(player.clientId)) return;
    const { clientId, name: playerName } = player;
    moving = [...moving, clientId];
    try {
      await movePlayer(serverId, clientId, SPECTATOR_ID);
      toasts.success('Player moved', `${playerName} → the spectators`);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not move ${playerName}`, errorMessage(error));
    } finally {
      moving = moving.filter((id) => id !== clientId);
    }
  }

  async function evictAll(): Promise<void> {
    if (!canEvict || evicting) return;
    const label = `${companyNumber(company.id)} ${name}`;
    evicting = true;
    try {
      const { moved } = await evictCompanyPlayers(serverId, company.id);
      toasts.success(
        moved === 0 ? 'Nobody to move' : 'Players moved',
        moved === 0 ? `Nobody was left in ${label}` : `${moved} player${moved === 1 ? '' : 's'} of ${label} → the spectators`,
      );
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not evict the players of ${label}`, errorMessage(error));
    } finally {
      evicting = false;
    }
  }
</script>

<article class="flex min-w-0 flex-col overflow-hidden surface">
  <div class="h-1" style:background-color={colour.hex}></div>

  <div class="flex-1 space-y-4 p-4">
    <header class="space-y-2">
      <div class="min-w-0">
        <h3 class="flex items-center gap-2 text-base title font-semibold text-fg-strong">
          <CompanySwatch colour={company.colour} class="size-3.5" />
          <span class="font-mono text-sm text-muted">{companyNumber(company.id)}</span>
          <span class="min-w-0 truncate" title={name}>{name}</span>
          <span class="sr-only">({colour.name})</span>
        </h3>
        <p class="truncate text-sm text-subtle">{company.managerName || 'Unknown manager'}</p>
      </div>
      <div class="flex flex-wrap items-center gap-1.5">
        {#if company.isAI}
          <span class="badge !tone-special">
            <Bot class="size-3" />
            AI
          </span>
        {/if}
        {#if company.quartersOfBankruptcy > 0}
          <span
            class="badge !border-danger/40 !bg-danger/15 !text-danger-fg"
            title="In trouble for {company.quartersOfBankruptcy} quarter(s)"
          >
            <TriangleAlert class="size-3" />
            Bankruptcy risk
          </span>
        {/if}
        {#if company.protected}
          <span class="badge !tone-warn" title="This company is protected by a password">
            <Lock class="size-3" />
            Password
          </span>
        {/if}
        {#if company.inauguratedYear}
          <span class="badge" title={wallclock ? 'Founded in this wallclock period' : undefined}>
            {wallclock ? `Period ${company.inauguratedYear}` : `Since ${company.inauguratedYear}`}
          </span>
        {/if}
        <span class="badge {company.playerCount > 0 ? '!tone-ok' : ''}">
          <Users class="size-3" />
          {company.playerCount} online
        </span>
      </div>
    </header>

    <dl class="grid grid-cols-2 gap-x-4 gap-y-3">
      {#each money as item (item.label)}
        <div class="min-w-0">
          <dt class="text-xs text-subtle">{item.label}</dt>
          <dd class="truncate font-mono text-sm tabular-nums {item.classes}" title={item.value}>{item.value}</dd>
        </div>
      {/each}
      <div class="min-w-0">
        <dt class="text-xs text-subtle">Performance</dt>
        <dd class="space-y-1">
          <p class="font-mono text-sm text-fg-strong tabular-nums">
            {company.performance}<span class="text-faint"> / 1000</span>
          </p>
          <div class="h-1.5 overflow-hidden rounded-pill bg-raised" aria-hidden="true">
            <div class="h-full rounded-pill bg-ok" style:width="{performance / 10}%"></div>
          </div>
        </dd>
      </div>
      <div class="min-w-0">
        <dt class="text-xs text-subtle">Delivered cargo <span class="text-faint">(this quarter)</span></dt>
        <dd class="font-mono text-sm text-fg-strong tabular-nums">{formatNumber(company.deliveredCargo)}</dd>
      </div>
    </dl>

    <div class="overflow-x-auto rounded-lg border border-line">
      <table class="w-full text-center text-xs">
        <caption class="sr-only">Fleet and infrastructure of {name}</caption>
        <thead class="text-subtle">
          <tr>
            <td></td>
            {#each VEHICLE_KINDS as kind (kind.key)}
              <th scope="col" class="px-1 py-1.5 font-medium">{kind.label}</th>
            {/each}
            <th scope="col" class="px-1 py-1.5 font-semibold text-fg-soft">Total</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70 border-t border-line font-mono tabular-nums">
          <tr>
            <th scope="row" class="px-2 py-1 text-left font-sans font-medium text-subtle">Vehicles</th>
            {#each VEHICLE_KINDS as kind (kind.key)}
              <td class="px-1 py-1 {company.vehicles[kind.key] ? 'text-fg-strong' : 'text-faint'}">{company.vehicles[kind.key]}</td>
            {/each}
            <td class="px-1 py-1 font-semibold text-fg-strong">{totalCount(company.vehicles)}</td>
          </tr>
          <tr>
            <th scope="row" class="px-2 py-1 text-left font-sans font-medium text-subtle">Stations</th>
            {#each VEHICLE_KINDS as kind (kind.key)}
              <td class="px-1 py-1 {company.stations[kind.key] ? 'text-fg-strong' : 'text-faint'}" title={kind.station}>{company.stations[kind.key]}</td>
            {/each}
            <td class="px-1 py-1 font-semibold text-fg-strong">{totalCount(company.stations)}</td>
          </tr>
        </tbody>
      </table>
    </div>

    {#if players.length > 0}
      <section class="overflow-hidden rounded-lg border border-line" aria-label="Players online in {name}">
        <h4 class="flex items-center gap-1.5 border-b border-line px-2.5 py-1.5 text-xs font-medium text-subtle">
          <Users class="size-3" />
          Online players
        </h4>
        <ul class="divide-y divide-line/70">
          {#each players as player (player.clientId)}
            <li class="flex items-center gap-2 px-2.5 py-1.5 text-sm">
              <span class="min-w-0 flex-1 truncate font-medium text-fg-strong" title={player.name}>{player.name}</span>
              <span class="font-mono text-xs text-faint tabular-nums">#{player.clientId}</span>
              <button
                type="button"
                class="btn btn-secondary !p-1.5"
                title={blocker ?? `Move ${player.name} to the spectators`}
                aria-label="Move {player.name} to the spectators"
                disabled={blocker !== null || moving.includes(player.clientId)}
                onclick={() => toSpectators(player)}
              >
                {#if moving.includes(player.clientId)}
                  <LoaderCircle class="size-3.5 animate-spin motion-reduce:animate-none" />
                {:else}
                  <Eye class="size-3.5" />
                {/if}
              </button>
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  </div>

  <footer class="space-y-2 border-t border-line px-4 py-3">
    <p class="text-xs text-subtle">{footerNote}</p>
    <div class="flex flex-wrap items-center gap-2">
      {#if !company.isAI}
        <button
          type="button"
          class="btn btn-secondary !px-2.5 !py-1 text-xs"
          title={blocker ?? 'Send a message to the players of this company'}
          disabled={!canMessage}
          onclick={onmessage}
        >
          <MessageSquare class="size-3.5" />
          Message
        </button>
      {/if}
      {#if canEvict}
        <button
          type="button"
          class="btn btn-secondary !px-2.5 !py-1 text-xs"
          title="Move every online player of this company to the spectators"
          disabled={evicting}
          onclick={evictAll}
        >
          {#if evicting}
            <LoaderCircle class="size-3.5 animate-spin motion-reduce:animate-none" />
          {:else}
            <LogOut class="size-3.5" />
          {/if}
          Evict all
        </button>
      {/if}
      <button
        type="button"
        class="btn btn-secondary ml-auto !px-2.5 !py-1 text-xs !text-danger-fg"
        title={resetBlocker ?? 'Permanently remove this company'}
        disabled={resetBlocker !== null}
        onclick={onreset}
      >
        <Eraser class="size-3.5" />
        Reset company
      </button>
    </div>
  </footer>
</article>
