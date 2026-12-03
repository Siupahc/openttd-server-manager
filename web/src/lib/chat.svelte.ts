/**
 * Live chat of one server: the buffered history is fetched once, then kept
 * current by `server.chat`. It is fetched again after a reconnection, as
 * messages may have been missed. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import { getChat, sendChat, type ChatMessage, type SendChatRequest } from './api';
import { errorMessage, isUnauthorized } from './errors';
import { ws } from './ws.svelte';

export const MAX_CHAT_BYTES = 899;
const BUFFER_LIMIT = 500;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isChatMessage(value: unknown): value is ChatMessage {
  return (
    isRecord(value) &&
    typeof value.id === 'number' &&
    typeof value.timestamp === 'string' &&
    (value.scope === 'broadcast' ||
      value.scope === 'company' ||
      value.scope === 'client' ||
      value.scope === 'server') &&
    (value.senderType === 'player' || value.senderType === 'admin' || value.senderType === 'system') &&
    typeof value.senderName === 'string' &&
    typeof value.message === 'string'
  );
}

/**
 * Merges messages into a buffer sorted by id, ignoring duplicates. A message
 * that is newer than the last one without having a higher id means the manager
 * restarted its numbering, so the old buffer is dropped.
 */
function mergeMessages(
  buffer: readonly ChatMessage[],
  incoming: readonly ChatMessage[],
): ChatMessage[] {
  let merged = buffer.slice();
  for (const message of incoming) {
    const last = merged.at(-1);
    if (!last || message.id > last.id) {
      merged.push(message);
      continue;
    }
    const at = merged.findIndex((candidate) => candidate.id >= message.id);
    const same = merged[at]?.id === message.id;
    if (same && merged[at].timestamp === message.timestamp) continue;
    if (Date.parse(message.timestamp) > Date.parse(last.timestamp)) merged = [message];
    else if (!same) merged.splice(at, 0, message);
  }
  return merged.length > BUFFER_LIMIT ? merged.slice(-BUFFER_LIMIT) : merged;
}

export class ChatSession {
  readonly serverId: string;

  #messages = $state.raw<readonly ChatMessage[] | null>(null);
  #loading = $state(false);
  #error = $state<string | null>(null);
  #unread = $state(0);
  #viewing = false;
  #generation = 0;
  /** Pushed while a load is in flight; replayed over its answer. */
  #arrivals: ChatMessage[] = [];

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  /** Oldest first, `null` until something is known. */
  get messages(): readonly ChatMessage[] | null {
    return this.#messages;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get error(): string | null {
    return this.#error;
  }

  /** Player messages that arrived while the chat was not on screen. */
  get unread(): number {
    return this.#unread;
  }

  setViewing(viewing: boolean): void {
    this.#viewing = viewing;
    if (viewing) this.#unread = 0;
  }

  /** Loads the history and follows the chat. Returns a cleanup function. */
  start(): () => void {
    return untrack(() => {
      const cleanups = [
        ws.on('server.chat', ({ serverId, data }) => {
          if (serverId !== this.serverId || !isChatMessage(data)) return;
          if (this.#add(data) && data.senderType === 'player' && !this.#viewing) this.#unread += 1;
        }),
        ws.on('snapshot', () => void this.load()),
      ];
      void this.load();
      return () => {
        this.#generation += 1;
        for (const cleanup of cleanups) cleanup();
      };
    });
  }

  async load(): Promise<void> {
    const generation = ++this.#generation;
    this.#arrivals = [];
    this.#loading = true;
    try {
      const { messages } = await getChat(this.serverId);
      if (generation !== this.#generation) return;
      // The answer replaces the buffer: the manager may have restarted.
      this.#messages = mergeMessages((messages ?? []).filter(isChatMessage), this.#arrivals);
      this.#error = null;
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  /** Throws {@link import('./api').ApiError}. */
  async send(request: SendChatRequest): Promise<void> {
    const message = await sendChat(this.serverId, request);
    this.#add(message);
  }

  /** Returns whether the message was not known yet. */
  #add(message: ChatMessage): boolean {
    return untrack(() => {
      if (this.#loading) this.#arrivals.push(message);
      const current = this.#messages;
      const known = current?.some(
        (candidate) => candidate.id === message.id && candidate.timestamp === message.timestamp,
      );
      if (known) return false;
      this.#messages = mergeMessages(current ?? [], [message]);
      return true;
    });
  }
}
