<script lang="ts">
  import Users from '@lucide/svelte/icons/users';
  import type { ServerView } from '../lib/api';
  import { companyLabel } from '../lib/server-meta';
  import Card from './Card.svelte';

  let { server }: { server: ServerView } = $props();

  const players = $derived(server.runtime.players);
</script>

<Card
  title="Connected players"
  description="{server.runtime.playerCount} of {server.config.maxClients || '—'} slots in use"
>
  {#if players.length === 0}
    <div class="px-4 py-8 text-center text-sm text-zinc-500">
      <Users class="mx-auto mb-2 size-6 text-zinc-700" />
      No players connected
    </div>
  {:else}
    <ul class="max-h-80 divide-y divide-zinc-800/70 overflow-y-auto">
      {#each players as player (player.clientId)}
        <li class="flex items-center justify-between gap-3 px-4 py-2.5 sm:px-5">
          <div class="min-w-0">
            <p class="truncate text-sm font-medium text-zinc-100" title={player.name}>{player.name}</p>
            <p class="font-mono text-xs text-zinc-500">
              ID {player.clientId}{player.joinDate ? ` · joined ${player.joinDate}` : ''}
            </p>
          </div>
          <span
            class="badge {player.companyId < 254
              ? '!border-emerald-500/30 !bg-emerald-500/10 !text-emerald-300'
              : ''}"
          >
            {companyLabel(player.companyId)}
          </span>
        </li>
      {/each}
    </ul>
  {/if}
</Card>
