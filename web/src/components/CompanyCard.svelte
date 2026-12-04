<script lang="ts">
  import Bot from '@lucide/svelte/icons/bot';
  import Eraser from '@lucide/svelte/icons/eraser';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import Users from '@lucide/svelte/icons/users';
  import type { Company } from '../lib/api';
  import { companyName, companyNumber, totalCount, VEHICLE_KINDS } from '../lib/companies';
  import { formatCurrency, formatNumber } from '../lib/format';
  import { companyColour } from '../lib/openttd-colors';
  import CompanySwatch from './CompanySwatch.svelte';

  interface Props {
    company: Company;
    /** Why the company cannot be reset right now. */
    resetBlocker: string | null;
    onreset: () => void;
  }

  let { company, resetBlocker, onreset }: Props = $props();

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
        {#if company.inauguratedYear}
          <span class="badge">Since {company.inauguratedYear}</span>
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
  </div>

  <footer class="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3">
    <p class="min-w-0 flex-1 text-xs text-subtle">{resetBlocker ?? 'This company is idle.'}</p>
    <button
      type="button"
      class="btn btn-secondary !px-2.5 !py-1 text-xs !text-danger-fg"
      title={resetBlocker ?? 'Permanently remove this company'}
      disabled={resetBlocker !== null}
      onclick={onreset}
    >
      <Eraser class="size-3.5" />
      Reset company
    </button>
  </footer>
</article>
