<script lang="ts">
  import type { ServerView } from '../lib/api';
  import { rich, t, tn } from '../lib/i18n.svelte';
  import { lifecycle } from '../lib/lifecycle.svelte';
  import { isActive } from '../lib/server-meta';
  import ConfirmModal from './ConfirmModal.svelte';

  interface Props {
    server: ServerView;
    action: 'stop' | 'restart';
    onclose: () => void;
  }

  /** Asks before an action that disconnects the players of a server. */
  let { server, action, onclose }: Props = $props();

  // Players may come and go while the dialog is open.
  const players = $derived(server.runtime.playerCount);
  /** Whether a restart runs something else than the current game. */
  const otherGame = $derived(action === 'restart' && !server.loadLatestAutosave);

  function confirm(): void {
    // Closing clears the action in the parent, so it has to start first.
    void lifecycle.run(server, action);
    onclose();
  }
</script>

<ConfirmModal
  title={action === 'stop'
    ? t('Stop “{name}”?', { name: server.name })
    : t('Restart “{name}”?', { name: server.name })}
  confirmLabel={action === 'stop' ? t('Stop server') : t('Restart server')}
  confirmDisabled={!isActive(server.runtime.state) || lifecycle.pending(server.id) !== undefined}
  onconfirm={confirm}
  oncancel={onclose}
>
  <p>
    {#if players === 0}
      {t('Nobody is connected any more.')}
    {:else}
      {#each rich(tn('<count>{count} player is connected</count> and will be dropped.', '<count>{count} players are connected</count> and will be dropped.', players)) as part, index (index)}
        {#if part.slot === 'count'}<strong class="text-fg">{part.text}</strong>{:else}{part.text}{/if}
      {/each}
    {/if}
    {#if server.runtime.adminConnected}{t('The game is saved first.')}{/if}
  </p>
  {#if otherGame}
    <p class="text-warn-fg">
      {#if server.startupSave}
        {#each rich(t('The server does not resume that save: it starts {save}.')) as part, index (index)}
          {#if part.slot === 'save'}<span class="break-all">{server.startupSave}</span>{:else}{part.text}{/if}
        {/each}
      {:else}
        {t('The server does not resume that save: it starts a new random map.')}
      {/if}
    </p>
  {/if}
</ConfirmModal>
