<script lang="ts">
  import Users from '@lucide/svelte/icons/users';
  import { onMount, untrack } from 'svelte';
  import { banPlayer, kickPlayer, type Player, type ServerView } from '../lib/api';
  import { BansSession, checkReason } from '../lib/bans.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { gameBlocker } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import { ws } from '../lib/ws.svelte';
  import BanlistCard from './BanlistCard.svelte';
  import Card from './Card.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import PlayerRow from './PlayerRow.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  type Action = 'kick' | 'ban';

  const id = $props.id();
  const bans = untrack(() => new BansSession(server.id));

  let confirming = $state.raw<{ action: Action; player: Player } | null>(null);
  let reason = $state('');
  let busy = $state(false);

  const players = $derived(server.runtime.players);
  const blocker = $derived(gameBlocker(server));
  const reasonError = $derived(checkReason(reason));
  /** The player being confirmed, as currently connected. */
  const target = $derived.by(() => {
    if (!confirming) return undefined;
    const { clientId, name } = confirming.player;
    return players.find((player) => player.clientId === clientId && player.name === name);
  });

  onMount(() => bans.start());

  function ask(action: Action, player: Player): void {
    reason = '';
    confirming = { action, player };
  }

  async function confirm(): Promise<void> {
    if (!confirming || busy || !target || blocker || reasonError) return;
    const { action } = confirming;
    const { clientId, name } = target;
    const note = reason.trim() || undefined;
    busy = true;
    try {
      if (action === 'kick') {
        await kickPlayer(server.id, clientId, note);
        toasts.success('Player kicked', name);
      } else {
        const { bannedIp } = await banPlayer(server.id, clientId, note);
        toasts.success('Player banned', bannedIp ? `${name} · ${bannedIp}` : name);
        // Without a live connection the new list is not pushed.
        if (!ws.isConnected) void bans.load();
      }
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not ${action} ${name}`, errorMessage(error));
    } finally {
      busy = false;
      confirming = null;
    }
  }
</script>

<div class="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_24rem]">
  <Card
    title="Online players"
    description="{server.runtime.playerCount} of {server.config.maxClients || '—'} slots in use"
  >
    {#if blocker && players.length > 0}
      <p class="border-b border-amber-500/20 bg-amber-500/10 px-4 py-2 text-xs text-amber-200 sm:px-5" role="status">
        {blocker}
      </p>
    {/if}
    {#if players.length === 0}
      <div class="px-4 py-12 text-center text-sm text-zinc-500">
        <Users class="mx-auto mb-2 size-6 text-zinc-700" />
        {server.runtime.state === 'running' ? 'No players connected' : (blocker ?? 'No players connected')}
      </div>
    {:else}
      <ul class="divide-y divide-zinc-800/70">
        {#each players as player (player.clientId)}
          <PlayerRow
            {server}
            {player}
            {blocker}
            onkick={() => ask('kick', player)}
            onban={() => ask('ban', player)}
          />
        {/each}
      </ul>
    {/if}
  </Card>

  <BanlistCard {server} session={bans} />
</div>

{#if confirming}
  {@const { action, player } = confirming}
  <ConfirmModal
    title={action === 'kick' ? `Kick “${player.name}”?` : `Ban “${player.name}”?`}
    confirmLabel={action === 'kick' ? 'Kick player' : 'Ban player'}
    {busy}
    confirmDisabled={!target || blocker !== null || reasonError !== undefined}
    onconfirm={confirm}
    oncancel={() => {
      if (!busy) confirming = null;
    }}
  >
    {#if action === 'kick'}
      <p>The player is disconnected, but may join again.</p>
    {:else}
      <p>
        Address
        <code class="font-mono break-all text-zinc-200">{target?.hostname || player.hostname || 'unknown'}</code>
        is banned, and everyone connected from it is disconnected.
      </p>
      <p class="rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-amber-200">
        The ban <strong>persists across restarts</strong> until you remove it from the ban list.
      </p>
    {/if}
    <div>
      <label for="{id}-reason" class="mb-1 block font-medium text-zinc-300">
        Reason <span class="font-normal text-zinc-500">(optional)</span>
      </label>
      <input
        id="{id}-reason"
        type="text"
        class="input"
        autocomplete="off"
        aria-invalid={reasonError !== undefined}
        aria-describedby="{id}-reason-help"
        disabled={busy}
        bind:value={reason}
        onkeydown={(event) => {
          if (event.key !== 'Enter' || event.isComposing) return;
          event.preventDefault();
          void confirm();
        }}
      />
      <p id="{id}-reason-help" class="mt-1 text-xs {reasonError ? 'text-rose-300' : 'text-zinc-500'}">
        {reasonError ?? 'Shown to the player.'}
      </p>
    </div>
    {#if !busy && !target}
      <p class="text-rose-300" role="alert">This player is no longer connected.</p>
    {:else if !busy && blocker}
      <p class="text-rose-300" role="alert">{blocker}</p>
    {/if}
  </ConfirmModal>
{/if}
