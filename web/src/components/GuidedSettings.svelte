<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Save from '@lucide/svelte/icons/save';
  import X from '@lucide/svelte/icons/x';
  import { onMount, untrack } from 'svelte';
  import type { ServerView, SettingDef } from '../lib/api';
  import { msg, t, tn } from '../lib/i18n.svelte';
  import { isActive } from '../lib/server-meta';
  import { SettingsSession, type SaveOutcome } from '../lib/settings.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import AdminAccessCard from './AdminAccessCard.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import OutdatedNotice from './OutdatedNotice.svelte';
  import PillGroup from './PillGroup.svelte';
  import ServerBehaviorCard from './ServerBehaviorCard.svelte';
  import SettingRow from './SettingRow.svelte';

  interface Props {
    /** The parent recreates this component when the server id changes. */
    server: ServerView;
    /** What the settings are searched for; "Reset filters" clears it. */
    query: string;
    /** Reports whether there are unsaved edits. */
    ondirty: (dirty: boolean) => void;
  }

  let { server, query = $bindable(), ondirty }: Props = $props();

  const ALL = 'all';

  const session = untrack(() => new SettingsSession(server.id));

  let category = $state(ALL);
  let modifiedOnly = $state(false);
  let jgrppOnly = $state(false);
  let behaviorDirty = $state(false);

  const dirtyCount = $derived(session.dirty.length);
  const onlyModified = $derived(modifiedOnly && dirtyCount > 0);
  const isJgrpp = $derived(session.data?.flavor === 'jgrpp');
  const jgrppCount = $derived((session.data?.catalog ?? []).filter((def) => def.jgrppOnly).length);
  const onlyJgrpp = $derived(jgrppOnly && isJgrpp);
  const needle = $derived(query.trim().toLowerCase());
  /** What the behavior card shows: a search hides it when it matches none, but never unsaved edits. */
  const BEHAVIOR_TERMS = [
    msg('Server behavior'),
    msg('Description'),
    msg('Public hostname or IP'),
    msg('Auto-start when the manager boots'),
    msg('Auto-restart on crash'),
    msg('Public status page'),
  ];
  const behaviorTerms = $derived(
    BEHAVIOR_TERMS.map((term) => t(term))
      .join(' ')
      .toLowerCase(),
  );
  const showBehavior = $derived(behaviorDirty || behaviorTerms.includes(needle));
  /** The same for the admin port card, which saves on its own. */
  const ADMIN_ACCESS_TERMS = [
    msg('Admin port for external tools'),
    msg('Share the admin port'),
    msg('Admin port'),
    msg('Password'),
    'openttd-metrics',
  ];
  const adminAccessTerms = $derived(
    ADMIN_ACCESS_TERMS.map((term) => t(term))
      .join(' ')
      .toLowerCase(),
  );
  const showAdminAccess = $derived(adminAccessTerms.includes(needle));
  const pending = $derived(new Set(server.runtime.pendingRestart));
  const active = $derived(isActive(server.runtime.state));

  /** Settings passing the search and the "modified" filter, in any category. */
  const matches = $derived(
    (session.data?.catalog ?? []).filter(
      (def) =>
        (!onlyModified || session.drafts.has(def.id)) &&
        (!onlyJgrpp || def.jgrppOnly === true) &&
        (!needle ||
          [def.label, def.description, def.id].some((field) => field.toLowerCase().includes(needle))),
    ),
  );

  const pills = $derived([
    { value: ALL, label: t('All'), count: matches.length },
    ...(session.data?.categories ?? []).map(({ id, label }) => ({
      value: id,
      label,
      count: matches.filter((def) => def.category === id).length,
    })),
  ]);

  const groups = $derived(
    (session.data?.categories ?? [])
      .filter(({ id }) => category === ALL || category === id)
      .map((info) => ({ info, defs: matches.filter((def) => def.category === info.id) }))
      .filter((group) => group.defs.length > 0),
  );

  const breakdown = $derived.by((): string => {
    if (!active) return t('They apply the next time the server starts.');
    const count = (mode: SettingDef['applyMode']): number =>
      session.dirty.filter((def) => def.applyMode === mode).length;
    const parts: string[] = [];
    const live = count('live');
    const restart = count('restart_required');
    const newGame = count('new_game_only');
    if (live) parts.push(t('{count} live', { count: live }));
    if (restart) parts.push(tn('{count} needs a restart', '{count} need a restart', restart));
    if (newGame) parts.push(t('{count} for new maps only', { count: newGame }));
    return parts.join(' · ');
  });

  onMount(() => session.start());

  // Every version has its own catalog.
  $effect(() => session.syncVersion(server.effectiveVersion));

  // A category of the previous version, such as "Time & Clocks", may be gone.
  $effect(() => {
    const known = session.data?.categories;
    if (known && category !== ALL && !known.some(({ id }) => id === category)) category = ALL;
  });

  $effect(() => ondirty(dirtyCount > 0 || behaviorDirty));

  function announce({ result, sent }: SaveOutcome): void {
    const applied = result.appliedLive.length;
    const waiting = sent.filter((id) => result.pendingRestart.includes(id)).length;
    if (result.liveErrors && Object.keys(result.liveErrors).length > 0) {
      toasts.warning(
        tn('Saved {count} setting', 'Saved {count} settings', sent.length),
        t('Some could not be applied live and wait for a restart.'),
      );
    } else if (applied === sent.length) {
      toasts.success(tn('Applied {count} live setting', 'Applied {count} live settings', applied));
    } else if (waiting > 0) {
      toasts.success(
        tn(
          'Saved {count} setting ({waiting} pending restart)',
          'Saved {count} settings ({waiting} pending restart)',
          sent.length,
          { waiting },
        ),
      );
    } else {
      toasts.success(tn('Saved {count} setting', 'Saved {count} settings', sent.length));
    }
  }

  async function save(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    const outcome = await session.save();
    if (outcome) announce(outcome);
  }
</script>

<div class="space-y-4">
  <div hidden={!showBehavior}>
    <ServerBehaviorCard {server} ondirty={(dirty) => (behaviorDirty = dirty)} />
  </div>
  <div hidden={!showAdminAccess}>
    <AdminAccessCard {server} />
  </div>

  {#if !session.data}
    {#if session.loadError}
      <Alert title={t('Could not load the settings')}>
        <p>{session.loadError}</p>
        <button type="button" class="btn btn-secondary mt-2" disabled={session.loading} onclick={() => session.refresh()}>
          <RefreshCw class="size-4 {session.loading ? 'animate-spin' : ''}" />
          {t('Retry')}
        </button>
      </Alert>
    {:else}
      <p class="flex items-center justify-center gap-2 py-12 text-sm text-muted" role="status">
        <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        {t('Loading settings…')}
      </p>
    {/if}
  {:else}
    {#if session.outdated}
      <OutdatedNotice title={t('Configuration updated elsewhere')} onreload={() => session.reload()} />
    {:else if session.loadError}
      <Alert tone="warn" title={t('The settings may be out of date')}>
        {session.loadError}
        <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.refresh()}>
          {t('Retry')}
        </button>
      </Alert>
    {/if}

    {#if session.liveErrors.length > 0}
      <Alert tone="warn" title={t('Saved, but not applied to the running game')}>
        <ul class="mt-1 space-y-1 text-xs">
          {#each session.liveErrors as failure (failure.id)}
            <li><strong>{failure.label}</strong> (<code class="font-mono">{failure.id}</code>): {failure.message}</li>
          {/each}
        </ul>
        <button type="button" class="mt-2 text-xs underline underline-offset-2" onclick={() => session.dismissLiveErrors()}>
          {t('Dismiss')}
        </button>
      </Alert>
    {/if}

    <div class="space-y-3">
      <div class="flex flex-wrap items-center gap-3 empty:hidden">
        {#if dirtyCount > 0}
          <label class="flex cursor-pointer items-center gap-2 text-sm text-fg-soft">
            <input type="checkbox" class="checkbox" bind:checked={modifiedOnly} />
            {t('Modified only ({count})', { count: dirtyCount })}
          </label>
        {/if}
        {#if isJgrpp}
          <label class="flex cursor-pointer items-center gap-2 text-sm text-fg-soft">
            <input type="checkbox" class="checkbox" bind:checked={jgrppOnly} />
            {t('JGRPP only ({count})', { count: jgrppCount })}
          </label>
        {/if}
      </div>
      <PillGroup label={t('Setting category')} options={pills} value={category} onselect={(next) => (category = next)} />
    </div>

    <form class="space-y-4" novalidate onsubmit={save}>
      {#each groups as group (group.info.id)}
        <Card title={group.info.label} description={group.info.description}>
          <div class="divide-y divide-line/70 overflow-hidden rounded-b-xl">
            {#each group.defs as def (def.id)}
              <SettingRow {def} {session} pendingRestart={pending.has(def.id)} />
            {/each}
          </div>
        </Card>
      {:else}
        <div class="rounded-xl border border-dashed border-line px-4 py-10 text-center text-sm text-subtle">
          <p>{t('No game setting matches these filters.')}</p>
          <button
            type="button"
            class="btn btn-secondary mt-3"
            onclick={() => {
              query = '';
              category = ALL;
              modifiedOnly = false;
              jgrppOnly = false;
            }}
          >
            <X class="size-4" />
            {t('Reset filters')}
          </button>
        </div>
      {/each}

      {#if dirtyCount > 0}
        <div class="sticky bottom-3 z-20 space-y-2 rounded-xl border border-accent/40 bg-surface/95 p-3 shadow-xl shadow-black/50 backdrop-blur sm:px-4">
          {#if session.saveError}
            <p class="max-h-24 overflow-y-auto text-xs break-words whitespace-pre-wrap text-danger-fg" role="alert">
              {t('Could not save: {error}', { error: session.saveError })}
            </p>
          {/if}
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="min-w-0" role="status">
              <p class="text-sm font-semibold text-fg-strong">{tn('{count} unsaved change', '{count} unsaved changes', dirtyCount)}</p>
              <p class="text-xs {session.invalidCount ? 'text-danger-fg' : 'text-muted'}">
                {session.invalidCount
                  ? tn('Fix {count} invalid value to save.', 'Fix {count} invalid values to save.', session.invalidCount)
                  : breakdown}
              </p>
            </div>
            <div class="flex flex-wrap gap-2">
              <button type="button" class="btn btn-secondary" disabled={session.saving} onclick={() => session.discard()}>
                {t('Discard')}
              </button>
              <button type="submit" class="btn btn-primary" disabled={session.saving || session.invalidCount > 0}>
                {#if session.saving}
                  <LoaderCircle class="size-4 animate-spin" />
                  {t('Saving…')}
                {:else}
                  <Save class="size-4" />
                  {t('Save changes')}
                {/if}
              </button>
            </div>
          </div>
        </div>
      {/if}
    </form>
  {/if}
</div>
