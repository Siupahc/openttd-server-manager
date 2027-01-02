<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { putBackupSchedule, type BackupSchedule, type BackupScheduleRequest } from '../lib/api';
  import { now } from '../lib/clock';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatDateTime, formatDuration, formatRelative } from '../lib/format';
  import { msg, rich, t } from '../lib/i18n.svelte';
  import { router } from '../lib/router.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import PillGroup from './PillGroup.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    schedule: BackupSchedule;
    onsaved: (schedule: BackupSchedule) => void;
  }

  let { schedule, onsaved }: Props = $props();

  const id = $props.id();

  const MIN_INTERVAL = 15;
  const MAX_INTERVAL = 43_200;
  const MIN_KEEP = 1;
  const MAX_KEEP = 100;
  const PRESETS = [
    { value: '60', label: msg('1h') },
    { value: '360', label: msg('6h') },
    { value: '720', label: msg('12h') },
    { value: '1440', label: msg('24h') },
    { value: '10080', label: msg('Weekly') },
    { value: 'custom', label: msg('Custom') },
  ];
  const presets = $derived(PRESETS.map((option) => ({ ...option, label: t(option.label) })));

  /** Number inputs yield `null` while empty. */
  interface Draft {
    enabled: boolean;
    intervalMinutes: number | null;
    keepCount: number | null;
    includeAutosaves: boolean;
  }

  /** Unsaved edits; without any, the form follows the saved schedule. */
  let edits = $state.raw<Draft | null>(null);
  $effect(() => router.guard(() => edits !== null));
  let custom = $state(false);
  let busy = $state(false);

  const form = $derived<Draft>(
    edits ?? {
      enabled: schedule.enabled,
      intervalMinutes: schedule.intervalMinutes,
      keepCount: schedule.keepCount,
      includeAutosaves: schedule.includeAutosaves,
    },
  );
  const preset = $derived(
    !custom && PRESETS.some((option) => option.value === String(form.intervalMinutes))
      ? String(form.intervalMinutes)
      : 'custom',
  );

  function outside(value: number | null, min: number, max: number): boolean {
    return value === null || !Number.isInteger(value) || value < min || value > max;
  }

  const intervalError = $derived(
    outside(form.intervalMinutes, MIN_INTERVAL, MAX_INTERVAL)
      ? t('Enter whole minutes from {min} to {max}.', { min: MIN_INTERVAL, max: MAX_INTERVAL })
      : undefined,
  );
  const keepError = $derived(
    outside(form.keepCount, MIN_KEEP, MAX_KEEP)
      ? t('Enter a number from {min} to {max}.', { min: MIN_KEEP, max: MAX_KEEP })
      : undefined,
  );

  function edit(change: Partial<Draft>): void {
    const next = { ...form, ...change };
    const unchanged =
      next.enabled === schedule.enabled &&
      next.intervalMinutes === schedule.intervalMinutes &&
      next.keepCount === schedule.keepCount &&
      next.includeAutosaves === schedule.includeAutosaves;
    edits = unchanged ? null : next;
  }

  function selectPreset(value: string): void {
    custom = value === 'custom';
    if (!custom) edit({ intervalMinutes: Number(value) });
  }

  function numberOf(input: HTMLInputElement): number | null {
    return Number.isNaN(input.valueAsNumber) ? null : input.valueAsNumber;
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy || !edits || intervalError || keepError) return;
    const { enabled, intervalMinutes, keepCount, includeAutosaves } = edits;
    if (intervalMinutes === null || keepCount === null) return;
    const request: BackupScheduleRequest = { enabled, intervalMinutes, keepCount, includeAutosaves };
    busy = true;
    try {
      onsaved(await putBackupSchedule(schedule.serverId, request));
      edits = null;
      custom = false;
      toasts.success(t('Backup schedule saved'));
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not save the schedule'), errorMessage(error));
    } finally {
      busy = false;
    }
  }
</script>

<Card title={t('Schedule')} description={t('Automatic backups')}>
  <form class="space-y-4 p-4 sm:p-5" novalidate onsubmit={submit}>
    <div class="flex items-center justify-between gap-4">
      <p id="{id}-enabled" class="text-sm font-medium text-fg">{t('Enabled')}</p>
      <Switch labelledby="{id}-enabled" checked={form.enabled} disabled={busy} onchange={(enabled) => edit({ enabled })} />
    </div>

    <div class="space-y-2">
      <p class="text-sm font-medium text-fg-soft">{t('Interval')}</p>
      <PillGroup label={t('Backup interval')} options={presets} value={preset} onselect={selectPreset} />
      {#if preset === 'custom'}
        <div class="flex items-center gap-2">
          <label for="{id}-interval" class="sr-only">{t('Interval in minutes')}</label>
          <input
            id="{id}-interval"
            type="number"
            class="input !w-32 font-mono"
            min={MIN_INTERVAL}
            max={MAX_INTERVAL}
            step="1"
            disabled={busy}
            aria-invalid={intervalError !== undefined}
            aria-describedby="{id}-interval-help"
            value={form.intervalMinutes}
            oninput={(event) => edit({ intervalMinutes: numberOf(event.currentTarget) })}
          />
          <span class="text-sm text-muted">{t('minutes')}</span>
        </div>
      {/if}
      <p id="{id}-interval-help" class="text-xs {intervalError ? 'text-danger-fg' : 'text-subtle'}">
        {intervalError ?? t('Every {interval}', { interval: formatDuration((form.intervalMinutes ?? 0) * 60) })}
      </p>
    </div>

    <div>
      <label for="{id}-keep" class="mb-1 block text-sm font-medium text-fg-soft">{t('Backups to keep')}</label>
      <input
        id="{id}-keep"
        type="number"
        class="input !w-32 font-mono"
        min={MIN_KEEP}
        max={MAX_KEEP}
        step="1"
        disabled={busy}
        aria-invalid={keepError !== undefined}
        aria-describedby="{id}-keep-help"
        value={form.keepCount}
        oninput={(event) => edit({ keepCount: numberOf(event.currentTarget) })}
      />
      <p id="{id}-keep-help" class="mt-1 text-xs {keepError ? 'text-danger-fg' : 'text-subtle'}">
        {keepError ?? t('Older archives are removed.')}
      </p>
    </div>

    <label class="flex cursor-pointer items-center gap-2 text-sm text-fg-soft">
      <input
        type="checkbox"
        class="checkbox"
        disabled={busy}
        checked={form.includeAutosaves}
        onchange={(event) => edit({ includeAutosaves: event.currentTarget.checked })}
      />
      {t('Include autosaves')}
    </label>

    <p class="text-xs text-subtle">
      {#if schedule.lastRunAt}
        {#each rich(t('Last run: {time} ({ago})')) as part, index (index)}
          {#if part.slot === 'time'}<time datetime={schedule.lastRunAt} class="text-fg-soft">{formatDateTime(schedule.lastRunAt)}</time>
          {:else if part.slot === 'ago'}{formatRelative(schedule.lastRunAt, now())}
          {:else}{part.text}{/if}
        {/each}
      {:else}
        {t('Last run: never')}
      {/if}
    </p>

    {#if schedule.lastError}
      <Alert title={t('The last scheduled backup failed')}>
        <p class="font-mono text-xs break-all whitespace-pre-wrap">{schedule.lastError}</p>
      </Alert>
    {/if}

    <div class="flex flex-wrap justify-end gap-2">
      {#if edits}
        <button
          type="button"
          class="btn btn-secondary"
          disabled={busy}
          onclick={() => {
            edits = null;
            custom = false;
          }}
        >
          {t('Discard')}
        </button>
      {/if}
      <button type="submit" class="btn btn-primary" disabled={busy || !edits || intervalError !== undefined || keepError !== undefined}>
        {#if busy}
          <LoaderCircle class="size-4 animate-spin" />
        {/if}
        {t('Save Schedule')}
      </button>
    </div>
  </form>
</Card>
