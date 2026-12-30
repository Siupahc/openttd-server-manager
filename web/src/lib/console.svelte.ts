/** State of one server's live terminal: history, stream and commands. */
import { untrack } from 'svelte';
import { ApiError, getServerLogs, type LogEntry } from './api';
import { utf8Length } from './format';
import { t } from './i18n.svelte';
import { ws, type ServerMessage } from './ws.svelte';

const TOPICS = ['logs', 'console', 'metrics'] as const;
const BUFFER_LIMIT = 2_000;
const RESULT_TIMEOUT_MS = 30_000;
const HISTORY_LIMIT = 100;
/** OpenTTD's maximum remote console command length. */
export const MAX_COMMAND_BYTES = 499;

/** Typed commands per server, kept while the user stays signed in. */
const commandHistory = new Map<string, string[]>();

export function clearCommandHistory(): void {
  commandHistory.clear();
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isLogEntry(value: unknown): value is LogEntry {
  return (
    isRecord(value) &&
    typeof value.id === 'number' &&
    typeof value.timestamp === 'string' &&
    typeof value.source === 'string' &&
    typeof value.line === 'string'
  );
}

/**
 * Merges entries into a buffer sorted by id, ignoring duplicates.
 *
 * Within one run of the manager, ids and timestamps grow together. An entry
 * that is newer than the last buffered one without having a higher id therefore
 * means the manager restarted its numbering: the old buffer is dropped.
 */
export function mergeEntries(
  buffer: readonly LogEntry[],
  incoming: readonly LogEntry[],
): LogEntry[] {
  let merged = buffer.slice();
  for (const entry of incoming) {
    const last = merged.at(-1);
    if (!last || entry.id > last.id) {
      merged.push(entry);
      continue;
    }
    if (Date.parse(entry.timestamp) > Date.parse(last.timestamp)) {
      merged = [entry];
      continue;
    }
    let low = 0;
    let high = merged.length;
    while (low < high) {
      const middle = (low + high) >> 1;
      if (merged[middle].id < entry.id) low = middle + 1;
      else high = middle;
    }
    if (merged[low]?.id !== entry.id) merged.splice(low, 0, entry);
  }
  return merged.length > BUFFER_LIMIT ? merged.slice(-BUFFER_LIMIT) : merged;
}

let requestCounter = 0;

/** `crypto.randomUUID` is unavailable on plain HTTP, hence this. */
function nextRequestId(): string {
  requestCounter += 1;
  return `cmd-${Date.now().toString(36)}-${requestCounter}-${Math.random().toString(36).slice(2, 8)}`;
}

export type HistoryStatus = 'loading' | 'ready' | 'error';

export class ConsoleSession {
  readonly serverId: string;

  #buffer = $state.raw<readonly LogEntry[]>([]);
  #cleared = $state.raw<{ id: number; time: number } | null>(null);
  #historyStatus = $state<HistoryStatus>('loading');
  #historyError = $state<string | null>(null);
  #pendingCommand = $state<string | null>(null);
  #commandError = $state<string | null>(null);

  readonly #entries = $derived.by(() => {
    const cleared = this.#cleared;
    if (!cleared) return this.#buffer;
    // Both conditions, so that a restarted numbering is not hidden.
    return this.#buffer.filter(
      (entry) => entry.id > cleared.id || Date.parse(entry.timestamp) > cleared.time,
    );
  });

  #requestId: string | null = null;
  #resultTimer: ReturnType<typeof setTimeout> | undefined;
  #generation = 0;
  /** Position while browsing the command history, `null` when editing the draft. */
  #cursor: number | null = null;
  #draft = '';

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  /** Entries to display, oldest first. */
  get entries(): readonly LogEntry[] {
    return this.#entries;
  }

  get historyStatus(): HistoryStatus {
    return this.#historyStatus;
  }

  get historyError(): string | null {
    return this.#historyError;
  }

  /** The command awaiting its result, if any. */
  get pendingCommand(): string | null {
    return this.#pendingCommand;
  }

  get commandError(): string | null {
    return this.#commandError;
  }

  /** Subscribes to the live stream. Returns a function that tears it down. */
  start(): () => void {
    return untrack(() => {
      const receive = ({ serverId, data }: ServerMessage): void => {
        if (serverId === this.serverId && isLogEntry(data)) {
          this.#buffer = mergeEntries(this.#buffer, [data]);
        }
      };
      const cleanups = [
        ws.on('server.log', receive),
        ws.on('server.console', receive),
        ws.on('server.rcon_result', ({ serverId, data }) => {
          if (serverId !== this.serverId || !isRecord(data)) return;
          if (this.#requestId === null || data.requestId !== this.#requestId) return;
          this.#settle(typeof data.error === 'string' && data.error ? data.error : null);
        }),
        // Lines may have been missed while the connection was down.
        ws.on('system.hello', () => void this.loadHistory()),
      ];
      ws.subscribe(this.serverId, TOPICS);
      void this.loadHistory();
      return () => {
        this.#generation += 1;
        clearTimeout(this.#resultTimer);
        for (const cleanup of cleanups) cleanup();
        ws.unsubscribe(this.serverId, TOPICS);
      };
    });
  }

  async loadHistory(): Promise<void> {
    const generation = ++this.#generation;
    // The pong proves that the subscription sent before it is active, so no
    // line can fall between the history and the live stream.
    if (untrack(() => ws.isConnected)) await ws.ping().catch(() => undefined);
    if (generation !== this.#generation) return;
    try {
      const { entries } = await getServerLogs(this.serverId);
      if (generation !== this.#generation) return;
      this.#buffer = mergeEntries(
        untrack(() => this.#buffer),
        (entries ?? []).filter(isLogEntry),
      );
      this.#historyStatus = 'ready';
      this.#historyError = null;
    } catch (error) {
      if (generation !== this.#generation) return;
      this.#historyStatus = 'error';
      this.#historyError = error instanceof ApiError ? error.message : String(error);
    }
  }

  /** Empties the local view; the manager keeps its history. */
  clear(): void {
    const last = this.#buffer.at(-1);
    if (last) this.#cleared = { id: last.id, time: Date.parse(last.timestamp) };
  }

  /** Sends a console command. Returns `false` if it was not sent. */
  send(input: string): boolean {
    return untrack(() => {
      const command = input.trim();
      if (!command || this.#pendingCommand !== null) return false;
      if (utf8Length(command) > MAX_COMMAND_BYTES) {
        this.#commandError = t('Commands are limited to {limit} bytes.', { limit: MAX_COMMAND_BYTES });
        return false;
      }
      const requestId = nextRequestId();
      const sent = ws.send({
        type: 'console.command',
        serverId: this.serverId,
        data: { command, requestId },
      });
      if (!sent) {
        this.#commandError = t('Not connected to the manager.');
        return false;
      }
      this.#requestId = requestId;
      this.#pendingCommand = command;
      this.#commandError = null;
      this.#resultTimer = setTimeout(
        () => this.#settle(t('No result received for “{command}”.', { command })),
        RESULT_TIMEOUT_MS,
      );
      this.#remember(command);
      return true;
    });
  }

  /** Gives up on a pending result, which a new connection will never deliver. */
  connectionLost(): void {
    untrack(() => {
      if (this.#pendingCommand !== null) {
        this.#settle(t('Connection lost before the command result arrived.'));
      }
    });
  }

  dismissError(): void {
    this.#commandError = null;
  }

  /** Older command for the input, or `null` to leave it unchanged. */
  previousCommand(current: string): string | null {
    const history = commandHistory.get(this.serverId) ?? [];
    if (history.length === 0) return null;
    if (this.#cursor === null) {
      this.#draft = current;
      this.#cursor = history.length - 1;
    } else {
      this.#cursor = Math.max(0, this.#cursor - 1);
    }
    return history[this.#cursor] ?? null;
  }

  /** Newer command, ending with the draft; `null` to leave the input unchanged. */
  nextCommand(): string | null {
    if (this.#cursor === null) return null;
    const history = commandHistory.get(this.serverId) ?? [];
    if (this.#cursor + 1 < history.length) {
      this.#cursor += 1;
      return history[this.#cursor] ?? null;
    }
    this.#cursor = null;
    return this.#draft;
  }

  /** Leaves history browsing, for instance once the user edits the input. */
  resetCursor(): void {
    this.#cursor = null;
  }

  #remember(command: string): void {
    const history = commandHistory.get(this.serverId) ?? [];
    if (history.at(-1) !== command) history.push(command);
    commandHistory.set(this.serverId, history.slice(-HISTORY_LIMIT));
    this.#cursor = null;
    this.#draft = '';
  }

  #settle(error: string | null): void {
    clearTimeout(this.#resultTimer);
    this.#requestId = null;
    this.#pendingCommand = null;
    this.#commandError = error;
  }
}
