/** Labels and options describing OpenTTD servers. */
import type { Landscape, ServerGameType, ServerState, ServerView, TownName } from './api';
import { capitalize } from './format';
import type { StatusView } from './status';

export interface Option<T> {
  value: T;
  label: string;
}

export const GAME_TYPES: readonly Option<ServerGameType>[] = [
  { value: 'local', label: 'Local (LAN or direct IP only)' },
  { value: 'invite-only', label: 'Invite only (join with an invite code)' },
  { value: 'public', label: 'Public (listed in the server browser)' },
];

export const LANDSCAPES: readonly Option<Landscape>[] = [
  { value: 'temperate', label: 'Temperate' },
  { value: 'arctic', label: 'Arctic' },
  { value: 'tropic', label: 'Tropic' },
  { value: 'toyland', label: 'Toyland' },
];

export const TOWN_NAMES: readonly Option<TownName>[] = [
  { value: 'english', label: 'English (Original)' },
  { value: 'french', label: 'French' },
  { value: 'german', label: 'German' },
  { value: 'american', label: 'English (Additional)' },
  { value: 'latin', label: 'Latin-American' },
  { value: 'silly', label: 'Silly' },
  { value: 'swedish', label: 'Swedish' },
  { value: 'dutch', label: 'Dutch' },
  { value: 'finnish', label: 'Finnish' },
  { value: 'polish', label: 'Polish' },
  { value: 'slovak', label: 'Slovak' },
  { value: 'norwegian', label: 'Norwegian' },
  { value: 'hungarian', label: 'Hungarian' },
  { value: 'austrian', label: 'Austrian' },
  { value: 'romanian', label: 'Romanian' },
  { value: 'czech', label: 'Czech' },
  { value: 'swiss', label: 'Swiss' },
  { value: 'danish', label: 'Danish' },
  { value: 'turkish', label: 'Turkish' },
  { value: 'italian', label: 'Italian' },
  { value: 'catalan', label: 'Catalan' },
];

export function townNameLabel(townName: string): string {
  const match = TOWN_NAMES.find((option) => option.value === townName);
  return match ? match.label : townName ? capitalize(townName) : '—';
}

export const TERRAIN_TYPES: readonly Option<number>[] = [
  { value: 0, label: 'Very flat' },
  { value: 1, label: 'Flat' },
  { value: 2, label: 'Hilly' },
  { value: 3, label: 'Mountainous' },
  { value: 4, label: 'Alpinist' },
  { value: 5, label: 'Custom height' },
];

export const VARIETY_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: 'None' },
  { value: 1, label: 'Very low' },
  { value: 2, label: 'Low' },
  { value: 3, label: 'Medium' },
  { value: 4, label: 'High' },
  { value: 5, label: 'Very high' },
];

export const SMOOTHNESS_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: 'Very smooth' },
  { value: 1, label: 'Smooth' },
  { value: 2, label: 'Rough' },
  { value: 3, label: 'Very rough' },
];

export const RIVER_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: 'None' },
  { value: 1, label: 'Few' },
  { value: 2, label: 'Medium' },
  { value: 3, label: 'Many' },
];

export const TOWN_COUNT_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: 'Very low' },
  { value: 1, label: 'Low' },
  { value: 2, label: 'Normal' },
  { value: 3, label: 'High' },
  { value: 4, label: 'Custom' },
];

export const INDUSTRY_DENSITY_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: 'Funding only' },
  { value: 1, label: 'Minimal' },
  { value: 2, label: 'Very low' },
  { value: 3, label: 'Low' },
  { value: 4, label: 'Normal' },
  { value: 5, label: 'High' },
  { value: 6, label: 'Custom' },
];

export const SEA_LEVEL_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: 'Very low' },
  { value: 1, label: 'Low' },
  { value: 2, label: 'Medium' },
  { value: 3, label: 'High' },
  { value: 4, label: 'Custom' },
];

/** OpenTTD water_borders value that randomises each map edge at generation. */
export const WATER_BORDER_RANDOM = 16;

/** Bit flags in game_creation.water_borders, ordered for the 2×2 edge grid. */
export const WATER_BORDER_EDGES: readonly { bit: number; label: string }[] = [
  { bit: 8, label: 'North-West' },
  { bit: 1, label: 'North-East' },
  { bit: 4, label: 'South-West' },
  { bit: 2, label: 'South-East' },
];

/** Short form for badges and summaries. */
export function gameTypeLabel(type: string): string {
  return type || 'unknown';
}

/** Map side lengths, keyed by their log2 as OpenTTD stores them. */
export const MAP_SIZES: readonly Option<number>[] = [6, 7, 8, 9, 10, 11, 12].map((bits) => ({
  value: bits,
  label: String(2 ** bits),
}));

/** The preset names, which OpenTTD 15 converts to real-time intervals. */
export const AUTOSAVE_OPTIONS: readonly Option<string>[] = [
  { value: 'monthly', label: 'Monthly (every 10 minutes)' },
  { value: 'quarterly', label: 'Quarterly (every 30 minutes)' },
  { value: 'half year', label: 'Half year (every 60 minutes)' },
  { value: 'yearly', label: 'Yearly (every 120 minutes)' },
  { value: 'off', label: 'Off' },
];

export function autosaveLabel(autosave: string): string {
  const preset = AUTOSAVE_OPTIONS.find((option) => option.value === autosave);
  if (preset) return preset.label;
  return /^\d+$/.test(autosave) ? `Every ${autosave} minutes` : autosave || '—';
}

export interface ServerStateView extends StatusView {
  pulse: boolean;
}

const STATE_VIEWS: Record<ServerState, ServerStateView> = {
  running: { label: 'Running', tone: 'ok', pulse: true },
  starting: { label: 'Starting', tone: 'info', pulse: true },
  stopping: { label: 'Stopping', tone: 'warn', pulse: false },
  stopped: { label: 'Stopped', tone: 'neutral', pulse: false },
  crashed: { label: 'Crashed', tone: 'danger', pulse: false },
};

export function serverStateView(state: ServerState): ServerStateView {
  return STATE_VIEWS[state] ?? { label: capitalize(state), tone: 'neutral', pulse: false };
}

/** Whether the server has a live process. */
export function isActive(state: ServerState): boolean {
  return state === 'starting' || state === 'running' || state === 'stopping';
}

/** Why commands cannot be sent to the running game, or `null` if they can. */
export function gameBlocker(server: ServerView): string | null {
  const { state, adminConnected } = server.runtime;
  if (state === 'starting') return 'The server is starting…';
  if (state === 'stopping') return 'The server is stopping…';
  if (state !== 'running') return 'The server is not running.';
  return adminConnected ? null : 'Waiting for the Admin Port connection…';
}

/** `512×512 · Temperate`, preferring what the running game reports. */
export function mapLabel(server: ServerView): string {
  const { config, runtime } = server;
  const width = runtime.mapWidth || (config.mapX ? 2 ** config.mapX : 0);
  const height = runtime.mapHeight || (config.mapY ? 2 ** config.mapY : 0);
  const landscape = runtime.landscape || config.landscape;
  const parts: string[] = [];
  if (width && height) parts.push(`${width}×${height}`);
  if (landscape) parts.push(capitalize(landscape));
  return parts.join(' · ') || '—';
}

/** What the next start of a server runs. */
export function startupLabel(server: ServerView): string {
  const { startupSave, loadLatestAutosave } = server;
  if (!loadLatestAutosave) return startupSave || 'New random map';
  return `Latest autosave (falls back to ${startupSave || 'new map'})`;
}

export function companyLabel(companyId: number): string {
  if (companyId === 255) return 'Spectator';
  if (companyId === 254) return 'Joining';
  return companyId >= 0 && companyId <= 14 ? `Company #${companyId + 1}` : 'Unknown';
}
