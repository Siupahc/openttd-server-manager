/** Typed client for the manager's REST API. */
import { i18n, t } from './i18n.svelte';

export interface ApiErrorEnvelope {
  error: {
    code: string;
    message: string;
  };
}

export interface Health {
  status: string;
  version: string;
}

export interface SystemInfo {
  version: string;
  goVersion: string;
  os: string;
  arch: string;
  openttdBin: string;
  openttdAvailable: boolean;
  openttdVersion: string;
  dataDir: string;
  portRange: { start: number; end: number };
  uptimeSeconds: number;
  update?: UpdateStatus;
}

/** Whether a newer release of the manager itself exists. */
export interface UpdateStatus {
  currentVersion: string;
  latestVersion: string;
  updateAvailable: boolean;
  releaseUrl?: string;
  releaseNotes?: string;
  publishedAt?: string;
  checkedAt?: string;
  repo?: string;
  enabled: boolean;
  error?: string;
}

export class ApiError extends Error {
  /** Backend error code, or a client-side code such as `NETWORK_ERROR`. */
  readonly code: string;
  /** HTTP status, or `0` when no response was received. */
  readonly status: number;

  constructor(code: string, message: string, status: number, options?: ErrorOptions) {
    super(message, options);
    this.name = 'ApiError';
    this.code = code;
    this.status = status;
  }
}

export interface RequestOptions extends RequestInit {
  /** Value serialised as the JSON request body. Takes precedence over `body`. */
  json?: unknown;
  /** Abort the request after this many milliseconds. Ignored when `signal` is set. */
  timeoutMs?: number;
}

const DEFAULT_TIMEOUT_MS = 10_000;

const unauthorizedHandlers = new Set<() => void>();

/**
 * Registers a handler called whenever the manager answers a request with
 * HTTP 401. Returns a function that removes the handler.
 */
export function onUnauthorized(handler: () => void): () => void {
  unauthorizedHandlers.add(handler);
  return () => {
    unauthorizedHandlers.delete(handler);
  };
}

function isErrorEnvelope(value: unknown): value is ApiErrorEnvelope {
  if (typeof value !== 'object' || value === null || !('error' in value)) return false;
  const { error } = value;
  return (
    typeof error === 'object' &&
    error !== null &&
    'code' in error &&
    typeof error.code === 'string' &&
    'message' in error &&
    typeof error.message === 'string'
  );
}

function parseJson(text: string): { ok: true; value: unknown } | { ok: false } {
  try {
    return { ok: true, value: JSON.parse(text) as unknown };
  } catch {
    return { ok: false };
  }
}

/**
 * Performs a same-origin request and decodes the JSON response. Every failure
 * other than a caller-initiated abort is thrown as an {@link ApiError}.
 */
export async function apiFetch<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { json, timeoutMs = DEFAULT_TIMEOUT_MS, headers, signal, body, ...init } = options;

  const requestHeaders = new Headers(headers);
  requestHeaders.set('Accept', 'application/json');
  if (json !== undefined) requestHeaders.set('Content-Type', 'application/json');

  let response: Response;
  let text: string;
  try {
    response = await fetch(path, {
      credentials: 'same-origin',
      ...init,
      headers: requestHeaders,
      body: json !== undefined ? JSON.stringify(json) : body,
      signal: signal ?? AbortSignal.timeout(timeoutMs),
    });
    text = await response.text();
  } catch (cause) {
    if (signal?.aborted) throw cause;
    const timedOut = cause instanceof DOMException && cause.name === 'TimeoutError';
    throw new ApiError(
      timedOut ? 'TIMEOUT' : 'NETWORK_ERROR',
      timedOut ? t('The manager did not respond in time') : t('Could not reach the manager'),
      0,
      { cause },
    );
  }

  return decodeResponse<T>(response.status, text);
}

/** Turns an HTTP answer into its JSON value, or throws the matching {@link ApiError}. */
function decodeResponse<T>(status: number, text: string): T {
  const parsed = parseJson(text);

  if (status < 200 || status >= 300) {
    if (status === 401) {
      for (const handler of unauthorizedHandlers) handler();
    }
    if (parsed.ok && isErrorEnvelope(parsed.value)) {
      const { code, message } = parsed.value.error;
      throw new ApiError(code, message, status);
    }
    throw new ApiError(`HTTP_${status}`, t('Request failed with status {status}', { status }), status);
  }

  if (status === 204) return undefined as T;

  if (!parsed.ok) {
    throw new ApiError('INVALID_RESPONSE', t('The manager returned a non-JSON response'), status);
  }
  return parsed.value as T;
}

export function getHealth(options?: RequestOptions): Promise<Health> {
  return apiFetch<Health>('/api/health', options);
}

export function getSystemInfo(options?: RequestOptions): Promise<SystemInfo> {
  return apiFetch<SystemInfo>('/api/v1/system/info', options);
}

/** The manager asks GitHub before answering. */
const UPDATE_CHECK_TIMEOUT_MS = 30_000;

export function checkForUpdate(): Promise<UpdateStatus> {
  return apiFetch<UpdateStatus>('/api/v1/system/check-update', {
    method: 'POST',
    timeoutMs: UPDATE_CHECK_TIMEOUT_MS,
  });
}

// --- Authentication ---------------------------------------------------------

export interface User {
  id: string;
  username: string;
  role: string;
  createdAt: string;
  updatedAt: string;
  twoFactorEnabled: boolean;
  /** The language of the UI the user chose; empty follows the browser. */
  language: string;
}

export interface AuthStatus {
  needsSetup: boolean;
  setupTokenRequired?: boolean;
  authenticated: boolean;
  user: User | null;
}

export interface AuthSession {
  user: User;
  expiresAt: string;
}

export interface Credentials {
  username: string;
  password: string;
  /** Two-factor or recovery code; asked for with the error `TWO_FACTOR_REQUIRED`. */
  code?: string;
}

export interface SetupCredentials extends Omit<Credentials, 'code'> {
  setupToken?: string;
}

/** Password hashing is deliberately slow, notably on small boards. */
const AUTH_TIMEOUT_MS = 20_000;

export function getAuthStatus(): Promise<AuthStatus> {
  return apiFetch<AuthStatus>('/api/v1/auth/status');
}

export function setupAdmin(credentials: SetupCredentials): Promise<AuthSession> {
  return apiFetch<AuthSession>('/api/v1/auth/setup', {
    method: 'POST',
    json: credentials,
    timeoutMs: AUTH_TIMEOUT_MS,
  });
}

export function login(credentials: Credentials): Promise<AuthSession> {
  return apiFetch<AuthSession>('/api/v1/auth/login', {
    method: 'POST',
    json: credentials,
    timeoutMs: AUTH_TIMEOUT_MS,
  });
}

export function logout(): Promise<void> {
  return apiFetch<void>('/api/v1/auth/logout', { method: 'POST' });
}

export function getMe(): Promise<{ user: User }> {
  return apiFetch<{ user: User }>('/api/v1/auth/me');
}

/** Changes what users decide about their own account. */
export function updateProfile(profile: { language?: string }): Promise<{ user: User }> {
  return apiFetch<{ user: User }>('/api/v1/auth/me', { method: 'PATCH', json: profile });
}

export interface TwoFactorStatus {
  enabled: boolean;
  recoveryCodesLeft: number;
}

/** What an authenticator app needs: `uri` is the content of the QR code. */
export interface TwoFactorSetup {
  secret: string;
  uri: string;
}

export function getTwoFactorStatus(): Promise<TwoFactorStatus> {
  return apiFetch<TwoFactorStatus>('/api/v1/auth/2fa');
}

/** Generates a secret, which {@link enableTwoFactor} puts into effect. */
export function prepareTwoFactor(password: string): Promise<TwoFactorSetup> {
  return apiFetch<TwoFactorSetup>('/api/v1/auth/2fa/prepare', {
    method: 'POST',
    json: { password },
    timeoutMs: AUTH_TIMEOUT_MS,
  });
}

/** Signs out all other sessions and returns the recovery codes. */
export async function enableTwoFactor(code: string): Promise<string[]> {
  const { recoveryCodes } = await apiFetch<{ recoveryCodes: string[] }>('/api/v1/auth/2fa/enable', {
    method: 'POST',
    json: { code },
  });
  return recoveryCodes;
}

export function disableTwoFactor(password: string, code: string): Promise<void> {
  return apiFetch<void>('/api/v1/auth/2fa/disable', {
    method: 'POST',
    json: { password, code },
    timeoutMs: AUTH_TIMEOUT_MS,
  });
}

/** Replaces the recovery codes and returns the new ones. */
export async function regenerateRecoveryCodes(password: string, code: string): Promise<string[]> {
  const { recoveryCodes } = await apiFetch<{ recoveryCodes: string[] }>('/api/v1/auth/2fa/recovery-codes', {
    method: 'POST',
    json: { password, code },
    timeoutMs: AUTH_TIMEOUT_MS,
  });
  return recoveryCodes;
}

// --- Servers ----------------------------------------------------------------

export type ServerState = 'stopped' | 'starting' | 'running' | 'stopping' | 'crashed';

export type ServerGameType = 'local' | 'invite-only' | 'public';

export type Landscape = 'temperate' | 'arctic' | 'tropic' | 'toyland';

export type TownName =
  | 'english'
  | 'french'
  | 'german'
  | 'american'
  | 'latin'
  | 'silly'
  | 'swedish'
  | 'dutch'
  | 'finnish'
  | 'polish'
  | 'slovak'
  | 'norwegian'
  | 'hungarian'
  | 'austrian'
  | 'romanian'
  | 'czech'
  | 'swiss'
  | 'danish'
  | 'turkish'
  | 'italian'
  | 'catalan';

export interface Player {
  clientId: number;
  name: string;
  /** Zero based company index; 254 means joining, 255 spectator. */
  companyId: number;
  joinDate: string;
  /** Network address; may be empty. */
  hostname: string;
}

export interface EconomyQuarter {
  companyValue: number;
  performance: number;
  deliveredCargo: number;
}

export interface VehicleCounts {
  trains: number;
  trucks: number;
  buses: number;
  planes: number;
  ships: number;
}

/** Which OpenTTD build a version, a server or a savegame belongs to. */
export type Flavor = 'vanilla' | 'jgrpp';

export interface Company {
  /** Zero based (0..14). */
  id: number;
  name: string;
  managerName: string;
  /** OpenTTD palette index (0..15). */
  colour: number;
  inauguratedYear: number;
  isAI: boolean;
  quartersOfBankruptcy: number;
  /** JGRPP only: the company is protected by a password. */
  protected?: boolean;
  /** Money amounts are in OpenTTD's base currency (GBP). */
  money: number;
  loan: number;
  /** Balance of the current year. */
  income: number;
  deliveredCargo: number;
  companyValue: number;
  /** 0..1000. */
  performance: number;
  /** Last finished quarter first. */
  history: [EconomyQuarter, EconomyQuarter];
  vehicles: VehicleCounts;
  stations: VehicleCounts;
  playerCount: number;
}

export interface ServerMetrics {
  cpuPercent: number;
  memoryBytes: number;
}

export interface ConfigSummary {
  serverGameType: string;
  maxClients: number;
  maxCompanies: number;
  minActiveClients: number;
  /** log2 of the map width (6..12 for 64..4096; up to 20 on JGRPP). */
  mapX: number;
  /** log2 of the map height. */
  mapY: number;
  landscape: string;
  startingYear: number;
  townName: string;
  autosave: string;
  hasServerPassword: boolean;
  hasRconPassword: boolean;
  /** JGRPP only: the calendar counts wallclock minutes ("periods") instead of years. */
  wallclock?: boolean;
  /**
   * How long a calendar year takes when `wallclock` is set, missing if the
   * calendar stands still. A year of the economy takes 12 minutes.
   */
  calendarYearMinutes?: number;
}

export interface RuntimeState {
  state: ServerState;
  adminConnected: boolean;
  /** The game clock is stopped, by an administrator or by OpenTTD (min active clients). */
  paused: boolean;
  pid: number;
  startedAt: string | null;
  exitCode: number | null;
  lastError: string;
  gameDate: string;
  openttdVersion: string;
  mapWidth: number;
  mapHeight: number;
  landscape: string;
  playerCount: number;
  players: Player[];
  /** Sorted by zero based ID. Never null. */
  companies: Company[];
  metrics: ServerMetrics;
  /** Setting IDs, `raw:openttd.cfg` or `raw:private.cfg` waiting for a restart. Never null. */
  pendingRestart: string[];
}

export interface ServerView {
  id: string;
  name: string;
  description: string;
  gamePort: number;
  autoRestart: boolean;
  autoStart: boolean;
  /** Path of the save loaded on start; empty generates a new map. */
  startupSave: string;
  /** Resume the newest autosave on start, falling back to `startupSave`. */
  loadLatestAutosave: boolean;
  /** Pinned OpenTTD version; empty runs the default system binary. */
  openttdVersion: string;
  /**
   * The release of the next start, which decides the settings: the pinned one, else
   * the default binary's. Empty if that is unknown.
   */
  effectiveVersion: string;
  /** The build of `effectiveVersion`. */
  flavor: Flavor;
  /** Whether the read-only status page at `/status/<id>` needs no login. */
  publicStatus: boolean;
  /** Hostname or IP, without port, shown in invites; empty uses the panel's host. */
  publicHost: string;
  /** Whether other tools may be given the admin port and its password; see `getAdminAccess`. */
  adminAccess: boolean;
  /** The admin port, inside the container. Only set with `adminAccess`. */
  adminPort?: number;
  createdAt: string;
  updatedAt: string;
  config: ConfigSummary;
  runtime: RuntimeState;
}

export interface CreateServerRequest {
  name: string;
  description?: string;
  /** `0` assigns a free port automatically. */
  gamePort?: number;
  autoRestart?: boolean;
  autoStart?: boolean;
  /** Defaults to `true` when omitted. */
  loadLatestAutosave?: boolean;
  serverPassword?: string;
  rconPassword?: string;
  serverGameType?: ServerGameType;
  maxClients?: number;
  maxCompanies?: number;
  minActiveClients?: number;
  /** log2, 6..12 (6..20 on JGRPP, where `mapX + mapY` is at most 28). */
  mapX?: number;
  /** log2, 6..12 (6..20 on JGRPP). */
  mapY?: number;
  landscape?: Landscape;
  startingYear?: number;
  townName?: TownName;
  terrainType?: number;
  customTerrainType?: number;
  variety?: number;
  smoothness?: number;
  amountOfRivers?: number;
  numberTowns?: number;
  customTownNumber?: number;
  industryDensity?: number;
  customIndustryNumber?: number;
  seaLevel?: number;
  customSeaLevel?: number;
  /** Bitmask (NE=1, SE=2, SW=4, NW=8) or 16 for Random. */
  waterBorders?: number;
  autosave?: string;
  /** Empty or omitted runs the default system binary. */
  openttdVersion?: string;
  /** Optional initial values for any editable catalog setting. */
  settings?: Record<string, SettingValue>;
}

/** One line of a server's terminal history. */
export interface LogEntry {
  /** Increases per server, but starts over when the manager restarts. */
  id: number;
  timestamp: string;
  source: 'stdout' | 'stderr' | 'console' | 'command' | 'rcon' | 'system' | (string & {});
  origin: string;
  line: string;
}

export interface RconLine {
  colour: number;
  output: string;
}

export interface CommandResult {
  command: string;
  lines: RconLine[];
}

const CREATE_TIMEOUT_MS = 20_000;
const START_TIMEOUT_MS = 20_000;
/** Stopping waits for OpenTTD to shut down gracefully. */
const STOP_TIMEOUT_MS = 35_000;
const RESTART_TIMEOUT_MS = 40_000;
const COMMAND_TIMEOUT_MS = 20_000;

function serverPath(id: string, suffix = ''): string {
  return `/api/v1/servers/${encodeURIComponent(id)}${suffix}`;
}

export function listServers(): Promise<{ servers: ServerView[] }> {
  return apiFetch<{ servers: ServerView[] }>('/api/v1/servers');
}

export function createServer(request: CreateServerRequest): Promise<ServerView> {
  return apiFetch<ServerView>('/api/v1/servers', {
    method: 'POST',
    json: request,
    timeoutMs: CREATE_TIMEOUT_MS,
  });
}

export function getServer(id: string): Promise<ServerView> {
  return apiFetch<ServerView>(serverPath(id));
}

/** Deletes a server; `force` is required while it is active. */
export function deleteServer(id: string, force = false): Promise<void> {
  return apiFetch<void>(serverPath(id, force ? '?force=true' : ''), {
    method: 'DELETE',
    timeoutMs: STOP_TIMEOUT_MS,
  });
}

export function startServer(id: string): Promise<ServerView> {
  return apiFetch<ServerView>(serverPath(id, '/start'), {
    method: 'POST',
    timeoutMs: START_TIMEOUT_MS,
  });
}

export function stopServer(id: string): Promise<ServerView> {
  return apiFetch<ServerView>(serverPath(id, '/stop'), {
    method: 'POST',
    timeoutMs: STOP_TIMEOUT_MS,
  });
}

export function restartServer(id: string): Promise<ServerView> {
  return apiFetch<ServerView>(serverPath(id, '/restart'), {
    method: 'POST',
    timeoutMs: RESTART_TIMEOUT_MS,
  });
}

/** Stops the game clock. Needs a running server with a connected admin port. */
export function pauseServer(id: string): Promise<void> {
  return apiFetch<void>(serverPath(id, '/pause'), { method: 'POST', timeoutMs: COMMAND_TIMEOUT_MS });
}

/** Resumes the game; refused (409) while OpenTTD itself holds it, e.g. for lack of players. */
export function unpauseServer(id: string): Promise<void> {
  return apiFetch<void>(serverPath(id, '/unpause'), { method: 'POST', timeoutMs: COMMAND_TIMEOUT_MS });
}

export function getServerLogs(id: string): Promise<{ entries: LogEntry[] }> {
  return apiFetch<{ entries: LogEntry[] }>(serverPath(id, '/logs'));
}

export function runServerCommand(id: string, command: string): Promise<CommandResult> {
  return apiFetch<CommandResult>(serverPath(id, '/command'), {
    method: 'POST',
    json: { command },
    timeoutMs: COMMAND_TIMEOUT_MS,
  });
}

// --- Server metadata --------------------------------------------------------

export interface UpdateServerRequest {
  name?: string;
  description?: string;
  autoRestart?: boolean;
  autoStart?: boolean;
  startupSave?: string;
  loadLatestAutosave?: boolean;
  /** Empty goes back to the default system binary. */
  openttdVersion?: string;
  publicStatus?: boolean;
  /** A bare hostname or IP: no scheme, port or path. Empty clears it. */
  publicHost?: string;
  /** Lets signed in users read the admin port's password, for other tools. */
  adminAccess?: boolean;
}

/** Renaming may be applied live over the admin port. */
const UPDATE_TIMEOUT_MS = 25_000;

export function updateServer(id: string, request: UpdateServerRequest): Promise<ServerView> {
  return apiFetch<ServerView>(serverPath(id), {
    method: 'PATCH',
    json: request,
    timeoutMs: UPDATE_TIMEOUT_MS,
  });
}

// --- Admin port access ------------------------------------------------------

/** What a tool other than the manager needs to connect to a server's admin port. */
export interface AdminAccess {
  /** The admin port inside the container. */
  port: number;
  password: string;
  /** A process is using the password right now. */
  running: boolean;
}

/** Fails with 403 unless the server has `adminAccess`. */
export function getAdminAccess(id: string): Promise<AdminAccess> {
  return apiFetch<AdminAccess>(serverPath(id, '/admin-access'));
}

/** Replaces the admin password with a new random one. The server has to be stopped. */
export function rotateAdminPassword(id: string): Promise<void> {
  return apiFetch<void>(serverPath(id, '/admin-access/rotate'), { method: 'POST' });
}

// --- Public status ----------------------------------------------------------

/** A connected player on the public status page: no address, no client ID. */
export interface PublicPlayer {
  name: string;
  /** Zero based; 254 joining, 255 spectator. */
  companyId: number;
}

export interface PublicCompany {
  id: number;
  name: string;
  managerName: string;
  /** OpenTTD palette index (0..15). */
  colour: number;
  inauguratedYear: number;
  isAI: boolean;
  /** JGRPP only: the company is protected by a password. */
  protected?: boolean;
  companyValue: number;
  /** 0..1000. */
  performance: number;
  vehiclesTotal: number;
  stationsTotal: number;
  playerCount: number;
}

/** What `GET /api/v1/public/servers/{id}` returns; needs no login. */
export interface PublicServerStatus {
  id: string;
  name: string;
  description: string;
  gamePort: number;
  publicHost: string;
  state: ServerState;
  paused: boolean;
  /** What the running game reports, else the pinned release; may be empty. */
  openttdVersion: string;
  flavor: Flavor;
  /** JGRPP only: companies are founded in wallclock periods rather than years. */
  wallclock?: boolean;
  gameDate: string;
  mapWidth: number;
  mapHeight: number;
  landscape: string;
  playerCount: number;
  maxClients: number;
  hasServerPassword: boolean;
  players: PublicPlayer[];
  companies: PublicCompany[];
  serverTime: string;
}

/**
 * Reads the public status of a server. A disabled page and an unknown server
 * both answer 404 ({@link ApiError} with `status` 404). Never signs anyone out:
 * the route answers no 401.
 */
export function getPublicServerStatus(id: string): Promise<PublicServerStatus> {
  return apiFetch<PublicServerStatus>(`/api/v1/public/servers/${encodeURIComponent(id)}`, {
    cache: 'no-store',
  });
}

// --- Settings ---------------------------------------------------------------

export type ConfigFileName = 'openttd.cfg' | 'private.cfg' | 'secrets.cfg';
/** The files a user may read and edit by hand. */
export type RawConfigFileName = Exclude<ConfigFileName, 'secrets.cfg'>;
export type SettingValueType = 'bool' | 'int' | 'string' | 'enum' | 'password';
export type SettingApplyMode = 'live' | 'restart_required' | 'new_game_only';
export type SettingValue = boolean | number | string;

export interface SettingCategory {
  id: string;
  label: string;
  description: string;
}

export interface SettingEnumOption {
  value: string;
  label: string;
}

export interface SettingDef {
  id: string;
  section: string;
  key: string;
  file: ConfigFileName;
  category: string;
  label: string;
  description: string;
  type: SettingValueType;
  applyMode: SettingApplyMode;
  default: SettingValue;
  min?: number;
  max?: number;
  step?: number;
  allowZero?: boolean;
  /** Identifier of the unit, in English: compare with this one. */
  unit?: string;
  /** The unit in the language of the catalog, when that is not English. Show this one. */
  unitLabel?: string;
  maxBytes?: number;
  options?: SettingEnumOption[];
  sensitive?: boolean;
  /** No vanilla release has it. */
  jgrppOnly?: boolean;
}

export interface SettingsCatalogResponse {
  flavor: Flavor;
  /** The release the catalog describes; empty for the newest one of `flavor`. */
  version: string;
  categories: SettingCategory[];
  catalog: SettingDef[];
}

export interface SettingsResponse {
  flavor: Flavor;
  /** The release the catalog describes: `ServerView.effectiveVersion`. */
  version: string;
  categories: SettingCategory[];
  catalog: SettingDef[];
  /** Current values, passwords excluded. */
  values: Record<string, SettingValue>;
  /** Password setting ID to whether it is non-empty. */
  secretsSet: Record<string, boolean>;
  pendingRestart: string[];
}

export interface PatchSettingsResult {
  appliedLive: string[];
  pendingRestart: string[];
  /** Why live settings could not be applied; they are saved nonetheless. */
  liveErrors?: Record<string, string>;
  settings: SettingsResponse;
  server: ServerView;
}

export interface RawConfigResponse {
  file: RawConfigFileName;
  content: string;
}

/**
 * The settings are described in the language of the UI, by the manager. English
 * is what it answers without being asked.
 */
function settingsQuery(params: Record<string, string> = {}): string {
  const query = new URLSearchParams(params);
  if (i18n.current !== 'en') query.set('lang', i18n.current);
  return query.size > 0 ? `?${query}` : '';
}

/** The settings of a release; without a version, those of the newest vanilla one. */
export function getSettingsCatalog(version: string): Promise<SettingsCatalogResponse> {
  return apiFetch<SettingsCatalogResponse>(
    `/api/v1/settings/catalog${settingsQuery(version ? { version } : {})}`,
  );
}

export function getServerSettings(id: string): Promise<SettingsResponse> {
  return apiFetch<SettingsResponse>(serverPath(id, `/settings${settingsQuery()}`));
}

export function patchServerSettings(
  id: string,
  values: Record<string, SettingValue>,
): Promise<PatchSettingsResult> {
  return apiFetch<PatchSettingsResult>(serverPath(id, `/settings${settingsQuery()}`), {
    method: 'PATCH',
    json: { values },
    timeoutMs: UPDATE_TIMEOUT_MS,
  });
}

export function getRawConfig(id: string, file: RawConfigFileName): Promise<RawConfigResponse> {
  return apiFetch<RawConfigResponse>(serverPath(id, `/config/${file}`));
}

export function putRawConfig(
  id: string,
  file: RawConfigFileName,
  content: string,
): Promise<ServerView> {
  return apiFetch<ServerView>(serverPath(id, `/config/${file}`), {
    method: 'PUT',
    json: { content },
    timeoutMs: UPDATE_TIMEOUT_MS,
  });
}

// --- Savegames --------------------------------------------------------------

export type SaveKind = 'manual' | 'autosave' | 'scenario';

export interface SaveFile {
  /** Canonical ID: `foo.sav`, `autosave/auto1.sav` or `scenario/europe.scn`. */
  path: string;
  /** Base filename. */
  name: string;
  kind: SaveKind;
  sizeBytes: number;
  /** RFC 3339, UTC. */
  modifiedAt: string;
  /** The build that wrote the savegame, when known. */
  flavor?: Flavor;
}

/** Writing a large map can take a while. */
const SAVE_TIMEOUT_MS = 45_000;
/** Loading restarts OpenTTD's network and waits for it to come back. */
const LOAD_TIMEOUT_MS = 60_000;

export function listSaves(id: string): Promise<{ saves: SaveFile[] }> {
  return apiFetch<{ saves: SaveFile[] }>(serverPath(id, '/saves'));
}

export function saveNow(id: string, name: string): Promise<SaveFile> {
  return apiFetch<SaveFile>(serverPath(id, '/saves/save-now'), {
    method: 'POST',
    json: { name },
    timeoutMs: SAVE_TIMEOUT_MS,
  });
}

export interface UploadOptions {
  overwrite?: boolean;
  /** Share of the request body sent so far, from 0 to 100. */
  onProgress?: (percent: number) => void;
  signal?: AbortSignal;
}

/** Uploads a savegame or scenario, see {@link uploadFile}. */
export function uploadSave(id: string, file: File, options: UploadOptions = {}): Promise<SaveFile> {
  const query = options.overwrite ? '?overwrite=true' : '';
  return uploadFile<SaveFile>(serverPath(id, `/saves/upload${query}`), file, options);
}

/**
 * Posts a file as multipart field `file`. `XMLHttpRequest` because `fetch`
 * cannot report upload progress. An abort rejects with an `AbortError`; every
 * other failure is an {@link ApiError}.
 */
function uploadFile<T>(url: string, file: File, { onProgress, signal }: UploadOptions): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const cancelled = (): DOMException => new DOMException('Upload cancelled', 'AbortError');
    if (signal?.aborted) {
      reject(cancelled());
      return;
    }

    const xhr = new XMLHttpRequest();
    const abort = (): void => xhr.abort();
    const settle = (): void => signal?.removeEventListener('abort', abort);

    xhr.open('POST', url);
    xhr.withCredentials = true;
    xhr.setRequestHeader('Accept', 'application/json');
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable && event.total > 0) {
        onProgress?.(Math.min(100, Math.floor((event.loaded / event.total) * 100)));
      }
    };
    xhr.onload = () => {
      settle();
      try {
        resolve(decodeResponse<T>(xhr.status, xhr.responseText));
      } catch (error) {
        reject(error);
      }
    };
    xhr.onerror = () => {
      settle();
      reject(new ApiError('NETWORK_ERROR', t('The upload was interrupted'), 0));
    };
    xhr.onabort = () => {
      settle();
      reject(cancelled());
    };
    signal?.addEventListener('abort', abort);

    const form = new FormData();
    form.append('file', file, file.name);
    xhr.send(form);
  });
}

/** Link target downloading a savegame, authenticated by the session cookie. */
export function saveDownloadUrl(id: string, path: string): string {
  return serverPath(id, `/saves/download?path=${encodeURIComponent(path)}`);
}

export function renameSave(id: string, path: string, newName: string): Promise<SaveFile> {
  return apiFetch<SaveFile>(serverPath(id, '/saves/rename'), {
    method: 'POST',
    json: { path, newName },
  });
}

export function loadSave(id: string, path: string): Promise<ServerView> {
  return apiFetch<ServerView>(serverPath(id, '/saves/load'), {
    method: 'POST',
    json: { path },
    timeoutMs: LOAD_TIMEOUT_MS,
  });
}

export function deleteSave(id: string, path: string): Promise<void> {
  return apiFetch<void>(serverPath(id, `/saves?path=${encodeURIComponent(path)}`), {
    method: 'DELETE',
  });
}

// --- Players & moderation ---------------------------------------------------

/** Moderation runs console commands on the game server. */
const MODERATION_TIMEOUT_MS = 25_000;

export function kickPlayer(id: string, clientId: number, reason?: string): Promise<void> {
  return apiFetch<void>(serverPath(id, `/players/${clientId}/kick`), {
    method: 'POST',
    json: { reason },
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

/** `bannedIp` is empty when the manager could not tell which address was banned. */
export function banPlayer(
  id: string,
  clientId: number,
  reason?: string,
): Promise<{ bannedIp: string }> {
  return apiFetch<{ bannedIp: string }>(serverPath(id, `/players/${clientId}/ban`), {
    method: 'POST',
    json: { reason },
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

/** `companyId` is zero based (0..14), or 255 for the spectators. */
export function movePlayer(id: string, clientId: number, companyId: number): Promise<void> {
  return apiFetch<void>(serverPath(id, `/players/${clientId}/move`), {
    method: 'POST',
    json: { companyId },
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

export function listBans(id: string): Promise<{ bans: string[] }> {
  return apiFetch<{ bans: string[] }>(serverPath(id, '/bans'), {
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

export function addBan(id: string, ip: string, reason?: string): Promise<{ bans: string[] }> {
  return apiFetch<{ bans: string[] }>(serverPath(id, '/bans'), {
    method: 'POST',
    json: { ip, reason },
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

export function removeBan(id: string, ip: string): Promise<{ bans: string[] }> {
  return apiFetch<{ bans: string[] }>(serverPath(id, `/bans?ip=${encodeURIComponent(ip)}`), {
    method: 'DELETE',
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

// --- Companies & economy ----------------------------------------------------

export interface CompanyEconomyPoint {
  /** Tells companies apart that had the same `companyId` one after the other. */
  lifeId: number;
  companyId: number;
  name: string;
  colour: number;
  money: number;
  loan: number;
  income: number;
  value: number;
  performance: number;
  /** Delivered in the last finished quarter. */
  cargo: number;
  vehicles: VehicleCounts;
  stations: VehicleCounts;
}

export interface EconomySnapshot {
  id: number;
  /** YYYY-MM-DD, in game time. */
  gameDate: string;
  recordedAt: string;
  companies: CompanyEconomyPoint[];
}

/** A game whose economy was recorded. */
export interface RecordedGame {
  id: number;
  /** YYYY-MM-DD, in game time. */
  firstDate: string;
  lastDate: string;
  landscape: string;
  mapWidth: number;
  mapHeight: number;
  updatedAt: string;
}

export interface EconomyResponse {
  companies: Company[];
  /** The game `history` is about; 0 while nothing was recorded of it. */
  gameId: number;
  /** The game played now, or played last. */
  currentGameId: number;
  /** Last played first. */
  games: RecordedGame[];
  /** Oldest first. */
  history: EconomySnapshot[];
}

/** The history of a recorded game, by default the current one. */
export function getEconomy(id: string, gameId?: number): Promise<EconomyResponse> {
  const query = gameId === undefined ? '' : `?game=${gameId}`;
  return apiFetch<EconomyResponse>(serverPath(id, `/economy${query}`));
}

export type ActivityRange = '1h' | '24h' | '7d' | '30d';

export type CommandCategory = 'build' | 'vehicles' | 'orders' | 'landscape' | 'demolish' | 'other';

/** Actions by category, without the categories that have none. */
export type CategoryCounts = Partial<Record<CommandCategory, number>>;

export interface PlayerBuildActivity {
  player: string;
  /** The company of the latest action. */
  companyId: number;
  company: string;
  /** -1 if unknown. */
  colour: number;
  actions: number;
  /** Minutes with at least one action. */
  activeMinutes: number;
  /** Most actions within one minute. */
  peak: number;
  lastAt: string;
  categories: CategoryCounts;
}

export interface BuildActivity {
  range: ActivityRange;
  /** Start of the first bucket. */
  from: string;
  bucketMinutes: number;
  bucketCount: number;
  /** Most actions first. */
  players: PlayerBuildActivity[];
  /** One per player and time slot with actions, by index. */
  buckets: { index: number; player: string; categories: CategoryCounts }[];
}

export function getBuildActivity(id: string, range: ActivityRange): Promise<BuildActivity> {
  return apiFetch<BuildActivity>(serverPath(id, `/build-activity?range=${range}`));
}

/** With `force`, the players of the company are moved to the spectators first. */
export function resetCompany(id: string, companyId: number, force = false): Promise<void> {
  return apiFetch<void>(serverPath(id, `/companies/${companyId}/reset`), {
    method: 'POST',
    ...(force ? { json: { force: true } } : {}),
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

/** Moves every player of a company to the spectators; `moved` is how many. */
export function evictCompanyPlayers(id: string, companyId: number): Promise<{ moved: number }> {
  return apiFetch<{ moved: number }>(serverPath(id, `/companies/${companyId}/evict`), {
    method: 'POST',
    timeoutMs: MODERATION_TIMEOUT_MS,
  });
}

// --- Chat -------------------------------------------------------------------

export type ChatScope = 'broadcast' | 'company' | 'client' | 'server';
export type ChatSenderType = 'player' | 'admin' | 'system';

export interface ChatMessage {
  /** Increases per server, but starts over when the manager restarts. */
  id: number;
  timestamp: string;
  scope: ChatScope;
  senderType: ChatSenderType;
  clientId?: number;
  senderName: string;
  companyId?: number;
  /** Zero based company ID or client ID, depending on `scope`. */
  targetId?: number;
  targetName?: string;
  message: string;
}

export interface SendChatRequest {
  scope?: 'broadcast' | 'company' | 'client';
  targetId?: number;
  message: string;
}

export function getChat(id: string): Promise<{ messages: ChatMessage[] }> {
  return apiFetch<{ messages: ChatMessage[] }>(serverPath(id, '/chat'));
}

export function sendChat(id: string, request: SendChatRequest): Promise<ChatMessage> {
  return apiFetch<ChatMessage>(serverPath(id, '/chat'), {
    method: 'POST',
    json: request,
    timeoutMs: COMMAND_TIMEOUT_MS,
  });
}

// --- Activity log -----------------------------------------------------------

export interface ActivityEntry {
  id: number;
  serverId: string;
  /** Admin username, player name or `system`. */
  actor: string;
  /** Such as `server.started` or `player.kicked`. */
  action: string;
  summary: string;
  createdAt: string;
}

export interface ActivityQuery {
  /** One action, or a whole group when it ends with a dot. */
  action?: string;
  beforeId?: number;
  limit?: number;
}

/** Newest first. Without `serverId`, across all servers. */
export function listActivity(
  serverId: string | null,
  query: ActivityQuery = {},
): Promise<{ entries: ActivityEntry[] }> {
  const params = new URLSearchParams();
  if (query.action) params.set('action', query.action);
  if (query.beforeId !== undefined) params.set('beforeId', String(query.beforeId));
  if (query.limit !== undefined) params.set('limit', String(query.limit));
  const path = serverId === null ? '/api/v1/activity' : serverPath(serverId, '/activity');
  const search = params.toString();
  return apiFetch<{ entries: ActivityEntry[] }>(search ? `${path}?${search}` : path);
}

// --- NewGRFs ----------------------------------------------------------------

export interface ServerRef {
  id: string;
  name: string;
}

export interface LibraryNewGRF {
  /** Lowercase `<grfid>-<md5>`. */
  id: string;
  /** Library file, a `.grf` or a `.tar` archive. */
  filename: string;
  /** Path inside the archive. */
  entryPath?: string;
  grfid: string;
  md5: string;
  name: string;
  description: string;
  version: number;
  sizeBytes: number;
  uploadedAt: string;
  usedBy: ServerRef[];
}

export interface ServerNewGRFEntry {
  grfid: string;
  md5: string;
  filename: string;
  params: number[];
  name: string;
  inLibrary: boolean;
}

export type NewGRFSelection = Pick<ServerNewGRFEntry, 'grfid' | 'md5' | 'params'>;

/** The library is rescanned and files are copied between directories. */
const NEWGRF_TIMEOUT_MS = 45_000;

export function listNewGRFs(): Promise<{ items: LibraryNewGRF[] }> {
  return apiFetch<{ items: LibraryNewGRF[] }>('/api/v1/newgrfs', { timeoutMs: NEWGRF_TIMEOUT_MS });
}

/** Adds a `.grf` or `.tar` file to the library, see {@link uploadFile}. */
export function uploadNewGRF(
  file: File,
  options: UploadOptions = {},
): Promise<{ items: LibraryNewGRF[] }> {
  const query = options.overwrite ? '?overwrite=true' : '';
  return uploadFile<{ items: LibraryNewGRF[] }>(`/api/v1/newgrfs/upload${query}`, file, options);
}

/** Deletes a library file; `force` is required while servers use it. */
export function deleteNewGRF(filename: string, force = false): Promise<void> {
  const params = new URLSearchParams({ filename });
  if (force) params.set('force', 'true');
  return apiFetch<void>(`/api/v1/newgrfs?${params.toString()}`, {
    method: 'DELETE',
    timeoutMs: NEWGRF_TIMEOUT_MS,
  });
}

export function getServerNewGRFs(id: string): Promise<{ entries: ServerNewGRFEntry[] }> {
  return apiFetch<{ entries: ServerNewGRFEntry[] }>(serverPath(id, '/newgrfs'), {
    timeoutMs: NEWGRF_TIMEOUT_MS,
  });
}

export function putServerNewGRFs(
  id: string,
  entries: NewGRFSelection[],
): Promise<{ entries: ServerNewGRFEntry[]; server: ServerView }> {
  return apiFetch<{ entries: ServerNewGRFEntry[]; server: ServerView }>(serverPath(id, '/newgrfs'), {
    method: 'PUT',
    json: { entries },
    timeoutMs: NEWGRF_TIMEOUT_MS,
  });
}

// --- Backups ----------------------------------------------------------------

export interface BackupSchedule {
  serverId: string;
  enabled: boolean;
  intervalMinutes: number;
  keepCount: number;
  includeAutosaves: boolean;
  /** RFC 3339, or empty if it never ran. */
  lastRunAt: string;
  lastError: string;
  updatedAt: string;
}

export type BackupScheduleRequest = Pick<
  BackupSchedule,
  'enabled' | 'intervalMinutes' | 'keepCount' | 'includeAutosaves'
>;

export interface BackupFile {
  name: string;
  sizeBytes: number;
  createdAt: string;
}

export interface BackupsResponse {
  schedule: BackupSchedule;
  backups: BackupFile[];
}

/** Archiving savegames and NewGRFs can take a while. */
const BACKUP_TIMEOUT_MS = 120_000;

export function getBackups(id: string): Promise<BackupsResponse> {
  return apiFetch<BackupsResponse>(serverPath(id, '/backups'));
}

export function putBackupSchedule(
  id: string,
  schedule: BackupScheduleRequest,
): Promise<BackupSchedule> {
  return apiFetch<BackupSchedule>(serverPath(id, '/backups/schedule'), {
    method: 'PUT',
    json: schedule,
  });
}

export function createBackup(id: string, includeAutosaves: boolean): Promise<BackupFile> {
  return apiFetch<BackupFile>(serverPath(id, '/backups'), {
    method: 'POST',
    json: { includeAutosaves },
    timeoutMs: BACKUP_TIMEOUT_MS,
  });
}

/** Link target downloading an archive, authenticated by the session cookie. */
export function backupDownloadUrl(id: string, name: string): string {
  return serverPath(id, `/backups/download?name=${encodeURIComponent(name)}`);
}

export function deleteBackup(id: string, name: string): Promise<void> {
  return apiFetch<void>(serverPath(id, `/backups?name=${encodeURIComponent(name)}`), {
    method: 'DELETE',
  });
}

export interface RestoreResult {
  backupName: string;
  restoredFiles: string[];
  server: ServerView;
}

export function restoreBackup(id: string, name: string): Promise<RestoreResult> {
  return apiFetch<RestoreResult>(serverPath(id, '/backups/restore'), {
    method: 'POST',
    json: { name },
    timeoutMs: BACKUP_TIMEOUT_MS,
  });
}

// --- OpenTTD versions -------------------------------------------------------

export interface InstalledVersion {
  version: string;
  flavor: Flavor;
  sizeBytes: number;
  installedAt: string;
}

export type ReleaseChannel = 'stable' | 'testing';

export interface ReleaseInfo {
  version: string;
  flavor: Flavor;
  channel: ReleaseChannel;
  installed: boolean;
  installing: boolean;
  sizeBytes?: number;
  installedAt?: string;
}

export interface VersionCatalog {
  /** Vanilla OpenTTD. */
  latestStable: string;
  latestTesting: string;
  /** JGR's Patch Pack. */
  latestJgrppStable: string;
  latestJgrppTesting: string;
  defaultVersion: string;
  defaultFlavor: Flavor;
  /** The release bundled in the image, installed again on every start; empty if there is none. */
  bundledVersion?: string;
  supportedPlatform: boolean;
  platform: string;
  installed: InstalledVersion[];
  available: ReleaseInfo[];
  /** Version to the servers pinned to it. */
  usedBy: Record<string, ServerRef[]>;
  checkedAt?: string;
  fetchError?: string;
  jgrppCheckedAt?: string;
  jgrppFetchError?: string;
}

/** The manager may have to reach the release server first. */
const CATALOG_TIMEOUT_MS = 45_000;
/** Downloading and unpacking a release. */
const INSTALL_VERSION_TIMEOUT_MS = 5 * 60_000;

export function getVersions(refresh = false): Promise<VersionCatalog> {
  return apiFetch<VersionCatalog>(`/api/v1/versions${refresh ? '?refresh=true' : ''}`, {
    timeoutMs: CATALOG_TIMEOUT_MS,
  });
}

export function installVersion(version: string): Promise<InstalledVersion> {
  return apiFetch<InstalledVersion>('/api/v1/versions/install', {
    method: 'POST',
    json: { version },
    timeoutMs: INSTALL_VERSION_TIMEOUT_MS,
  });
}

/** `force` is required while stopped servers are pinned to the version. */
export function deleteVersion(version: string, force = false): Promise<void> {
  return apiFetch<void>(
    `/api/v1/versions/${encodeURIComponent(version)}${force ? '?force=true' : ''}`,
    { method: 'DELETE', timeoutMs: UPDATE_TIMEOUT_MS },
  );
}

// --- BaNaNaS online content -------------------------------------------------

export type BananasContentType = 'newgrf' | 'scenario';

export interface BananasEntry {
  contentId: number;
  type: string;
  /** The GRF ID of a NewGRF. */
  uniqueId: string;
  md5: string;
  name: string;
  version: string;
  description: string;
  /** Written by the content's author: untrusted. */
  url?: string;
  fileSize: number;
  dependencies: number[];
  tags: string[];
  installed: boolean;
}

export interface BananasSearchResult {
  items: BananasEntry[];
  total: number;
  updatedAt: string;
}

export interface BananasQuery {
  type: BananasContentType;
  q?: string;
  limit: number;
  offset: number;
  /** Reloads the catalog from the content service. */
  refresh?: boolean;
}

export interface BananasInstallRequest {
  contentId: number;
  type?: BananasContentType;
  includeDependencies?: boolean;
  serverId?: string;
}

export interface BananasInstallResult {
  installed?: LibraryNewGRF[];
  installedSaves?: SaveFile[];
  skipped: number;
}

/** The catalog or the content may have to be downloaded first. */
const BANANAS_TIMEOUT_MS = 120_000;

export function searchBananas(query: BananasQuery): Promise<BananasSearchResult> {
  const params = new URLSearchParams({
    type: query.type,
    limit: String(query.limit),
    offset: String(query.offset),
  });
  if (query.q) params.set('q', query.q);
  if (query.refresh) params.set('refresh', 'true');
  return apiFetch<BananasSearchResult>(`/api/v1/bananas?${params.toString()}`, {
    timeoutMs: BANANAS_TIMEOUT_MS,
  });
}

export function installBananas(request: BananasInstallRequest): Promise<BananasInstallResult> {
  return apiFetch<BananasInstallResult>('/api/v1/bananas/install', {
    method: 'POST',
    json: request,
    timeoutMs: BANANAS_TIMEOUT_MS,
  });
}

// --- Webhooks ---------------------------------------------------------------

export type WebhookFormat = 'generic' | 'discord' | 'slack';

export interface Webhook {
  id: string;
  name: string;
  url: string;
  hasSecret: boolean;
  format: WebhookFormat;
  events: string[];
  /** Empty means all servers. */
  serverId: string;
  enabled: boolean;
  /** HTTP status of the last delivery, `0` if none was received. */
  lastStatus: number;
  lastError: string;
  /** RFC 3339, or empty if never sent. */
  lastSentAt: string;
  createdAt: string;
  updatedAt: string;
}

export interface CreateWebhookRequest {
  name: string;
  url: string;
  secret?: string;
  format: WebhookFormat;
  events: string[];
  serverId?: string;
  enabled?: boolean;
}

/** Omitted fields are kept; an empty `secret` clears it. */
export type UpdateWebhookRequest = Partial<CreateWebhookRequest>;

export interface WebhookTestResult {
  ok: boolean;
  statusCode: number;
  error?: string;
  durationMs: number;
}

/** The manager waits for the receiver to answer. */
const WEBHOOK_TEST_TIMEOUT_MS = 30_000;

function webhookPath(id: string, suffix = ''): string {
  return `/api/v1/webhooks/${encodeURIComponent(id)}${suffix}`;
}

export function listWebhooks(): Promise<{ webhooks: Webhook[]; supportedEvents: string[] }> {
  return apiFetch<{ webhooks: Webhook[]; supportedEvents: string[] }>('/api/v1/webhooks');
}

export function createWebhook(request: CreateWebhookRequest): Promise<Webhook> {
  return apiFetch<Webhook>('/api/v1/webhooks', { method: 'POST', json: request });
}

export function updateWebhook(id: string, request: UpdateWebhookRequest): Promise<Webhook> {
  return apiFetch<Webhook>(webhookPath(id), { method: 'PATCH', json: request });
}

export function deleteWebhook(id: string): Promise<void> {
  return apiFetch<void>(webhookPath(id), { method: 'DELETE' });
}

export function testWebhook(id: string): Promise<WebhookTestResult> {
  return apiFetch<WebhookTestResult>(webhookPath(id, '/test'), {
    method: 'POST',
    timeoutMs: WEBHOOK_TEST_TIMEOUT_MS,
  });
}
