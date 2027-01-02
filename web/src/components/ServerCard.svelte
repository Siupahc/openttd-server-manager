<script lang="ts">
  import Building2 from '@lucide/svelte/icons/building-2';
  import Lock from '@lucide/svelte/icons/lock';
  import SquareTerminal from '@lucide/svelte/icons/square-terminal';
  import type { ServerView } from '../lib/api';
  import { t, tn } from '../lib/i18n.svelte';
  import { link, serverHref } from '../lib/router.svelte';
  import { gameTypeLabel, isActive, mapLabel } from '../lib/server-meta';
  import { theme } from '../lib/theme.svelte';
  import { serverVersionLabel } from '../lib/versions.svelte';
  import CapacityCells from './CapacityCells.svelte';
  import DeleteServerButton from './DeleteServerButton.svelte';
  import LifecycleControls from './LifecycleControls.svelte';
  import PausedBadge from './PausedBadge.svelte';
  import PortBadge from './PortBadge.svelte';
  import ServerStatePill from './ServerStatePill.svelte';

  let { server }: { server: ServerView } = $props();

  const href = $derived(serverHref(server.id));
  const companyCount = $derived(isActive(server.runtime.state) ? server.runtime.companies.length : 0);
  const landscape = $derived(server.runtime.landscape || server.config.landscape || 'temperate');
</script>

<article class="surface flex min-w-0 flex-col overflow-hidden">
  {#if theme.current === 'pixel'}
    <div class="terrain" data-landscape={landscape} aria-hidden="true">
      <span class="terrain-rails"></span>
      {#if server.runtime.state === 'running'}
        <span class="terrain-train"><i></i><i></i><i></i><i></i></span>
      {/if}
    </div>
  {/if}
  <div class="flex-1 space-y-3 p-4">
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <h3 class="truncate text-base font-semibold text-fg-strong signal:text-[1.0625rem] pixel:font-display pixel:text-lg">
          <a {href} use:link class="hover:text-accent-fg" title={server.name}>{server.name}</a>
        </h3>
        {#if server.description}
          <p class="line-clamp-2 text-sm break-words text-subtle">{server.description}</p>
        {/if}
      </div>
      <ServerStatePill state={server.runtime.state} />
    </div>

    <div class="flex flex-wrap items-center gap-1.5">
      <PortBadge port={server.gamePort} />
      <PausedBadge runtime={server.runtime} />
      {#if server.flavor === 'jgrpp'}
        <span class="badge !tone-special" title="{serverVersionLabel(server)} (JGR's Patch Pack)">JGRPP</span>
      {/if}
      {#if server.config.hasServerPassword}
        <span class="badge" title={t('A password is required to join')}>
          <Lock class="size-3" />
          {t('Password')}
        </span>
      {/if}
      <span class="badge" title={t('Server visibility')}>{gameTypeLabel(server.config.serverGameType)}</span>
      {#if companyCount > 0}
        <span class="badge">
          <Building2 class="size-3" />
          {tn('{count} company', '{count} companies', companyCount)}
        </span>
      {/if}
    </div>

    <dl class="grid grid-cols-[auto_auto_minmax(0,1fr)] gap-x-4 gap-y-0.5 text-sm">
      <dt class="label order-1 text-subtle">{t('Players')}</dt>
      <dt class="label order-2 text-subtle">{t('Game date')}</dt>
      <dt class="label order-3 text-subtle">{t('Map')}</dt>
      <dd class="order-4 font-mono text-fg tabular-nums">
        {server.runtime.playerCount} / {server.config.maxClients || '—'}
        <CapacityCells used={server.runtime.playerCount} total={server.config.maxClients} />
      </dd>
      <dd class="order-5 font-mono whitespace-nowrap text-fg tabular-nums">
        {server.runtime.gameDate || '—'}
      </dd>
      <dd class="order-6 truncate text-fg" title={mapLabel(server)}>{mapLabel(server)}</dd>
    </dl>

    {#if server.runtime.lastError}
      <p
        class="hazard tone-danger line-clamp-2 rounded-lg border px-3 py-2 font-mono text-xs break-all"
        title={server.runtime.lastError}
      >
        {server.runtime.lastError}
      </p>
    {/if}
  </div>

  <div class="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3 pixel:border-t-2 pixel:border-black">
    <LifecycleControls {server} />
    <a {href} use:link class="btn btn-secondary ml-auto">
      <SquareTerminal class="size-4" />
      {t('Console')}
    </a>
    <DeleteServerButton {server} compact />
  </div>
</article>
