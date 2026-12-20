/** State of one server's guided settings: current values and staged edits. */
import { untrack } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';
import {
  getServerSettings,
  patchServerSettings,
  type Flavor,
  type PatchSettingsResult,
  type SettingDef,
  type SettingValue,
  type SettingsResponse,
} from './api';
import { errorMessage, isUnauthorized } from './errors';
import { servers } from './servers.svelte';
import { validateSetting, type DraftValue, type ValidationContext } from './settings-meta';
import { ws } from './ws.svelte';

export interface LiveError {
  id: string;
  label: string;
  message: string;
}

export interface SaveOutcome {
  result: PatchSettingsResult;
  /** Ids of the settings that were sent. */
  sent: string[];
}

function sameRecord(a: Record<string, unknown>, b: Record<string, unknown>): boolean {
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((key) => a[key] === b[key]);
}

/** Whether two answers differ in anything the form displays. */
function differs(a: SettingsResponse, b: SettingsResponse): boolean {
  return a.version !== b.version || !sameRecord(a.values, b.values) || !sameRecord(a.secretsSet, b.secretsSet);
}

export class SettingsSession {
  readonly serverId: string;
  /** Staged edits by setting id. A password staged as `''` is to be cleared. */
  readonly drafts = new SvelteMap<string, DraftValue>();

  #data = $state.raw<SettingsResponse | null>(null);
  /** A newer configuration held back so that it does not clobber the edits. */
  #incoming = $state.raw<SettingsResponse | null>(null);
  #loading = $state(false);
  #loadError = $state<string | null>(null);
  #saving = $state(false);
  #saveError = $state<string | null>(null);
  #liveErrors = $state.raw<readonly LiveError[]>([]);

  readonly #dirty = $derived((this.#data?.catalog ?? []).filter((def) => this.drafts.has(def.id)));
  readonly #invalidCount = $derived(
    this.#dirty.filter((def) => this.errorFor(def) !== undefined).length,
  );

  #generation = 0;
  /** A change was announced while saving. */
  #recheck = false;
  /** The version a reload was last requested for, so that a mismatch is not chased forever. */
  #versionChecked: string | null = null;

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  get data(): SettingsResponse | null {
    return this.#data;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get loadError(): string | null {
    return this.#loadError;
  }

  get saving(): boolean {
    return this.#saving;
  }

  get saveError(): string | null {
    return this.#saveError;
  }

  /** The build the catalog describes: vanilla until the first answer. */
  get flavor(): Flavor {
    return this.#data?.flavor ?? 'vanilla';
  }

  get liveErrors(): readonly LiveError[] {
    return this.#liveErrors;
  }

  /** Whether the configuration changed elsewhere while there are edits. */
  get outdated(): boolean {
    return this.#incoming !== null;
  }

  /** Edited settings, in catalog order. */
  get dirty(): readonly SettingDef[] {
    return this.#dirty;
  }

  get invalidCount(): number {
    return this.#invalidCount;
  }

  /** Follows configuration changes. Returns a function that stops doing so. */
  start(): () => void {
    return untrack(() => {
      const cleanups = [
        ws.on('server.config_changed', ({ serverId }) => {
          if (serverId === this.serverId) void this.refresh();
        }),
        // Changes may have been missed while the connection was down.
        ws.on('snapshot', () => void this.refresh()),
      ];
      void this.refresh();
      return () => {
        this.#generation += 1;
        for (const cleanup of cleanups) cleanup();
      };
    });
  }

  /**
   * The server may now have another version, such as after one was pinned. Reloads
   * once when the catalog on screen is not that version's.
   */
  syncVersion(version: string): void {
    untrack(() => {
      if (!this.#data || this.#data.version === version || this.#versionChecked === version) return;
      this.#versionChecked = version;
      void this.refresh();
    });
  }

  async refresh(): Promise<void> {
    if (untrack(() => this.#saving)) {
      this.#recheck = true;
      return;
    }
    const generation = ++this.#generation;
    this.#loading = true;
    try {
      const next = await getServerSettings(this.serverId);
      if (generation !== this.#generation) return;
      this.#loadError = null;
      untrack(() => {
        const current = this.#data;
        // Another version brings another catalog: there is nothing to hold back for.
        const keepEdits = current !== null && current.version === next.version && this.drafts.size > 0;
        if (keepEdits && differs(current, next)) this.#incoming = next;
        else this.#adopt(next);
      });
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#loadError = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  /** Drops the edits in favour of the latest configuration. */
  async reload(): Promise<void> {
    this.discard();
    await this.refresh();
  }

  /** The stored value of a setting; passwords are never disclosed. */
  baseValue(def: SettingDef): SettingValue {
    if (def.type === 'password') return '';
    return this.#data?.values[def.id] ?? def.default;
  }

  /** The staged value of a setting, or else the stored one. */
  value(def: SettingDef): DraftValue {
    const draft = this.drafts.get(def.id);
    return draft === undefined ? this.baseValue(def) : draft;
  }

  secretSet(id: string): boolean {
    return this.#data?.secretsSet[id] ?? false;
  }

  errorFor(def: SettingDef): string | undefined {
    const draft = this.drafts.get(def.id);
    return draft === undefined ? undefined : validateSetting(def, draft, this.#context());
  }

  /** What the cross-setting rules read: staged values first. */
  #context(): ValidationContext {
    return {
      flavor: this.flavor,
      lookup: (id) => {
        const draft = this.drafts.get(id);
        if (draft !== undefined) return draft;
        const def = this.#data?.catalog.find((candidate) => candidate.id === id);
        return def ? this.baseValue(def) : undefined;
      },
    };
  }

  set(def: SettingDef, value: DraftValue): void {
    if (value === this.baseValue(def)) this.drafts.delete(def.id);
    else this.drafts.set(def.id, value);
    if (def.id === 'economy.timekeeping_units' && value !== '1') {
      this.drafts.delete('economy.minutes_per_calendar_year');
    }
  }

  /** Stages the removal of a password. */
  clearSecret(def: SettingDef): void {
    this.drafts.set(def.id, '');
  }

  reset(id: string): void {
    this.drafts.delete(id);
    if (this.drafts.size === 0 && this.#incoming) this.#adopt(this.#incoming);
  }

  discard(): void {
    untrack(() => {
      this.drafts.clear();
      this.#saveError = null;
      if (this.#incoming) this.#adopt(this.#incoming);
    });
  }

  dismissLiveErrors(): void {
    this.#liveErrors = [];
  }

  /** Writes the edits. Resolves with `null` on failure, see {@link saveError}. */
  async save(): Promise<SaveOutcome | null> {
    if (this.#saving || this.#dirty.length === 0 || this.#invalidCount > 0) return null;
    const patch: Record<string, SettingValue> = {};
    for (const def of this.#dirty) {
      const draft = this.drafts.get(def.id);
      if (draft !== undefined && draft !== null) patch[def.id] = draft;
    }

    this.#saving = true;
    this.#saveError = null;
    this.#liveErrors = [];
    // Loads in flight may predate this change.
    this.#generation += 1;
    this.#loading = false;
    const since = servers.mark();
    try {
      const result = await patchServerSettings(this.serverId, patch);
      servers.upsert(result.server, since);
      this.drafts.clear();
      this.#adopt(result.settings);
      this.#liveErrors = Object.entries(result.liveErrors ?? {}).map(([id, message]) => ({
        id,
        label: result.settings.catalog.find((def) => def.id === id)?.label ?? id,
        message,
      }));
      return { result, sent: Object.keys(patch) };
    } catch (error) {
      if (!isUnauthorized(error)) this.#saveError = errorMessage(error);
      return null;
    } finally {
      this.#saving = false;
      if (this.#recheck) {
        this.#recheck = false;
        void this.refresh();
      }
    }
  }

  #adopt(next: SettingsResponse): void {
    this.#data = next;
    this.#incoming = null;
    this.#versionChecked = null;
    // An edit that now matches the stored value is no edit any more.
    untrack(() => {
      const known = new Set(next.catalog.map((def) => def.id));
      for (const id of [...this.drafts.keys()]) if (!known.has(id)) this.drafts.delete(id);
      for (const def of next.catalog) {
        if (def.type !== 'password' && this.drafts.get(def.id) === this.baseValue(def)) {
          this.drafts.delete(def.id);
        }
      }
    });
  }
}
