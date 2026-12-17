<script lang="ts">
  import type { ServerView } from '../lib/api';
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

  const verb = $derived(action === 'stop' ? 'Stop' : 'Restart');
  // Players may come and go while the dialog is open.
  const players = $derived(server.runtime.playerCount);
  /** What a restart runs when it does not resume the current game. */
  const otherGame = $derived(
    action === 'restart' && !server.loadLatestAutosave
      ? server.startupSave || 'a new random map'
      : null,
  );

  function confirm(): void {
    // Closing clears the action in the parent, so it has to start first.
    void lifecycle.run(server, action);
    onclose();
  }
</script>

<ConfirmModal
  title="{verb} “{server.name}”?"
  confirmLabel="{verb} server"
  confirmDisabled={!isActive(server.runtime.state) || lifecycle.pending(server.id) !== undefined}
  onconfirm={confirm}
  oncancel={onclose}
>
  <p>
    {#if players === 0}
      Nobody is connected any more.
    {:else}
      <strong class="text-fg">{players === 1 ? '1 player is' : `${players} players are`} connected</strong>
      and will be dropped.
    {/if}
    {#if server.runtime.adminConnected}The game is saved first.{/if}
  </p>
  {#if otherGame}
    <p class="text-warn-fg">
      The server does not resume that save: it starts <span class="break-all">{otherGame}</span>.
    </p>
  {/if}
</ConfirmModal>
