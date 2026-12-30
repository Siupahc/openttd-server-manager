<script lang="ts">
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import Undo2 from '@lucide/svelte/icons/undo-2';
  import type { SettingDef } from '../lib/api';
  import { utf8Length } from '../lib/format';
  import { t } from '../lib/i18n.svelte';
  import {
    APPLY_MODES,
    CALENDAR_LOCK_HINT,
    describeValue,
    ID_MINUTES_PER_YEAR,
    ID_TIMEKEEPING,
    rangeHint,
  } from '../lib/settings-meta';
  import type { SettingsSession } from '../lib/settings.svelte';
  import PasswordInput from './PasswordInput.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    def: SettingDef;
    session: SettingsSession;
    pendingRestart: boolean;
  }

  let { def, session, pendingRestart }: Props = $props();

  const id = $derived(`setting-${def.id}`);
  const dirty = $derived(session.drafts.has(def.id));
  const value = $derived(session.value(def));
  const error = $derived(session.errorFor(def));
  const mode = $derived(APPLY_MODES[def.applyMode]);
  const lockedByCalendar = $derived.by((): boolean => {
    if (def.id !== ID_MINUTES_PER_YEAR) return false;
    const tkDef = session.data?.catalog.find((d) => d.id === ID_TIMEKEEPING);
    if (!tkDef) return false;
    return session.value(tkDef) !== '1';
  });
  const disabled = $derived(session.saving || lockedByCalendar);
  const secretSet = $derived(def.type === 'password' && session.secretSet(def.id));
  const clearing = $derived(dirty && def.type === 'password' && value === '');
  const text = $derived(typeof value === 'string' ? value : '');

  const hint = $derived.by((): string => {
    if (lockedByCalendar) {
      return t(CALENDAR_LOCK_HINT);
    }
    const parts: string[] = [];
    if (def.type === 'int') {
      const range = rangeHint(def);
      if (range) parts.push(range);
      if (def.step !== undefined && def.step > 1) parts.push(t('steps of {step}', { step: describeValue(def, def.step) }));
    }
    if (def.maxBytes && (def.type === 'string' || def.type === 'password')) {
      parts.push(t('{used} / {limit} bytes', { used: utf8Length(text), limit: def.maxBytes }));
    }
    if (def.type !== 'password') parts.push(t('Default: {value}', { value: describeValue(def, def.default) }));
    return parts.join(' · ');
  });
</script>

<div
  class="grid gap-x-6 gap-y-2 border-l-2 px-4 py-3 sm:px-5 md:grid-cols-[minmax(0,1fr)_minmax(0,18rem)] {dirty
    ? 'border-l-accent-hi bg-accent/5'
    : 'border-l-transparent'}"
>
  <div class="min-w-0 space-y-1">
    <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
      <label id="{id}-label" for={id} class="text-sm font-medium text-fg-strong">{def.label}</label>
      <span class="badge {mode.classes}" title={t(mode.description)}>{t(mode.label)}</span>
      {#if def.jgrppOnly}
        <span class="badge !tone-special" title={t("This setting only exists in JGR's Patch Pack")}>JGRPP</span>
      {/if}
      {#if pendingRestart}
        <span class="badge !rounded-pill !border-warn/50 !bg-warn/20 !text-warn-fg">
          {t('Pending restart')}
        </span>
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
          {disabled}
          onchange={(checked) => session.set(def, checked)}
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
          aria-describedby="{id}-help"
          {disabled}
          bind:value={
            () => (typeof value === 'number' ? value : null),
            (next: number | null) => session.set(def, next)
          }
        />
        {#if def.unit}
          <span class="shrink-0 text-xs text-subtle">{def.unitLabel ?? def.unit}</span>
        {/if}
      {:else if def.type === 'enum'}
        <select
          {id}
          class="input"
          aria-invalid={error !== undefined}
          aria-describedby="{id}-help"
          {disabled}
          bind:value={() => text, (next: string) => session.set(def, next)}
        >
          {#each def.options ?? [] as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      {:else if def.type === 'string'}
        <input
          {id}
          type="text"
          class="input"
          autocomplete="off"
          spellcheck="false"
          aria-invalid={error !== undefined}
          aria-describedby="{id}-help"
          {disabled}
          bind:value={() => text, (next: string) => session.set(def, next)}
        />
      {:else}
        <div class="min-w-0 flex-1">
          <PasswordInput
            {id}
            autocomplete="new-password"
            placeholder={clearing ? t('Will be cleared') : t('Leave blank to keep current')}
            invalid={error !== undefined}
            {disabled}
            bind:value={
              () => text,
              // Emptying the field again means "keep the current password".
              (next: string) => (next ? session.set(def, next) : session.reset(def.id))
            }
          />
        </div>
      {/if}

      {#if dirty && def.type !== 'password'}
        <button
          type="button"
          class="shrink-0 rounded p-1 text-subtle hover:text-fg-strong disabled:opacity-50"
          aria-label={t('Undo the change to {name}', { name: def.label })}
          title={t('Undo this change')}
          {disabled}
          onclick={() => session.reset(def.id)}
        >
          <RotateCcw class="size-4" />
        </button>
      {/if}
    </div>

    {#if def.type === 'password'}
      <div class="flex flex-wrap items-center gap-2 md:justify-end">
        {#if clearing}
          <span class="badge !tone-danger">{t('Will be cleared')}</span>
        {:else}
          <span
            class="badge {secretSet
              ? '!tone-ok'
              : ''}"
          >
            {secretSet ? t('Set') : t('Not set')}
          </span>
        {/if}
        {#if dirty}
          <button
            type="button"
            class="btn btn-secondary !px-2 !py-0.5 text-xs"
            {disabled}
            onclick={() => session.reset(def.id)}
          >
            <Undo2 class="size-3.5" />
            {t('Undo')}
          </button>
        {/if}
        {#if secretSet && !clearing}
          <button
            type="button"
            class="btn btn-secondary !px-2 !py-0.5 text-xs !text-danger-fg"
            aria-label={t('Clear {name}', { name: def.label })}
            {disabled}
            onclick={() => session.clearSecret(def)}
          >
            <Trash2 class="size-3.5" />
            {t('Clear')}
          </button>
        {/if}
      </div>
    {/if}

    <p
      id="{id}-help"
      class="text-xs md:text-right {error ? 'text-danger-fg' : 'text-subtle'}"
      role={error ? 'alert' : undefined}
    >
      {error ?? hint}
    </p>
  </div>
</div>
