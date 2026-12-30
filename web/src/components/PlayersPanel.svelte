<script lang="ts">
  import Shield from '@lucide/svelte/icons/shield';
  import Users from '@lucide/svelte/icons/users';
  import type { ServerView } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { router } from '../lib/router.svelte';
  import Card from './Card.svelte';
  import CompanyTag from './CompanyTag.svelte';

  let { server }: { server: ServerView } = $props();

  const players = $derived(server.runtime.players);
</script>

<Card
  title={t('Connected players')}
  description={t('{used} of {limit} slots in use', {
    used: server.runtime.playerCount,
    limit: server.config.maxClients || '—',
  })}
>
  {#snippet actions()}
    <button
      type="button"
      class="btn btn-secondary !px-2.5 !py-1 text-xs"
      title={t('Open the Players tab to move, kick or ban players')}
      onclick={() => router.setQuery('tab', 'players')}
    >
      <Shield class="size-3.5" />
      {t('Manage')}
    </button>
  {/snippet}

  {#if players.length === 0}
    <div class="px-4 py-8 text-center text-sm text-subtle">
      <Users class="mx-auto mb-2 size-6 text-faint" />
      {t('No players connected')}
    </div>
  {:else}
    <ul class="max-h-80 divide-y divide-line/70 overflow-y-auto">
      {#each players as player (player.clientId)}
        <li class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-2.5 sm:px-5">
          <div class="min-w-0">
            <p class="truncate text-sm font-medium text-fg-strong" title={player.name}>{player.name}</p>
            <p class="font-mono text-xs text-subtle">
              {t('ID {id}', { id: player.clientId })}{player.joinDate
                ? ` · ${t('joined {date}', { date: player.joinDate })}`
                : ''}
            </p>
          </div>
          <CompanyTag companyId={player.companyId} companies={server.runtime.companies} />
        </li>
      {/each}
    </ul>
  {/if}
</Card>
