/**
 * Event-driven client for `/api/ws`, the single source of live UI state.
 *
 * Reactive properties are backed by runes. Public methods are wrapped in
 * `untrack`, so calling them from an `$effect` never makes that effect depend
 * on the client's internal state.
 */
import { untrack } from 'svelte';
import { t } from './i18n.svelte';

export type ConnectionState = 'connecting' | 'connected' | 'reconnecting' | 'disconnected';

export interface ServerMessage {
  type: string;
  serverId?: string;
  timestamp: string;
  data?: unknown;
}

export interface ClientMessage {
  type: string;
  serverId?: string;
  topics?: string[];
  data?: unknown;
}

export interface PongRecord {
  receivedAt: number;
  /** Timestamp reported by the backend, when present. */
  serverTimestamp: string | null;
  /** Round trip time, or `null` for an unsolicited pong. */
  latencyMs: number | null;
}

/** `in`: from the server, `out`: sent by us, `local`: client lifecycle notes. */
export type LogDirection = 'in' | 'out' | 'local';

export interface LogEntry {
  id: number;
  direction: LogDirection;
  type: string;
  serverId?: string;
  at: number;
  body: unknown;
}

export type MessageHandler = (message: ServerMessage) => void;

interface PendingPing {
  sentAt: number;
  timer: ReturnType<typeof setTimeout>;
  resolve: (latencyMs: number) => void;
  reject: (reason: Error) => void;
}

const BACKOFF_BASE_MS = 1_000;
const BACKOFF_MAX_MS = 15_000;
const CONNECT_TIMEOUT_MS = 10_000;
const PING_TIMEOUT_MS = 5_000;
export const EVENT_LOG_LIMIT = 200;

function backoffDelay(attempt: number): number {
  return Math.min(BACKOFF_BASE_MS * 2 ** (attempt - 1), BACKOFF_MAX_MS);
}

export function socketUrl(): string {
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${protocol}//${window.location.host}/api/ws`;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function stringField(data: unknown, key: string): string | null {
  if (!isRecord(data)) return null;
  const value = data[key];
  return typeof value === 'string' ? value : null;
}

function isServerMessage(value: unknown): value is ServerMessage {
  return (
    isRecord(value) &&
    typeof value.type === 'string' &&
    typeof value.timestamp === 'string' &&
    (value.serverId === undefined || typeof value.serverId === 'string')
  );
}

export class WsClient {
  #status = $state<ConnectionState>('disconnected');
  #serverVersion = $state<string | null>(null);
  #serverTime = $state<string | null>(null);
  #lastEventAt = $state<number | null>(null);
  #latencyMs = $state<number | null>(null);
  #lastPong = $state.raw<PongRecord | null>(null);
  #reconnectAttempt = $state(0);
  #retryDelayMs = $state<number | null>(null);
  #events = $state.raw<readonly LogEntry[]>([]);
  #isConnected = $derived(this.#status === 'connected');

  #socket: WebSocket | null = null;
  #wanted = false;
  #reconnectTimer: ReturnType<typeof setTimeout> | undefined;
  #connectTimer: ReturnType<typeof setTimeout> | undefined;
  #nextEntryId = 1;
  #pendingPings: PendingPing[] = [];
  readonly #subscriptions = new Map<string, Set<string>>();
  readonly #listeners = new Map<string, Set<MessageHandler>>();

  get status(): ConnectionState {
    return this.#status;
  }

  get isConnected(): boolean {
    return this.#isConnected;
  }

  /** Backend version announced by the last `system.hello`. */
  get serverVersion(): string | null {
    return this.#serverVersion;
  }

  get serverTime(): string | null {
    return this.#serverTime;
  }

  get lastEventAt(): number | null {
    return this.#lastEventAt;
  }

  get latencyMs(): number | null {
    return this.#latencyMs;
  }

  get lastPong(): PongRecord | null {
    return this.#lastPong;
  }

  /** Number of reconnection attempts since the last successful handshake. */
  get reconnectAttempt(): number {
    return this.#reconnectAttempt;
  }

  /** Backoff delay of the scheduled reconnection, if one is pending. */
  get retryDelayMs(): number | null {
    return this.#retryDelayMs;
  }

  /** Most recent traffic, newest first, capped at {@link EVENT_LOG_LIMIT}. */
  get events(): readonly LogEntry[] {
    return this.#events;
  }

  /** Opens the connection and keeps it open until {@link disconnect}. */
  connect(): void {
    untrack(() => {
      if (this.#wanted) return;
      this.#wanted = true;
      this.#reconnectAttempt = 0;
      window.addEventListener('online', this.#retryNow);
      document.addEventListener('visibilitychange', this.#retryWhenVisible);
      this.#open();
    });
  }

  disconnect(): void {
    untrack(() => {
      if (!this.#wanted) return;
      this.#wanted = false;
      window.removeEventListener('online', this.#retryNow);
      document.removeEventListener('visibilitychange', this.#retryWhenVisible);
      this.#clearReconnectTimer();
      const detail = t('Disconnected by client');
      this.#releaseSocket(detail);
      this.#reconnectAttempt = 0;
      this.#status = 'disconnected';
      this.#record('local', 'ws.disconnected', { detail });
    });
  }

  /** Sends a message if the socket is open. Messages are never queued. */
  send(message: ClientMessage): boolean {
    return untrack(() => {
      if (this.#socket?.readyState !== WebSocket.OPEN) return false;
      this.#socket.send(JSON.stringify(message));
      this.#record('out', message.type, message, message.serverId);
      return true;
    });
  }

  /**
   * Resolves with the round trip time of a `ping`. A missing `pong` means the
   * connection is stale, so it is dropped and re-established.
   */
  ping(timeoutMs: number = PING_TIMEOUT_MS): Promise<number> {
    return untrack(
      () =>
        new Promise<number>((resolve, reject) => {
          const socket = this.#socket;
          const sentAt = performance.now();
          if (!socket || !this.send({ type: 'ping' })) {
            reject(new Error(t('WebSocket is not connected')));
            return;
          }
          const timer = setTimeout(() => this.#connectionLost(socket, t('Ping timed out')), timeoutMs);
          // The protocol has no correlation id; pongs arrive in ping order.
          this.#pendingPings.push({ sentAt, timer, resolve, reject });
        }),
    );
  }

  /** Subscribes to server topics. Subscriptions survive reconnections. */
  subscribe(serverId: string, topics: readonly string[]): void {
    untrack(() => {
      if (topics.length === 0) return;
      const active = this.#subscriptions.get(serverId) ?? new Set<string>();
      for (const topic of topics) active.add(topic);
      this.#subscriptions.set(serverId, active);
      this.send({ type: 'subscribe', serverId, topics: [...topics] });
    });
  }

  unsubscribe(serverId: string, topics: readonly string[]): void {
    untrack(() => {
      if (topics.length === 0) return;
      const active = this.#subscriptions.get(serverId);
      if (!active) return;
      for (const topic of topics) active.delete(topic);
      if (active.size === 0) this.#subscriptions.delete(serverId);
      this.send({ type: 'unsubscribe', serverId, topics: [...topics] });
    });
  }

  /**
   * Registers a handler for a server event type, or `*` for every event.
   * Returns a function that removes the handler.
   */
  on(eventType: string, handler: MessageHandler): () => void {
    const handlers = this.#listeners.get(eventType) ?? new Set<MessageHandler>();
    handlers.add(handler);
    this.#listeners.set(eventType, handlers);
    return () => {
      handlers.delete(handler);
    };
  }

  clearEvents(): void {
    this.#events = [];
  }

  #open(): void {
    this.#clearReconnectTimer();
    this.#status = this.#reconnectAttempt === 0 ? 'connecting' : 'reconnecting';

    let socket: WebSocket;
    try {
      socket = new WebSocket(socketUrl());
    } catch (error) {
      this.#record('local', 'ws.error', { detail: String(error) });
      this.#scheduleReconnect();
      return;
    }
    this.#socket = socket;
    this.#connectTimer = setTimeout(
      () => this.#connectionLost(socket, t('Connection attempt timed out')),
      CONNECT_TIMEOUT_MS,
    );

    socket.onopen = () => {
      clearTimeout(this.#connectTimer);
      this.#status = 'connected';
      this.#record('local', 'ws.connected', { detail: socket.url });
      for (const [serverId, topics] of this.#subscriptions) {
        this.send({ type: 'subscribe', serverId, topics: [...topics] });
      }
      // Measure latency once per connection; failures are handled by ping().
      this.ping().catch(() => undefined);
    };
    socket.onmessage = (event: MessageEvent<unknown>) => this.#receive(event.data);
    socket.onclose = (event) => {
      const { code, reason } = event;
      this.#connectionLost(
        socket,
        reason
          ? t('Connection closed (code {code}: {reason})', { code, reason })
          : t('Connection closed (code {code})', { code }),
      );
    };
  }

  #connectionLost(socket: WebSocket, detail: string): void {
    if (socket !== this.#socket) return;
    this.#releaseSocket(detail);
    this.#record('local', 'ws.closed', { detail });
    if (this.#wanted) this.#scheduleReconnect();
  }

  /** Detaches and closes the current socket, failing any ping in flight. */
  #releaseSocket(reason: string): void {
    clearTimeout(this.#connectTimer);
    const socket = this.#socket;
    this.#socket = null;
    if (socket) {
      socket.onopen = null;
      socket.onmessage = null;
      socket.onclose = null;
      socket.close(1000);
    }
    this.#latencyMs = null;
    for (const pending of this.#pendingPings.splice(0)) {
      clearTimeout(pending.timer);
      pending.reject(new Error(reason));
    }
  }

  #scheduleReconnect(): void {
    this.#reconnectAttempt += 1;
    const delay = backoffDelay(this.#reconnectAttempt);
    this.#retryDelayMs = delay;
    this.#status = 'reconnecting';
    this.#reconnectTimer = setTimeout(() => this.#open(), delay);
  }

  #clearReconnectTimer(): void {
    clearTimeout(this.#reconnectTimer);
    this.#reconnectTimer = undefined;
    this.#retryDelayMs = null;
  }

  /** Skips the remaining backoff when the browser signals it is worth retrying. */
  readonly #retryNow = (): void => {
    if (this.#wanted && this.#reconnectTimer !== undefined) this.#open();
  };

  readonly #retryWhenVisible = (): void => {
    if (document.visibilityState === 'visible') this.#retryNow();
  };

  #receive(raw: unknown): void {
    let message: unknown;
    try {
      message = typeof raw === 'string' ? (JSON.parse(raw) as unknown) : undefined;
    } catch {
      message = undefined;
    }
    if (!isServerMessage(message)) {
      this.#record('local', 'ws.invalid_message', { detail: t('Ignored a malformed message'), raw });
      return;
    }

    const now = Date.now();
    this.#lastEventAt = now;
    this.#record('in', message.type, message, message.serverId);

    if (message.type === 'system.hello') {
      // Only a completed handshake resets the backoff.
      this.#reconnectAttempt = 0;
      this.#serverVersion = stringField(message.data, 'version');
      this.#serverTime = stringField(message.data, 'serverTime');
    } else if (message.type === 'pong') {
      this.#receivePong(message, now);
    }

    this.#emit(message);
  }

  #receivePong(message: ServerMessage, receivedAt: number): void {
    const pending = this.#pendingPings.shift();
    const latencyMs = pending ? performance.now() - pending.sentAt : null;
    this.#lastPong = {
      receivedAt,
      serverTimestamp: stringField(message.data, 'timestamp'),
      latencyMs,
    };
    if (pending && latencyMs !== null) {
      clearTimeout(pending.timer);
      this.#latencyMs = latencyMs;
      pending.resolve(latencyMs);
    }
  }

  #emit(message: ServerMessage): void {
    for (const key of [message.type, '*']) {
      for (const handler of this.#listeners.get(key) ?? []) {
        try {
          handler(message);
        } catch (error) {
          console.error(`WebSocket handler for "${key}" failed`, error);
        }
      }
    }
  }

  #record(direction: LogDirection, type: string, body: unknown, serverId?: string): void {
    const entry: LogEntry = {
      id: this.#nextEntryId++,
      direction,
      type,
      serverId: serverId || undefined,
      at: Date.now(),
      body,
    };
    this.#events = [entry, ...this.#events.slice(0, EVENT_LOG_LIMIT - 1)];
  }
}

export const ws = new WsClient();

import.meta.hot?.dispose(() => ws.disconnect());
