<script lang="ts">
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import Undo2 from '@lucide/svelte/icons/undo-2';
  import type { SettingDef } from '../lib/api';
  import { utf8Length } from '../lib/format';
  import { APPLY_MODES, describeValue } from '../lib/settings-meta';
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
  const disabled = $derived(session.saving);
  const secretSet = $derived(def.type === 'password' && session.secretSet(def.id));
  const clearing = $derived(dirty && def.type === 'password' && value === '');
  const text = $derived(typeof value === 'string' ? value : '');

  const hint = $derived.by((): string => {
    const parts: string[] = [];
    if (def.type === 'int') {
      if (def.min !== undefined && def.max !== undefined) {
        parts.push(`Range ${describeValue(def, def.min)} – ${describeValue(def, def.max)}`);
      }
      if (def.step !== undefined && def.step > 1) parts.push(`steps of ${describeValue(def, def.step)}`);
    }
    if (def.maxBytes && (def.type === 'string' || def.type === 'password')) {
      parts.push(`${utf8Length(text)} / ${def.maxBytes} bytes`);
    }
    if (def.type !== 'password') parts.push(`Default: ${describeValue(def, def.default)}`);
    return parts.join(' · ');
  });
</script>

<div
  class="grid gap-x-6 gap-y-2 border-l-2 px-4 py-3 sm:px-5 md:grid-cols-[minmax(0,1fr)_minmax(0,18rem)] {dirty
    ? 'border-l-emerald-400 bg-emerald-500/5'
    : 'border-l-transparent'}"
>
  <div class="min-w-0 space-y-1">
    <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
      <label id="{id}-label" for={id} class="text-sm font-medium text-zinc-100">{def.label}</label>
      <span class="badge {mode.classes}" title={mode.description}>{mode.label}</span>
      {#if pendingRestart}
        <span class="badge !rounded-full !border-amber-400/50 !bg-amber-500/20 !text-amber-200">
          Pending restart
        </span>
      {/if}
      {#if dirty}
        <span class="inline-flex items-center gap-1 text-xs text-emerald-300">
          <span class="size-1.5 rounded-full bg-emerald-400"></span>
          Modified
        </span>
      {/if}
    </div>
    <p class="font-mono text-xs break-all text-zinc-600">{def.id}</p>
    <p id="{id}-description" class="text-xs text-zinc-400">{def.description}</p>
  </div>

  <div class="min-w-0 space-y-1">
    <div class="flex items-center gap-2 md:justify-end">
      {#if def.type === 'bool'}
        <span class="text-xs text-zinc-500" aria-hidden="true">{value ? 'On' : 'Off'}</span>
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
          min={def.min}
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
          <span class="shrink-0 text-xs text-zinc-500">{def.unit}</span>
        {/if}
      {:else if def.type === 'enum'}
        <select
          {id}
          class="input"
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
            placeholder={clearing ? 'Will be cleared' : 'Leave blank to keep current'}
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
          class="shrink-0 rounded p-1 text-zinc-500 hover:text-zinc-100 disabled:opacity-50"
          aria-label="Undo the change to {def.label}"
          title="Undo this change"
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
          <span class="badge !border-rose-500/30 !bg-rose-500/10 !text-rose-300">Will be cleared</span>
        {:else}
          <span
            class="badge {secretSet
              ? '!border-emerald-500/30 !bg-emerald-500/10 !text-emerald-300'
              : ''}"
          >
            {secretSet ? 'Set' : 'Not set'}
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
            Undo
          </button>
        {/if}
        {#if secretSet && !clearing}
          <button
            type="button"
            class="btn btn-secondary !px-2 !py-0.5 text-xs !text-rose-300"
            aria-label="Clear {def.label}"
            {disabled}
            onclick={() => session.clearSecret(def)}
          >
            <Trash2 class="size-3.5" />
            Clear
          </button>
        {/if}
      </div>
    {/if}

    <p
      id="{id}-help"
      class="text-xs md:text-right {error ? 'text-rose-300' : 'text-zinc-500'}"
      role={error ? 'alert' : undefined}
    >
      {error ?? hint}
    </p>
  </div>
</div>
