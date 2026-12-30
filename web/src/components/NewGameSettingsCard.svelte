<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import Search from '@lucide/svelte/icons/search';
  import X from '@lucide/svelte/icons/x';
  import { tick } from 'svelte';
  import type { SvelteMap } from 'svelte/reactivity';
  import type { Flavor, SettingCategory, SettingDef } from '../lib/api';
  import { t, tn } from '../lib/i18n.svelte';
  import {
    CALENDAR_LOCK_HINT,
    describeValue,
    ID_MINUTES_PER_YEAR,
    ID_TIMEKEEPING,
    rangeHint,
    validateSetting,
    type DraftValue,
    type ValidationContext,
  } from '../lib/settings-meta';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import PillGroup from './PillGroup.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    categories: readonly SettingCategory[];
    defs: readonly SettingDef[];
    drafts: SvelteMap<string, DraftValue>;
    loading: boolean;
    loadError: string | null;
    disabled: boolean;
    /** The build whose rules are listed. */
    flavor?: Flavor;
    onretry: () => void;
  }

  let { categories, defs, drafts, loading, loadError, disabled, flavor = 'vanilla', onretry }: Props = $props();

  const ALL = 'all';

  /** Folded by default: most servers keep these rules as they are. */
  let open = $state(false);
  let query = $state('');
  let category = $state(ALL);
  let modifiedOnly = $state(false);
  let jgrppOnly = $state(false);

  /** Unfolds the rules and clears filters so `settingId` is visible, then scrolls to and focuses it. */
  export async function reveal(settingId: string): Promise<void> {
    open = true;
    query = '';
    category = ALL;
    modifiedOnly = false;
    jgrppOnly = false;
    await tick();
    const element = document.getElementById(`newgame-${settingId}`);
    element?.scrollIntoView({ block: 'center' });
    element?.focus();
  }

  const timekeepingIsWallclock = $derived.by((): boolean => {
    const draft = drafts.get(ID_TIMEKEEPING);
    if (draft !== undefined) return draft === '1';
    const def = defs.find((d) => d.id === ID_TIMEKEEPING);
    return def?.default === '1';
  });

  const context = $derived<ValidationContext>({
    flavor,
    lookup: (id) => {
      const draft = drafts.get(id);
      return draft !== undefined ? draft : defs.find((def) => def.id === id)?.default;
    },
  });

  const dirtyCount = $derived(drafts.size);
  const invalidDefs = $derived(
    defs.filter((def) => {
      const draft = drafts.get(def.id);
      return draft !== undefined && validateSetting(def, draft, context) !== undefined;
    }),
  );
  const onlyModified = $derived(modifiedOnly && dirtyCount > 0);
  const jgrppCount = $derived(defs.filter((def) => def.jgrppOnly).length);
  const onlyJgrpp = $derived(jgrppOnly && flavor === 'jgrpp');
  const needle = $derived(query.trim().toLowerCase());

  const matches = $derived(
    defs.filter(
      (def) =>
        (!onlyModified || drafts.has(def.id)) &&
        (!onlyJgrpp || def.jgrppOnly === true) &&
        (!needle ||
          [def.label, def.description, def.id].some((field) => field.toLowerCase().includes(needle))),
    ),
  );

  const relevantCategories = $derived(
    categories.filter((cat) => defs.some((def) => def.category === cat.id)),
  );

  // The build may change, taking the selected category with it.
  $effect(() => {
    if (category !== ALL && !relevantCategories.some(({ id }) => id === category)) category = ALL;
  });

  const pills = $derived([
    { value: ALL, label: t('All'), count: matches.length },
    ...relevantCategories.map(({ id, label }) => ({
      value: id,
      label,
      count: matches.filter((def) => def.category === id).length,
    })),
  ]);

  const groups = $derived(
    relevantCategories
      .filter(({ id }) => category === ALL || category === id)
      .map((info) => ({ info, defs: matches.filter((def) => def.category === info.id) }))
      .filter((group) => group.defs.length > 0),
  );

  function isLockedByCalendar(def: SettingDef): boolean {
    return def.id === ID_MINUTES_PER_YEAR && !timekeepingIsWallclock;
  }

  function valueOf(def: SettingDef): DraftValue {
    if (isLockedByCalendar(def)) return def.default;
    const draft = drafts.get(def.id);
    return draft === undefined ? def.default : draft;
  }

  function setValue(def: SettingDef, next: DraftValue): void {
    if (next === def.default) drafts.delete(def.id);
    else drafts.set(def.id, next);
    if (def.id === ID_TIMEKEEPING && next !== '1') {
      drafts.delete(ID_MINUTES_PER_YEAR);
    }
  }

  function errorOf(def: SettingDef): string | undefined {
    if (isLockedByCalendar(def)) return undefined;
    const draft = drafts.get(def.id);
    return draft === undefined ? undefined : validateSetting(def, draft, context);
  }

  function hintOf(def: SettingDef): string {
    if (isLockedByCalendar(def)) {
      return t(CALENDAR_LOCK_HINT);
    }
    const parts: string[] = [];
    if (def.type === 'int') {
      const range = rangeHint(def);
      if (range) parts.push(range);
      if (def.step !== undefined && def.step > 1) parts.push(t('steps of {value}', { value: describeValue(def, def.step) }));
    }
    parts.push(t('Default: {value}', { value: describeValue(def, def.default) }));
    return parts.join(' · ');
  }
</script>

<Card
  title={t('Locked game rules')}
  description={t(
    'Settings that cannot be changed once the map has started. Leave at default or customize before creating the server.',
  )}
>
  {#if loading && defs.length === 0}
    <p class="flex items-center justify-center gap-2 py-10 text-sm text-muted" role="status">
      <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
      {t('Loading game rules…')}
    </p>
  {:else if loadError && defs.length === 0}
    <div class="p-4 sm:p-5">
      <Alert tone="warn" title={t('Could not load locked game rules')}>
        <p>{loadError}</p>
        <button type="button" class="btn btn-secondary mt-2" {disabled} onclick={onretry}>
          <RefreshCw class="size-4" />
          {t('Retry')}
        </button>
      </Alert>
    </div>
  {:else}
    <details bind:open>
      <summary class="px-4 py-3 text-sm font-medium text-fg-soft hover:text-fg-strong sm:px-5">
        {dirtyCount === 0
          ? tn('{count} rule, at its default', '{count} rules, all at their default', defs.length)
          : tn('{count} rule, {changed} changed', '{count} rules, {changed} changed', defs.length, {
              changed: dirtyCount,
            })}
      </summary>
      <div class="space-y-3 border-y border-line p-4 sm:p-5">
        <div class="flex flex-wrap items-center gap-3">
          <label class="relative min-w-0 flex-1 basis-56">
            <span class="sr-only">{t('Search locked game rules')}</span>
            <Search class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-subtle" />
            <input type="search" class="input !pl-9" placeholder={t('Search locked rules…')} bind:value={query} />
          </label>
          {#if flavor === 'jgrpp'}
            <label class="flex cursor-pointer items-center gap-2 text-sm text-fg-soft">
              <input type="checkbox" class="checkbox" bind:checked={jgrppOnly} />
              {t('JGRPP only ({count})', { count: jgrppCount })}
            </label>
          {/if}
          {#if dirtyCount > 0}
            <label class="flex cursor-pointer items-center gap-2 text-sm text-fg-soft">
              <input type="checkbox" class="checkbox" bind:checked={modifiedOnly} />
              {t('Modified ({count})', { count: dirtyCount })}
            </label>
            <button
              type="button"
              class="btn btn-secondary !px-2.5 !py-1 text-xs"
              {disabled}
              onclick={() => drafts.clear()}
            >
              <RotateCcw class="size-3.5" />
              {t('Reset all')}
            </button>
          {/if}
        </div>
        <PillGroup label={t('Locked rule category')} options={pills} value={category} onselect={(next) => (category = next)} />
        {#if invalidDefs.length > 0}
          <p class="text-xs text-danger-fg" aria-live="polite">
            {tn('{count} invalid value: {names}.', '{count} invalid values: {names}.', invalidDefs.length, {
              names: invalidDefs.map((def) => def.label).join(', '),
            })}
          </p>
        {/if}
      </div>

      {#if groups.length === 0}
        <div class="px-4 py-10 text-center text-sm text-subtle">
          <p>{t('No locked rule matches these filters.')}</p>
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
      {:else}
        <div class="divide-y divide-line">
          {#each groups as group (group.info.id)}
            <div>
              <div class="bg-raised/60 px-4 py-2 sm:px-5">
                <h3 class="text-xs font-semibold tracking-wide text-muted uppercase">{group.info.label}</h3>
              </div>
              <div class="divide-y divide-line/70">
                {#each group.defs as def (def.id)}
                  {@const id = `newgame-${def.id}`}
                  {@const rowDisabled = disabled || isLockedByCalendar(def)}
                  {@const dirty = !isLockedByCalendar(def) && drafts.has(def.id)}
                  {@const value = valueOf(def)}
                  {@const error = errorOf(def)}
                  {@const text = typeof value === 'string' ? value : ''}
                  <div
                    class="grid gap-x-6 gap-y-2 border-l-2 px-4 py-3 sm:px-5 md:grid-cols-[minmax(0,1fr)_minmax(0,16rem)] {dirty
                      ? 'border-l-accent-hi bg-accent/5'
                      : 'border-l-transparent'}"
                  >
                    <div class="min-w-0 space-y-1">
                      <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <label id="{id}-label" for={id} class="text-sm font-medium text-fg-strong">{def.label}</label>
                        {#if def.jgrppOnly}
                          <span class="badge !tone-special" title={t("This setting only exists in JGR's Patch Pack")}>JGRPP</span>
                        {/if}
                        {#if dirty}
                          <span class="inline-flex items-center gap-1 text-xs text-accent-fg">
                            <span class="size-1.5 rounded-pill bg-accent-hi"></span>
                            {t('Modified')}
                          </span>
                        {/if}
                      </div>
                      <p class="font-mono text-xs break-all text-subtle">{def.id}</p>
                      <p id="{id}-description" class="text-xs text-muted">{def.description}</p>
                    </div>

                    <div class="min-w-0 space-y-1">
                      <div class="flex items-center gap-2 md:justify-end">
                        {#if def.type === 'bool'}
                          <span class="text-xs text-subtle" aria-hidden="true">{value ? t('On') : t('Off')}</span>
                          <Switch
                            {id}
                            labelledby="{id}-label"
                            describedby="{id}-description"
                            checked={value === true}
                            disabled={rowDisabled}
                            onchange={(checked) => setValue(def, checked)}
                          />
                        {:else if def.type === 'int'}
                          <input
                            {id}
                            type="number"
                            class="input font-mono"
                            min={def.allowZero ? 0 : def.min}
                            max={def.max}
                            step={def.step ?? 1}
                            aria-invalid={error !== undefined}
                            aria-describedby="{id}-description {id}-help"
                            disabled={rowDisabled}
                            bind:value={
                              () => (typeof value === 'number' ? value : null),
                              (next: number | null) => setValue(def, next)
                            }
                          />
                          {#if def.unit}
                            <span class="shrink-0 text-xs text-subtle">{def.unitLabel ?? def.unit}</span>
                          {/if}
                        {:else if def.type === 'enum'}
                          <select
                            {id}
                            class="input"
                            aria-describedby="{id}-description {id}-help"
                            disabled={rowDisabled}
                            bind:value={() => text, (next: string) => setValue(def, next)}
                          >
                            {#each def.options ?? [] as option (option.value)}
                              <option value={option.value}>{option.label}</option>
                            {/each}
                          </select>
                        {:else}
                          <input
                            {id}
                            type="text"
                            class="input"
                            autocomplete="off"
                            spellcheck="false"
                            aria-invalid={error !== undefined}
                            aria-describedby="{id}-description {id}-help"
                            disabled={rowDisabled}
                            bind:value={() => text, (next: string) => setValue(def, next)}
                          />
                        {/if}

                        {#if dirty}
                          <button
                            type="button"
                            class="shrink-0 rounded p-1 text-subtle hover:text-fg-strong disabled:opacity-50"
                            aria-label={t('Reset {name} to default', { name: def.label })}
                            title={t('Reset to default')}
                            disabled={rowDisabled}
                            onclick={() => drafts.delete(def.id)}
                          >
                            <RotateCcw class="size-4" />
                          </button>
                        {/if}
                      </div>

                      <p
                        id="{id}-help"
                        class="text-xs md:text-right {error ? 'text-danger-fg' : 'text-subtle'}"
                      >
                        {error ?? hintOf(def)}
                      </p>
                    </div>
                  </div>
                {/each}
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </details>
  {/if}
</Card>
