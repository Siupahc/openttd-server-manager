<script lang="ts">
  import Users from '@lucide/svelte/icons/users';
  import { onMount, untrack } from 'svelte';
  import { banPlayer, kickPlayer, type Player, type ServerView } from '../lib/api';
  import { BansSession, checkReason } from '../lib/bans.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { rich, t } from '../lib/i18n.svelte';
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
        toasts.success(t('Player kicked'), name);
      } else {
        const { bannedIp } = await banPlayer(server.id, clientId, note);
        toasts.success(t('Player banned'), bannedIp ? `${name} · ${bannedIp}` : name);
        // Without a live connection the new list is not pushed.
        if (!ws.isConnected) void bans.load();
      }
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.error(
          action === 'kick' ? t('Could not kick {name}', { name }) : t('Could not ban {name}', { name }),
          errorMessage(error),
        );
      }
    } finally {
      busy = false;
      confirming = null;
    }
  }
</script>

<div class="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_24rem]">
  <Card
    title={t('Online players')}
    description={t('{used} of {limit} slots in use', {
      used: server.runtime.playerCount,
      limit: server.config.maxClients || '—',
    })}
  >
    {#if blocker && players.length > 0}
      <p class="border-b border-warn/20 bg-warn/10 px-4 py-2 text-xs text-warn-fg sm:px-5" role="status">
        {blocker}
      </p>
    {/if}
    {#if players.length === 0}
      <div class="px-4 py-12 text-center text-sm text-subtle">
        <Users class="mx-auto mb-2 size-6 text-faint" />
        {server.runtime.state === 'running' ? t('No players connected') : (blocker ?? t('No players connected'))}
      </div>
    {:else}
      <ul class="divide-y divide-line/70">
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
    title={action === 'kick'
      ? t('Kick “{name}”?', { name: player.name })
      : t('Ban “{name}”?', { name: player.name })}
    confirmLabel={action === 'kick' ? t('Kick player') : t('Ban player')}
    {busy}
    confirmDisabled={!target || blocker !== null || reasonError !== undefined}
    onconfirm={confirm}
    oncancel={() => {
      if (!busy) confirming = null;
    }}
  >
    {#if action === 'kick'}
      <p>{t('The player is disconnected, but may join again.')}</p>
    {:else}
      <p>
        {#each rich(t('Address {address} is banned, and everyone connected from it is disconnected.')) as part, index (index)}
          {#if part.slot === 'address'}
            <code class="font-mono break-all text-fg">{target?.hostname || player.hostname || t('unknown')}</code>
          {:else}{part.text}{/if}
        {/each}
      </p>
      <p class="rounded-lg border border-warn/30 bg-warn/10 p-3 text-warn-fg">
        {#each rich(t('The ban <strong>persists across restarts</strong> until you remove it from the ban list.')) as part, index (index)}
          {#if part.slot === 'strong'}<strong>{part.text}</strong>{:else}{part.text}{/if}
        {/each}
      </p>
    {/if}
    <div>
      <label for="{id}-reason" class="mb-1 block font-medium text-fg-soft">
        {#each rich(t('Reason <optional>(optional)</optional>')) as part, index (index)}
          {#if part.slot === 'optional'}<span class="font-normal text-subtle">{part.text}</span>{:else}{part.text}{/if}
        {/each}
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
      <p id="{id}-reason-help" class="mt-1 text-xs {reasonError ? 'text-danger-fg' : 'text-subtle'}">
        {reasonError ?? t('Shown to the player.')}
      </p>
    </div>
    {#if !busy && !target}
      <p class="text-danger-fg" role="alert">{t('This player is no longer connected.')}</p>
    {:else if !busy && blocker}
      <p class="text-danger-fg" role="alert">{blocker}</p>
    {/if}
  </ConfirmModal>
{/if}
