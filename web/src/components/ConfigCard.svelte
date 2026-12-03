<script lang="ts">
  import type { ServerView } from '../lib/api';
  import { capitalize, formatDateTime } from '../lib/format';
  import { autosaveLabel, gameTypeLabel, townNameLabel } from '../lib/server-meta';
  import Card from './Card.svelte';

  let { server }: { server: ServerView } = $props();

  const rows = $derived.by((): { label: string; value: string }[] => {
    const config = server.config;
    const size = (bits: number): string => (bits ? String(2 ** bits) : '—');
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

<Card title="Configuration" description="Read-only overview">
  <dl class="divide-y divide-zinc-800/70">
    {#each rows as row (row.label)}
      <div class="flex items-baseline justify-between gap-4 px-4 py-2 text-sm sm:px-5">
        <dt class="shrink-0 text-zinc-500">{row.label}</dt>
        <dd class="min-w-0 text-right break-words text-zinc-200">{row.value}</dd>
      </div>
    {/each}
  </dl>
  <p class="border-t border-zinc-800 px-4 py-3 text-xs text-zinc-500 sm:px-5">
    Change these in the Settings and Savegames tabs.
  </p>
</Card>
