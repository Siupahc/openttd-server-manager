<script lang="ts">
  import { patchServerSettings, type ServerView } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatDateTime } from '../lib/format';
  import { i18n, t } from '../lib/i18n.svelte';
  import { autosaveLabel, gameTypeLabel, landscapeLabel, townNameLabel } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Card from './Card.svelte';
  import Switch from './Switch.svelte';

  let { server }: { server: ServerView } = $props();

  const AUTO_PAUSE_SETTING = 'network.min_active_clients';
  const id = $props.id();

  let saving = $state(false);

  const minActive = $derived(server.config.minActiveClients);
  const autoPause = $derived(minActive > 0);
  const autoPauseHint = $derived(
    minActive === 0
      ? t('Turn on to pause automatically when no players are active.')
      : minActive === 1
        ? t('Pauses when 0 players are active in companies.')
        : t('Pauses below {count} active players. Turning it off sets it to 0.', { count: minActive }),
  );

  /** Applies live on a running server; otherwise it is just saved. */
  async function setAutoPause(enabled: boolean): Promise<void> {
    if (saving) return;
    saving = true;
    const since = servers.mark();
    try {
      const result = await patchServerSettings(server.id, { [AUTO_PAUSE_SETTING]: enabled ? 1 : 0 });
      servers.upsert(result.server, since);
      const failure = result.liveErrors?.[AUTO_PAUSE_SETTING];
      if (failure) {
        toasts.warning(t('Auto-pause saved, but not applied yet'), failure);
      } else {
        toasts.success(enabled ? t('Auto-pause enabled') : t('Auto-pause disabled'), server.name);
      }
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not change auto-pause'), errorMessage(error));
    } finally {
      saving = false;
    }
  }

  const rows = $derived.by((): { label: string; value: string }[] => {
    const config = server.config;
    const size = (bits: number): string => (bits ? (2 ** bits).toLocaleString(i18n.tag) : '—');
    const yesNo = (value: boolean): string => (value ? t('Yes') : t('No'));
    return [
      { label: t('Visibility'), value: gameTypeLabel(config.serverGameType) },
      { label: t('Game port'), value: String(server.gamePort) },
      { label: t('Server password'), value: config.hasServerPassword ? t('Set') : t('None') },
      { label: t('RCON password'), value: config.hasRconPassword ? t('Set') : t('None') },
      { label: t('Max clients'), value: String(config.maxClients || '—') },
      { label: t('Max companies'), value: String(config.maxCompanies || '—') },
      {
        label: t('Min active clients'),
        value: config.minActiveClients ? String(config.minActiveClients) : t('0 (never pauses)'),
      },
      { label: t('Map size'), value: `${size(config.mapX)}×${size(config.mapY)}` },
      { label: t('Landscape'), value: landscapeLabel(config.landscape) },
      { label: t('Town names'), value: townNameLabel(config.townName) },
      { label: t('Starting year'), value: String(config.startingYear || '—') },
      { label: t('Autosave'), value: autosaveLabel(config.autosave) },
      { label: t('Startup save'), value: server.startupSave || t('None (new random map)') },
      { label: t('Resume latest autosave'), value: yesNo(server.loadLatestAutosave) },
      { label: t('Start with manager'), value: yesNo(server.autoStart) },
      { label: t('Restart on crash'), value: yesNo(server.autoRestart) },
      { label: t('Created'), value: formatDateTime(server.createdAt) },
    ];
  });
</script>

<Card title={t('Configuration')} description={t('Overview and quick toggles')}>
  <div class="flex items-start justify-between gap-4 border-b border-line px-4 py-3 sm:px-5">
    <div class="min-w-0 text-sm">
      <p id="{id}-auto-pause" class="font-medium text-fg">{t('Auto-pause when empty')}</p>
      <p id="{id}-auto-pause-help" class="text-xs text-subtle">{autoPauseHint}</p>
    </div>
    <Switch
      labelledby="{id}-auto-pause"
      describedby="{id}-auto-pause-help"
      checked={autoPause}
      disabled={saving}
      onchange={setAutoPause}
    />
  </div>
  <dl class="divide-y divide-line/70">
    {#each rows as row (row.label)}
      <div class="flex items-baseline justify-between gap-4 px-4 py-2 text-sm sm:px-5">
        <dt class="shrink-0 text-subtle">{row.label}</dt>
        <dd class="min-w-0 text-right break-words text-fg">{row.value}</dd>
      </div>
    {/each}
  </dl>
  <p class="border-t border-line px-4 py-3 text-xs text-subtle sm:px-5">
    {t('Change the rest in the Settings and Savegames tabs.')}
  </p>
</Card>
