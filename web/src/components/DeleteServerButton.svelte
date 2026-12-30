<script lang="ts">
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import type { ServerView } from '../lib/api';
  import { rich, t } from '../lib/i18n.svelte';
  import { lifecycle } from '../lib/lifecycle.svelte';
  import { isActive } from '../lib/server-meta';
  import ConfirmModal from './ConfirmModal.svelte';

  interface Props {
    server: ServerView;
    /** Shows the icon alone, for table rows and cards. */
    compact?: boolean;
    /** Called with the server id once the server is gone. */
    ondeleted?: (id: string) => void;
  }

  let { server, compact = false, ondeleted }: Props = $props();

  const active = $derived(isActive(server.runtime.state));
  const pending = $derived(lifecycle.pending(server.id));

  let confirming = $state(false);
  let force = $state(false);

  function ask(): void {
    force = false;
    confirming = true;
  }

  async function confirm(): Promise<void> {
    // Read everything first: the row or card holding this button usually
    // unmounts as soon as the server is removed from the list.
    const target = server.id;
    const done = ondeleted;
    const deleted = await lifecycle.delete(server, active && force);
    confirming = false;
    if (deleted) done?.(target);
  }
</script>

<button
  type="button"
  class="btn btn-secondary !text-danger-fg enabled:hover:!border-danger/50 {compact ? '!px-2' : ''}"
  disabled={pending !== undefined}
  title={compact ? t('Delete {name}', { name: server.name }) : undefined}
  aria-label={compact ? t('Delete {name}', { name: server.name }) : undefined}
  onclick={ask}
>
  <Trash2 class="size-4" />
  {#if !compact}{t('Delete')}{/if}
</button>

{#if confirming}
  <ConfirmModal
    title={t('Delete “{name}”?', { name: server.name })}
    confirmLabel={active ? t('Force stop and delete') : t('Delete server')}
    busy={pending === 'delete'}
    confirmDisabled={(active && !force) || (pending !== undefined && pending !== 'delete')}
    onconfirm={confirm}
    oncancel={() => (confirming = false)}
  >
    <p>
      {#each rich(t('This permanently deletes the server, including its <data>configuration and savegames</data>. It cannot be undone.')) as part, index (index)}
        {#if part.slot === 'data'}<strong class="text-fg">{part.text}</strong>
        {:else}{part.text}{/if}
      {/each}
    </p>
    {#if active}
      <label class="flex cursor-pointer items-start gap-3 rounded-lg border border-danger/30 bg-danger/10 p-3 text-danger-fg">
        <input type="checkbox" class="checkbox mt-0.5" disabled={pending === 'delete'} bind:checked={force} />
        <span>{t('The server is active. Force stop it and delete it; connected players are dropped.')}</span>
      </label>
    {/if}
  </ConfirmModal>
{/if}
