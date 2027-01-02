/** Labels and options describing OpenTTD servers. */
import type { Flavor, Landscape, ServerGameType, ServerState, ServerView, TownName } from './api';
import { capitalize } from './format';
import { i18n, msg, t, tn } from './i18n.svelte';
import type { StatusView } from './status';

export interface Option<T> {
  value: T;
  /** English, marked for translation: pass it to `t` where it is shown. */
  label: string;
}

export const GAME_TYPES: readonly Option<ServerGameType>[] = [
  { value: 'local', label: msg('Local (LAN or direct IP only)') },
  { value: 'invite-only', label: msg('Invite only (join with an invite code)') },
  { value: 'public', label: msg('Public (listed in the server browser)') },
];

export const LANDSCAPES: readonly Option<Landscape>[] = [
  { value: 'temperate', label: msg('Temperate') },
  { value: 'arctic', label: msg('Arctic') },
  { value: 'tropic', label: msg('Tropic') },
  { value: 'toyland', label: msg('Toyland') },
];

/** The climate of a map; unknown names are shown as they are. */
export function landscapeLabel(landscape: string): string {
  const match = LANDSCAPES.find((option) => option.value === landscape);
  return match ? t(match.label) : landscape ? capitalize(landscape) : '—';
}

export const TOWN_NAMES: readonly Option<TownName>[] = [
  { value: 'english', label: msg('English (Original)') },
  { value: 'french', label: msg('French') },
  { value: 'german', label: msg('German') },
  { value: 'american', label: msg('English (Additional)') },
  { value: 'latin', label: msg('Latin-American') },
  { value: 'silly', label: msg('Silly') },
  { value: 'swedish', label: msg('Swedish') },
  { value: 'dutch', label: msg('Dutch') },
  { value: 'finnish', label: msg('Finnish') },
  { value: 'polish', label: msg('Polish') },
  { value: 'slovak', label: msg('Slovak') },
  { value: 'norwegian', label: msg('Norwegian') },
  { value: 'hungarian', label: msg('Hungarian') },
  { value: 'austrian', label: msg('Austrian') },
  { value: 'romanian', label: msg('Romanian') },
  { value: 'czech', label: msg('Czech') },
  { value: 'swiss', label: msg('Swiss') },
  { value: 'danish', label: msg('Danish') },
  { value: 'turkish', label: msg('Turkish') },
  { value: 'italian', label: msg('Italian') },
  { value: 'catalan', label: msg('Catalan') },
];

export function townNameLabel(townName: string): string {
  const match = TOWN_NAMES.find((option) => option.value === townName);
  return match ? t(match.label) : townName ? capitalize(townName) : '—';
}

export const TERRAIN_TYPES: readonly Option<number>[] = [
  { value: 0, label: msg('Very flat') },
  { value: 1, label: msg('Flat') },
  { value: 2, label: msg('Hilly') },
  { value: 3, label: msg('Mountainous') },
  { value: 4, label: msg('Alpinist') },
  { value: 5, label: msg('Custom height') },
];

export const VARIETY_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: msg('None') },
  { value: 1, label: msg('Very low') },
  { value: 2, label: msg('Low') },
  { value: 3, label: msg('Medium') },
  { value: 4, label: msg('High') },
  { value: 5, label: msg('Very high') },
];

export const SMOOTHNESS_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: msg('Very smooth') },
  { value: 1, label: msg('Smooth') },
  { value: 2, label: msg('Rough') },
  { value: 3, label: msg('Very rough') },
];

export const RIVER_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: msg('None') },
  { value: 1, label: msg('Few') },
  { value: 2, label: msg('Medium') },
  { value: 3, label: msg('Many') },
];

/** JGRPP adds two more river densities. */
export const AMOUNT_OF_RIVERS_JGRPP: readonly Option<number>[] = [
  ...RIVER_OPTIONS,
  { value: 4, label: msg('Very many') },
  { value: 5, label: msg('Extremely many') },
];

export function amountOfRiversFor(flavor: Flavor): readonly Option<number>[] {
  return flavor === 'jgrpp' ? AMOUNT_OF_RIVERS_JGRPP : RIVER_OPTIONS;
}

export const TOWN_COUNT_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: msg('Very low') },
  { value: 1, label: msg('Low') },
  { value: 2, label: msg('Normal') },
  { value: 3, label: msg('High') },
  { value: 4, label: msg('Custom') },
];

export const INDUSTRY_DENSITY_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: msg('Funding only') },
  { value: 1, label: msg('Minimal') },
  { value: 2, label: msg('Very low') },
  { value: 3, label: msg('Low') },
  { value: 4, label: msg('Normal') },
  { value: 5, label: msg('High') },
  { value: 6, label: msg('Custom') },
];

export const SEA_LEVEL_OPTIONS: readonly Option<number>[] = [
  { value: 0, label: msg('Very low') },
  { value: 1, label: msg('Low') },
  { value: 2, label: msg('Medium') },
  { value: 3, label: msg('High') },
  { value: 4, label: msg('Custom') },
];

/** OpenTTD water_borders value that randomises each map edge at generation. */
export const WATER_BORDER_RANDOM = 16;

/** Bit flags in game_creation.water_borders, ordered for the 2×2 edge grid. */
export const WATER_BORDER_EDGES: readonly { bit: number; label: string }[] = [
  { bit: 8, label: msg('North-West') },
  { bit: 1, label: msg('North-East') },
  { bit: 4, label: msg('South-West') },
  { bit: 2, label: msg('South-East') },
];

const GAME_TYPE_NAMES: Readonly<Record<string, string>> = {
  local: msg('local'),
  'invite-only': msg('invite-only'),
  public: msg('public'),
};

/** Short form for badges and summaries. */
export function gameTypeLabel(type: string): string {
  if (!type) return t('unknown');
  return Object.hasOwn(GAME_TYPE_NAMES, type) ? t(GAME_TYPE_NAMES[type]) : type;
}

/** Map side lengths, keyed by their log2 as OpenTTD stores them. */
export const MAP_SIZES: readonly Option<number>[] = [6, 7, 8, 9, 10, 11, 12].map((bits) => ({
  value: bits,
  label: String(2 ** bits),
}));

/** JGRPP accepts sides of up to 2^20 tiles, as long as the map stays below 2^28 tiles. */
const MAP_BITS_JGRPP: readonly number[] = Array.from({ length: 15 }, (_, index) => index + 6);

/** The labels are numbers, already written in the UI language. */
export function mapSizesFor(flavor: Flavor): readonly Option<number>[] {
  if (flavor !== 'jgrpp') return MAP_SIZES;
  return MAP_BITS_JGRPP.map((bits) => ({ value: bits, label: (2 ** bits).toLocaleString(i18n.tag) }));
}

/** JGRPP needs `mapX + mapY` to be at most this (2^28 = 256M tiles). */
export const JGRPP_MAX_MAP_TILES_BITS = 28;
/** Above this sum of log2 sides (more than 4096 × 4096 tiles), maps are heavy on RAM and save time. */
export const LARGE_MAP_WARNING_BITS = 24;

/** `64M tiles`, `256M tiles`: the size of a map of `2^bits` tiles, in units of 2^20. */
export function formatTileCount(bits: number): string {
  if (bits < 20) return t('{count} tiles', { count: (2 ** bits).toLocaleString(i18n.tag) });
  return t('{count}M tiles', { count: (2 ** (bits - 20)).toLocaleString(i18n.tag) });
}

/** The preset names, which OpenTTD 15 converts to real-time intervals. */
export const AUTOSAVE_OPTIONS: readonly Option<string>[] = [
  { value: 'monthly', label: msg('Monthly (every 10 minutes)') },
  { value: 'quarterly', label: msg('Quarterly (every 30 minutes)') },
  { value: 'half year', label: msg('Half year (every 60 minutes)') },
  { value: 'yearly', label: msg('Yearly (every 120 minutes)') },
  { value: 'off', label: msg('Off') },
];

export function autosaveLabel(autosave: string): string {
  const preset = AUTOSAVE_OPTIONS.find((option) => option.value === autosave);
  if (preset) return t(preset.label);
  if (/^\d+$/.test(autosave)) return tn('Every {count} minute', 'Every {count} minutes', Number(autosave));
  return autosave || '—';
}

export interface ServerStateView extends StatusView {
  pulse: boolean;
}

const STATE_VIEWS: Record<ServerState, ServerStateView> = {
  running: { label: msg('Running'), tone: 'ok', pulse: true },
  starting: { label: msg('Starting'), tone: 'info', pulse: true },
  stopping: { label: msg('Stopping'), tone: 'warn', pulse: false },
  stopped: { label: msg('Stopped'), tone: 'neutral', pulse: false },
  crashed: { label: msg('Crashed'), tone: 'danger', pulse: false },
};

/** The last known state, for when the live one is unknown. */
const STALE_LABELS: Record<ServerState, string> = {
  running: msg('Was running'),
  starting: msg('Was starting'),
  stopping: msg('Was stopping'),
  stopped: msg('Was stopped'),
  crashed: msg('Was crashed'),
};

/** With `stale`, the state is only the last known one and is shown without its colour. */
export function serverStateView(state: ServerState, stale = false): ServerStateView {
  const view = STATE_VIEWS[state];
  if (stale) {
    const label = view ? t(STALE_LABELS[state]) : t('Was {state}', { state });
    return { label, tone: 'neutral', pulse: false };
  }
  return view ? { ...view, label: t(view.label) } : { label: capitalize(state), tone: 'neutral', pulse: false };
}

/** Whether the server has a live process. */
export function isActive(state: ServerState): boolean {
  return state === 'starting' || state === 'running' || state === 'stopping';
}

/** Why commands cannot be sent to the running game, or `null` if they can. */
export function gameBlocker(server: ServerView): string | null {
  const { state, adminConnected } = server.runtime;
  if (state === 'starting') return t('The server is starting…');
  if (state === 'stopping') return t('The server is stopping…');
  if (state !== 'running') return t('The server is not running.');
  return adminConnected ? null : t('Waiting for the Admin Port connection…');
}

/** `512×512 · Temperate`, preferring what the running game reports. */
export function mapLabel(server: ServerView): string {
  const { config, runtime } = server;
  const width = runtime.mapWidth || (config.mapX ? 2 ** config.mapX : 0);
  const height = runtime.mapHeight || (config.mapY ? 2 ** config.mapY : 0);
  const landscape = runtime.landscape || config.landscape;
  const parts: string[] = [];
  if (width && height) parts.push(`${width.toLocaleString(i18n.tag)}×${height.toLocaleString(i18n.tag)}`);
  if (landscape) parts.push(landscapeLabel(landscape));
  return parts.join(' · ') || '—';
}

/** What the next start of a server runs. */
export function startupLabel(server: ServerView): string {
  const { startupSave, loadLatestAutosave } = server;
  if (!loadLatestAutosave) return startupSave || t('New random map');
  return startupSave
    ? t('Latest autosave (falls back to {save})', { save: startupSave })
    : t('Latest autosave (falls back to new map)');
}

export function companyLabel(companyId: number): string {
  if (companyId === 255) return t('Spectator');
  if (companyId === 254) return t('Joining');
  return companyId >= 0 && companyId <= 14 ? t('Company #{number}', { number: companyId + 1 }) : t('Unknown');
}
