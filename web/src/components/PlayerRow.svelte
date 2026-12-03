<script lang="ts">
  import ArrowRightLeft from '@lucide/svelte/icons/arrow-right-left';
  import Ban from '@lucide/svelte/icons/ban';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import UserX from '@lucide/svelte/icons/user-x';
  import { movePlayer, type Player, type ServerView } from '../lib/api';
  import { affiliation, companyName, companyNumber, SPECTATOR_ID } from '../lib/companies';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { toasts } from '../lib/toasts.svelte';
  import CompanyTag from './CompanyTag.svelte';

  interface Props {
    server: ServerView;
    player: Player;
    /** Why the player cannot be acted upon right now. */
    blocker: string | null;
    onkick: () => void;
    onban: () => void;
  }

  let { server, player, blocker, onkick, onban }: Props = $props();

  let choice = $state('');
  let moving = $state(false);

  const companies = $derived(server.runtime.companies);
  const destinations = $derived.by((): { value: string; label: string; disabled: boolean }[] => {
    const options = companies
      .filter((company) => company.id !== player.companyId)
      .map((company) => ({
        value: String(company.id),
        label: `${companyNumber(company.id)} ${companyName(company, company.id)}${company.isAI ? ' (AI)' : ''}`,
        // OpenTTD refuses to move players into a company run by an AI.
        disabled: company.isAI,
      }));
    if (player.companyId !== SPECTATOR_ID) {
      options.unshift({ value: String(SPECTATOR_ID), label: 'Spectators', disabled: false });
    }
    return options;
  });
  /** A destination that vanished in the meantime is no longer selected. */
  const selected = $derived(
    destinations.some((option) => option.value === choice && !option.disabled) ? choice : '',
  );

  async function move(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (!selected || moving || blocker) return;
    const target = Number(selected);
    const label = target === SPECTATOR_ID ? 'the spectators' : affiliation(target, companies).label;
    const { name, clientId } = player;
    moving = true;
    try {
      await movePlayer(server.id, clientId, target);
      toasts.success('Player moved', `${name} → ${label}`);
      choice = '';
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not move ${name}`, errorMessage(error));
    } finally {
      moving = false;
    }
  }
</script>

<li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
  <div class="min-w-0 flex-1 basis-56 space-y-1">
    <div class="flex flex-wrap items-center gap-2">
      <span class="min-w-0 text-sm font-medium break-all text-zinc-100">{player.name}</span>
      <CompanyTag companyId={player.companyId} {companies} />
    </div>
    <p class="font-mono text-xs break-all text-zinc-500">
      #{player.clientId} · {player.hostname || 'address unknown'}{player.joinDate
        ? ` · joined ${player.joinDate}`
        : ''}
    </p>
  </div>

  <div class="flex flex-wrap items-center gap-1.5">
    <form class="flex items-center gap-1.5" onsubmit={move}>
      <select
        class="input !w-40 !py-1 text-xs"
        aria-label="Move {player.name} to"
        title={blocker ?? undefined}
        disabled={blocker !== null || moving || destinations.length === 0}
        value={selected}
        onchange={(event) => (choice = event.currentTarget.value)}
      >
        <option value="" disabled>Move to…</option>
        {#each destinations as option (option.value)}
          <option value={option.value} disabled={option.disabled}>{option.label}</option>
        {/each}
      </select>
      <button
        type="submit"
        class="btn btn-secondary !px-2.5 !py-1 text-xs"
        title={blocker ?? 'Move the player to the chosen destination'}
        disabled={blocker !== null || moving || !selected}
      >
        {#if moving}
          <LoaderCircle class="size-3.5 animate-spin" />
        {:else}
          <ArrowRightLeft class="size-3.5" />
        {/if}
        Move
      </button>
    </form>
    <button
      type="button"
      class="btn btn-secondary !px-2.5 !py-1 text-xs !text-amber-300"
      title={blocker ?? 'Disconnect this player'}
      disabled={blocker !== null}
      onclick={onkick}
    >
      <UserX class="size-3.5" />
      Kick
    </button>
    <button
      type="button"
      class="btn btn-secondary !px-2.5 !py-1 text-xs !text-rose-300"
      title={blocker ?? "Ban this player's address"}
      disabled={blocker !== null}
      onclick={onban}
    >
      <Ban class="size-3.5" />
      Ban
    </button>
  </div>
</li>
