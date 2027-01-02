<script lang="ts">
  import SquareTerminal from '@lucide/svelte/icons/square-terminal';
  import type { ServerView } from '../lib/api';
  import { capitalize } from '../lib/format';
  import { t } from '../lib/i18n.svelte';
  import { link, serverHref } from '../lib/router.svelte';
  import { gameTypeLabel, mapLabel, serverStateView } from '../lib/server-meta';
  import { servers as store } from '../lib/servers.svelte';
  import { serverVersionLabel } from '../lib/versions.svelte';
  import CapacityCells from './CapacityCells.svelte';
  import DeleteServerButton from './DeleteServerButton.svelte';
  import LifecycleControls from './LifecycleControls.svelte';
  import PortBadge from './PortBadge.svelte';
  import PausedBadge from './PausedBadge.svelte';
  import ServerStatePill from './ServerStatePill.svelte';
  import StatusLamp from './StatusLamp.svelte';

  /**
   * The dashboard's list view: one row per server. Long names give way first;
   * if that is not enough the columns scroll under the actions, which stay put.
   */
  let { servers }: { servers: readonly ServerView[] } = $props();
</script>

<div class="relative surface overflow-x-auto">
  <table class="w-full border-collapse text-sm">
    <thead>
      <tr class="border-b border-line bg-(--row) text-left text-subtle [--row:color-mix(in_oklab,var(--color-canvas)_40%,var(--color-surface))]">
        <th class="w-10 px-3 py-2.5"><span class="sr-only">{t('Signal')}</span></th>
        <th class="label px-3 py-2.5">{t('Server')}</th>
        <th class="label px-3 py-2.5">{t('Port')}</th>
        <th class="label px-3 py-2.5">{t('Map')}</th>
        <th class="label px-3 py-2.5">{t('Players')}</th>
        <th class="label px-3 py-2.5">{t('Game date')}</th>
        <th class="label px-3 py-2.5">{t('Status')}</th>
        <th class="sticky right-0 bg-(--row) px-3 py-2.5"><span class="sr-only">{t('Actions')}</span></th>
      </tr>
    </thead>
    <tbody class="divide-y divide-line">
      {#each servers as server (server.id)}
        {@const view = serverStateView(server.runtime.state, store.stale)}
        {@const href = serverHref(server.id)}
        <tr
          class="bg-(--row) align-middle {server.runtime.lastError
            ? 'shadow-[inset_3px_0_0_var(--color-danger)] [--row:color-mix(in_oklab,var(--color-danger)_5%,var(--color-surface))]'
            : '[--row:var(--color-surface)] hover:[--row:color-mix(in_oklab,var(--color-raised)_40%,var(--color-surface))]'}"
        >
          <td class="px-3 py-3 text-center">
            <StatusLamp tone={view.tone} pulse={view.pulse && view.tone !== 'ok'} />
          </td>
          <td class="w-full max-w-0 min-w-40 px-3 py-3">
            <a
              {href}
              use:link
              class="block truncate font-semibold text-fg-strong hover:text-accent-fg signal:text-[0.9375rem] pixel:font-display pixel:text-base"
              title={server.name}
            >
              {server.name}
            </a>
            <p class="truncate text-xs text-subtle" title={server.description || undefined}>
              {capitalize(gameTypeLabel(server.config.serverGameType))}{server.config.hasServerPassword
                ? ` · ${t('Password')}`
                : ''}{server.description ? ` · ${server.description}` : ''}
            </p>
            {#if server.runtime.lastError}
              <p class="mt-1 line-clamp-2 font-mono text-xs break-all text-danger-fg" title={server.runtime.lastError}>
                {server.runtime.lastError}
              </p>
            {/if}
          </td>
          <td class="px-3 py-3"><PortBadge port={server.gamePort} /></td>
          <td class="px-3 py-3 font-mono text-xs whitespace-nowrap text-fg-soft">{mapLabel(server)}</td>
          <td class="px-3 py-3 font-mono text-xs whitespace-nowrap text-fg tabular-nums">
            {server.runtime.playerCount} / {server.config.maxClients || '—'}
            <CapacityCells used={server.runtime.playerCount} total={server.config.maxClients} />
          </td>
          <td class="px-3 py-3 font-mono text-xs whitespace-nowrap text-fg-soft tabular-nums">
            {server.runtime.gameDate || '—'}
          </td>
          <td class="px-3 py-3">
            <div class="flex flex-wrap items-center gap-1.5">
              <ServerStatePill state={server.runtime.state} />
              <PausedBadge runtime={server.runtime} />
              {#if server.flavor === 'jgrpp'}
                <span class="badge !tone-special" title="{serverVersionLabel(server)} (JGR's Patch Pack)">JGRPP</span>
              {/if}
            </div>
          </td>
          <td class="sticky right-0 bg-(--row) px-3 py-3">
            <div class="flex items-center justify-end gap-1.5">
              <LifecycleControls {server} compact />
              <a {href} use:link class="btn btn-secondary !px-2" title={t('Open console')} aria-label={t('Open {name}', { name: server.name })}>
                <SquareTerminal class="size-4" />
              </a>
              <DeleteServerButton {server} compact />
            </div>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
</div>
