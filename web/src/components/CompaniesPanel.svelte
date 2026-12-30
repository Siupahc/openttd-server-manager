<script lang="ts">
  import Building2 from '@lucide/svelte/icons/building-2';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { onMount, untrack } from 'svelte';
  import {
    resetCompany,
    sendChat,
    type Company,
    type Player,
    type RecordedGame,
    type ServerView,
  } from '../lib/api';
  import { formatGameDate } from '../lib/chart';
  import { companyName, companyNumber } from '../lib/companies';
  import { EconomySession } from '../lib/economy.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { rich, t, tn } from '../lib/i18n.svelte';
  import { gameBlocker, LANDSCAPES } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import BuildActivityCard from './BuildActivityCard.svelte';
  import Card from './Card.svelte';
  import CompanyCard from './CompanyCard.svelte';
  import CompanyMessageModal from './CompanyMessageModal.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import EconomyChart from './EconomyChart.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server, active }: { server: ServerView; active: boolean } = $props();

  const session = untrack(() => new EconomySession(server.id));

  let confirming = $state.raw<Company | null>(null);
  let busy = $state(false);
  /** Whether the players of the company being reset go to the spectators first. */
  let moveFirst = $state(false);
  /** The zero based ID of the company being written to. */
  let messagingId = $state<number | null>(null);
  let sending = $state(false);

  const companies = $derived(server.runtime.companies);
  const blocker = $derived(gameBlocker(server));
  /** The company being confirmed, unless it is gone or replaced. */
  const target = $derived.by(() => {
    const asked = confirming;
    if (!asked) return undefined;
    return companies.find(
      (company) => company.id === asked.id && company.managerName === asked.managerName,
    );
  });
  const targetBlocker = $derived(target ? resetBlocker(target) : t('This company no longer exists.'));
  const targetPlayers = $derived(target?.playerCount ?? 0);
  /** The company being written to, unless it is gone. */
  const messageTarget = $derived(
    messagingId === null ? undefined : companies.find((company) => company.id === messagingId),
  );

  onMount(() => session.start());

  function gameLabel(game: RecordedGame): string {
    const first = formatGameDate(game.firstDate, false);
    const last = formatGameDate(game.lastDate, false);
    const dates = first === last ? first : `${first} – ${last}`;
    const landscape = LANDSCAPES.find((option) => option.value === game.landscape)?.label ?? game.landscape;
    return `${dates}, ${t(landscape)} ${game.mapWidth}×${game.mapHeight}`;
  }

  function resetBlocker(company: Company): string | null {
    if (blocker) return blocker;
    return company.isAI ? t('AI companies cannot be reset.') : null;
  }

  function playersOf(company: Company): Player[] {
    return server.runtime.players.filter((player) => player.companyId === company.id);
  }

  async function confirm(): Promise<void> {
    if (!target || targetBlocker || busy) return;
    // Players may have come or gone since the dialog opened.
    const force = target.playerCount > 0;
    if (force && !moveFirst) return;
    const label = `${companyNumber(target.id)} ${companyName(target, target.id)}`;
    const companyId = target.id;
    busy = true;
    try {
      await resetCompany(server.id, companyId, force);
      toasts.success(t('Company reset'), label);
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.error(t('Could not reset {company}', { company: label }), errorMessage(error));
      }
    } finally {
      busy = false;
      confirming = null;
    }
  }

  async function sendMessage(message: string): Promise<void> {
    const company = messageTarget;
    if (!company || blocker || sending) return;
    const label = `${companyNumber(company.id)} ${companyName(company, company.id)}`;
    sending = true;
    try {
      await sendChat(server.id, { scope: 'company', targetId: company.id, message });
      toasts.success(t('Message sent'), label);
      messagingId = null;
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.error(t('Could not message {company}', { company: label }), errorMessage(error));
      }
    } finally {
      sending = false;
    }
  }
</script>

<div class="space-y-6">
  {#if session.error}
    <Alert title={session.history ? t('The history may be out of date') : t('Could not load the economy')}>
      {session.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
        {t('Retry')}
      </button>
    </Alert>
  {/if}

  <Card
    title={t('Economy trends')}
    description={t('Recorded monthly in game, and kept when the server restarts')}
  >
    {#snippet actions()}
      {#if session.previousGames.length > 0}
        <select
          class="input !w-auto max-w-full !py-1 text-xs"
          aria-label={t('Recorded game')}
          value={session.selected === null ? '' : String(session.selected)}
          onchange={(event) => {
            const { value } = event.currentTarget;
            void session.select(value === '' ? null : Number(value));
          }}
        >
          <option value="">{t('Current game')}</option>
          {#each session.previousGames as game (game.id)}
            <option value={String(game.id)}>{gameLabel(game)}</option>
          {/each}
        </select>
      {/if}
    {/snippet}
    {#if session.history === null}
      <p class="flex items-center justify-center gap-2 py-12 text-sm text-subtle" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          {t('Loading the history…')}
        {:else}
          {t('The history is not available.')}
        {/if}
      </p>
    {:else}
      <EconomyChart history={session.history} calendarYearMinutes={server.config.calendarYearMinutes} />
    {/if}
  </Card>

  <BuildActivityCard serverId={server.id} {active} />

  <section class="space-y-3" aria-label={t('Companies')}>
    <h3 class="text-sm title font-semibold text-fg-strong">
      {t('Companies')}
      <span class="ml-1 font-mono text-subtle tabular-nums">{companies.length}</span>
    </h3>
    {#if companies.length === 0}
      <div class="rounded-xl border border-dashed border-line px-4 py-12 text-center text-sm text-subtle">
        <Building2 class="mx-auto mb-2 size-7 text-faint" />
        {blocker ?? t('No company has been founded in this game yet.')}
      </div>
    {:else}
      <div class="grid gap-4 lg:grid-cols-2 2xl:grid-cols-3">
        {#each companies as company (company.id)}
          <CompanyCard
            serverId={server.id}
            {company}
            players={playersOf(company)}
            {blocker}
            resetBlocker={resetBlocker(company)}
            onreset={() => {
              moveFirst = false;
              confirming = company;
            }}
            onmessage={() => (messagingId = company.id)}
            wallclock={server.config.wallclock === true}
          />
        {/each}
      </div>
    {/if}
  </section>
</div>

{#if confirming}
  <ConfirmModal
    title={t('Reset company {number} “{name}”?', {
      number: companyNumber(confirming.id),
      name: companyName(confirming, confirming.id),
    })}
    confirmLabel={t('Reset company')}
    {busy}
    confirmDisabled={targetBlocker !== null || (targetPlayers > 0 && !moveFirst)}
    onconfirm={confirm}
    oncancel={() => {
      if (!busy) confirming = null;
    }}
  >
    <p>
      {#each rich(t('This <strong>permanently removes the company</strong> from the game, with its vehicles and property. It cannot be undone.')) as part, index (index)}
        {#if part.slot === 'strong'}<strong class="text-fg">{part.text}</strong>{:else}{part.text}{/if}
      {/each}
    </p>
    {#if targetPlayers > 0}
      <div class="space-y-2 rounded-lg border border-warn/30 bg-warn/10 p-3 text-warn-fg">
        <p>
          {tn(
            '{count} player is still in this company. OpenTTD only removes a company nobody is in.',
            '{count} players are still in this company. OpenTTD only removes a company nobody is in.',
            targetPlayers,
          )}
        </p>
        <label class="flex cursor-pointer items-start gap-3">
          <input type="checkbox" class="checkbox mt-0.5" disabled={busy} bind:checked={moveFirst} />
          <span>
            {tn(
              'Move the {count} online player to spectators first',
              'Move the {count} online players to spectators first',
              targetPlayers,
            )}
          </span>
        </label>
      </div>
    {/if}
    {#if !busy && targetBlocker}
      <p class="text-danger-fg" role="alert">{targetBlocker}</p>
    {/if}
  </ConfirmModal>
{/if}

{#if messageTarget}
  <CompanyMessageModal
    title={t('Message company {number} “{name}”', {
      number: companyNumber(messageTarget.id),
      name: companyName(messageTarget, messageTarget.id),
    })}
    online={messageTarget.playerCount}
    busy={sending}
    onsend={sendMessage}
    oncancel={() => {
      if (!sending) messagingId = null;
    }}
  />
{/if}
