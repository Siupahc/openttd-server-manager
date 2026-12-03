<script lang="ts">
  import Building2 from '@lucide/svelte/icons/building-2';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { onMount, untrack } from 'svelte';
  import { resetCompany, type Company, type ServerView } from '../lib/api';
  import { companyName, companyNumber } from '../lib/companies';
  import { EconomySession } from '../lib/economy.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { gameBlocker } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import CompanyCard from './CompanyCard.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import EconomyChart from './EconomyChart.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  const session = untrack(() => new EconomySession(server.id));

  let confirming = $state.raw<Company | null>(null);
  let busy = $state(false);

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
  const targetBlocker = $derived(target ? resetBlocker(target) : 'This company no longer exists.');

  onMount(() => session.start());

  function resetBlocker(company: Company): string | null {
    if (blocker) return blocker;
    if (company.isAI) return 'AI companies cannot be reset.';
    return company.playerCount > 0 ? 'Move its players out before resetting it.' : null;
  }

  async function confirm(): Promise<void> {
    if (!target || targetBlocker || busy) return;
    const label = `${companyNumber(target.id)} ${companyName(target, target.id)}`;
    const companyId = target.id;
    busy = true;
    try {
      await resetCompany(server.id, companyId);
      toasts.success('Company reset', label);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not reset ${label}`, errorMessage(error));
    } finally {
      busy = false;
      confirming = null;
    }
  }
</script>

<div class="space-y-6">
  {#if session.error}
    <Alert title={session.history ? 'The history may be out of date' : 'Could not load the economy'}>
      {session.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
        Retry
      </button>
    </Alert>
  {/if}

  <Card title="Economy trends" description="Recorded in game time since the current game began">
    {#if session.history === null}
      <p class="flex items-center justify-center gap-2 py-12 text-sm text-zinc-500" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          Loading the history…
        {:else}
          The history is not available.
        {/if}
      </p>
    {:else}
      <EconomyChart history={session.history} />
    {/if}
  </Card>

  <section class="space-y-3" aria-label="Companies">
    <h3 class="text-sm font-semibold text-zinc-100">
      Companies
      <span class="ml-1 font-mono text-zinc-500 tabular-nums">{companies.length}</span>
    </h3>
    {#if companies.length === 0}
      <div class="rounded-xl border border-dashed border-zinc-800 px-4 py-12 text-center text-sm text-zinc-500">
        <Building2 class="mx-auto mb-2 size-7 text-zinc-700" />
        {blocker ?? 'No company has been founded in this game yet.'}
      </div>
    {:else}
      <div class="grid gap-4 lg:grid-cols-2 2xl:grid-cols-3">
        {#each companies as company (company.id)}
          <CompanyCard {company} resetBlocker={resetBlocker(company)} onreset={() => (confirming = company)} />
        {/each}
      </div>
    {/if}
  </section>
</div>

{#if confirming}
  <ConfirmModal
    title="Reset company {companyNumber(confirming.id)} “{companyName(confirming, confirming.id)}”?"
    confirmLabel="Reset company"
    {busy}
    confirmDisabled={targetBlocker !== null}
    onconfirm={confirm}
    oncancel={() => {
      if (!busy) confirming = null;
    }}
  >
    <p>
      This <strong class="text-zinc-200">permanently removes the idle company</strong> from the game,
      with its vehicles and property. It cannot be undone.
    </p>
    {#if !busy && targetBlocker}
      <p class="text-rose-300" role="alert">{targetBlocker}</p>
    {/if}
  </ConfirmModal>
{/if}
