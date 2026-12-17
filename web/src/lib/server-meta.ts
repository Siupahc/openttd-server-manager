/** Labels and options describing OpenTTD servers. */
import type { Flavor, Landscape, ServerGameType, ServerState, ServerView, TownName } from './api';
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

/** JGRPP adds two more river densities. */
export const AMOUNT_OF_RIVERS_JGRPP: readonly Option<number>[] = [
  ...RIVER_OPTIONS,
  { value: 4, label: 'Very many' },
  { value: 5, label: 'Extremely many' },
];

export function amountOfRiversFor(flavor: Flavor): readonly Option<number>[] {
  return flavor === 'jgrpp' ? AMOUNT_OF_RIVERS_JGRPP : RIVER_OPTIONS;
}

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

/** JGRPP accepts sides of up to 2^20 tiles, as long as the map stays below 2^28 tiles. */
export const MAP_SIZES_JGRPP: readonly Option<number>[] = Array.from({ length: 15 }, (_, index) => {
  const bits = index + 6;
  return { value: bits, label: (2 ** bits).toLocaleString('en-US') };
});

export function mapSizesFor(flavor: Flavor): readonly Option<number>[] {
  return flavor === 'jgrpp' ? MAP_SIZES_JGRPP : MAP_SIZES;
}

/** JGRPP needs `mapX + mapY` to be at most this (2^28 = 256M tiles). */
export const JGRPP_MAX_MAP_TILES_BITS = 28;
/** Above this sum of log2 sides (more than 4096 × 4096 tiles), maps are heavy on RAM and save time. */
export const LARGE_MAP_WARNING_BITS = 24;

/** `64M tiles`, `256M tiles`: the size of a map of `2^bits` tiles, in units of 2^20. */
export function formatTileCount(bits: number): string {
  if (bits < 20) return `${(2 ** bits).toLocaleString('en-US')} tiles`;
  return `${(2 ** (bits - 20)).toLocaleString('en-US')}M tiles`;
}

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

/** With `stale`, the state is only the last known one and is shown without its colour. */
export function serverStateView(state: ServerState, stale = false): ServerStateView {
  const view = STATE_VIEWS[state] ?? { label: capitalize(state), tone: 'neutral', pulse: false };
  return stale ? { label: `Was ${view.label.toLowerCase()}`, tone: 'neutral', pulse: false } : view;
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
  if (width && height) parts.push(`${width.toLocaleString('en-US')}×${height.toLocaleString('en-US')}`);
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
