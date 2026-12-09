<script lang="ts">
  import { patchServerSettings, type ServerView } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { capitalize, formatDateTime } from '../lib/format';
  import { autosaveLabel, gameTypeLabel, townNameLabel } from '../lib/server-meta';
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
      ? 'Turn on to pause automatically when no players are active.'
      : minActive === 1
        ? 'Pauses when 0 players are active in companies.'
        : `Pauses below ${minActive} active players. Turning it off sets it to 0.`,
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
        toasts.warning('Auto-pause saved, but not applied yet', failure);
      } else {
        toasts.success(enabled ? 'Auto-pause enabled' : 'Auto-pause disabled', server.name);
      }
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error('Could not change auto-pause', errorMessage(error));
    } finally {
      saving = false;
    }
  }

  const rows = $derived.by((): { label: string; value: string }[] => {
    const config = server.config;
    const size = (bits: number): string => (bits ? (2 ** bits).toLocaleString('en-US') : '—');
    const yesNo = (value: boolean): string => (value ? 'Yes' : 'No');
    return [
      { label: 'Visibility', value: gameTypeLabel(config.serverGameType) },
      { label: 'Game port', value: String(server.gamePort) },
      { label: 'Server password', value: config.hasServerPassword ? 'Set' : 'None' },
      { label: 'RCON password', value: config.hasRconPassword ? 'Set' : 'None' },
      { label: 'Max clients', value: String(config.maxClients || '—') },
      { label: 'Max companies', value: String(config.maxCompanies || '—') },
      {
        label: 'Min active clients',
        value: config.minActiveClients ? String(config.minActiveClients) : '0 (never pauses)',
      },
      { label: 'Map size', value: `${size(config.mapX)}×${size(config.mapY)}` },
      { label: 'Landscape', value: config.landscape ? capitalize(config.landscape) : '—' },
      { label: 'Town names', value: townNameLabel(config.townName) },
      { label: 'Starting year', value: String(config.startingYear || '—') },
      { label: 'Autosave', value: autosaveLabel(config.autosave) },
      { label: 'Startup save', value: server.startupSave || 'None (new random map)' },
      { label: 'Resume latest autosave', value: yesNo(server.loadLatestAutosave) },
      { label: 'Start with manager', value: yesNo(server.autoStart) },
      { label: 'Restart on crash', value: yesNo(server.autoRestart) },
      { label: 'Created', value: formatDateTime(server.createdAt) },
    ];
  });
</script>

<Card title="Configuration" description="Overview and quick toggles">
  <div class="flex items-start justify-between gap-4 border-b border-line px-4 py-3 sm:px-5">
    <div class="min-w-0 text-sm">
      <p id="{id}-auto-pause" class="font-medium text-fg">Auto-pause when empty</p>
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
    Change the rest in the Settings and Savegames tabs.
  </p>
</Card>
