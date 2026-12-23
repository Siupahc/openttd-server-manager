import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { EVENT_LOG_LIMIT, WsClient, socketUrl } from './ws.svelte';

class FakeWebSocket {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSING = 2;
  static readonly CLOSED = 3;
  static instances: FakeWebSocket[] = [];

  readyState = FakeWebSocket.CONNECTING;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number; reason: string }) => void) | null = null;
  readonly sent: string[] = [];
  readonly closeCodes: number[] = [];

  constructor(readonly url: string) {
    FakeWebSocket.instances.push(this);
  }

  send(data: string): void {
    this.sent.push(data);
  }

  close(code = 1000): void {
    this.closeCodes.push(code);
    this.readyState = FakeWebSocket.CLOSED;
  }

  open(): void {
    this.readyState = FakeWebSocket.OPEN;
    this.onopen?.();
  }

  receiveRaw(data: unknown): void {
    this.onmessage?.({ data });
  }

  receive(type: string, data?: unknown, serverId?: string): void {
    this.receiveRaw(JSON.stringify({ type, serverId, timestamp: '2026-01-01T00:00:00Z', data }));
  }

  drop(code = 1006, reason = ''): void {
    this.readyState = FakeWebSocket.CLOSED;
    this.onclose?.({ code, reason });
  }

  get messages(): { type: string; serverId?: string; topics?: string[] }[] {
    return this.sent.map((raw) => JSON.parse(raw) as { type: string; serverId?: string; topics?: string[] });
  }
}

const sockets = FakeWebSocket.instances;

function lastSocket(): FakeWebSocket {
  const socket = sockets.at(-1);
  if (!socket) throw new Error('no socket');
  return socket;
}

/** Opens the socket, completes the handshake and answers the automatic ping. */
function handshake(socket: FakeWebSocket = lastSocket()): void {
  socket.open();
  socket.receive('system.hello', { version: '1.2.3', serverTime: '2026-01-01T00:00:00Z' });
  socket.receive('pong', { timestamp: '2026-01-01T00:00:01Z' });
}

describe('WsClient', () => {
  let client: WsClient;

  beforeEach(() => {
    vi.useFakeTimers();
    sockets.length = 0;
    vi.stubGlobal('WebSocket', FakeWebSocket);
    client = new WsClient();
  });

  afterEach(() => {
    client.disconnect();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('goes through connecting, connected and disconnected', () => {
    expect(client.status).toBe('disconnected');
    client.connect();
    client.connect();
    expect(sockets).toHaveLength(1);
    expect(lastSocket().url).toBe(socketUrl());
    expect(client.status).toBe('connecting');
    expect(client.isConnected).toBe(false);

    handshake();
    expect(client.status).toBe('connected');
    expect(client.isConnected).toBe(true);
    expect(client.serverVersion).toBe('1.2.3');
    expect(client.serverTime).toBe('2026-01-01T00:00:00Z');

    const socket = lastSocket();
    client.disconnect();
    expect(client.status).toBe('disconnected');
    expect(socket.closeCodes).toEqual([1000]);
    expect(socket.onmessage).toBeNull();
    vi.advanceTimersByTime(60_000);
    expect(sockets).toHaveLength(1);
  });

  it('does not queue messages while disconnected', () => {
    expect(client.send({ type: 'chat.send' })).toBe(false);
    client.connect();
    expect(client.send({ type: 'chat.send' })).toBe(false);
    handshake();
    expect(lastSocket().messages.map((message) => message.type)).toEqual(['ping']);
  });

  it('backs off exponentially up to 15 s', () => {
    client.connect();
    for (const delay of [1_000, 2_000, 4_000, 8_000, 15_000, 15_000]) {
      const count = sockets.length;
      lastSocket().drop();
      expect(client.status).toBe('reconnecting');
      expect(client.retryDelayMs).toBe(delay);
      vi.advanceTimersByTime(delay - 1);
      expect(sockets).toHaveLength(count);
      vi.advanceTimersByTime(1);
      expect(sockets).toHaveLength(count + 1);
      expect(client.retryDelayMs).toBeNull();
    }
    expect(client.reconnectAttempt).toBe(6);
  });

  it('keeps backing off when the socket only opens, and resets on system.hello', () => {
    client.connect();
    lastSocket().drop();
    vi.advanceTimersByTime(1_000);

    lastSocket().open();
    expect(client.reconnectAttempt).toBe(1);
    lastSocket().drop();
    expect(client.retryDelayMs).toBe(2_000);
    vi.advanceTimersByTime(2_000);

    lastSocket().open();
    lastSocket().receive('system.hello', {});
    expect(client.reconnectAttempt).toBe(0);
    lastSocket().drop();
    expect(client.retryDelayMs).toBe(1_000);
  });

  it('gives up on a connection attempt after 10 s', () => {
    client.connect();
    const socket = lastSocket();
    vi.advanceTimersByTime(10_000);
    expect(socket.closeCodes).toEqual([1000]);
    expect(client.status).toBe('reconnecting');
    expect(client.retryDelayMs).toBe(1_000);
  });

  it('schedules a retry when the WebSocket constructor throws', () => {
    vi.stubGlobal(
      'WebSocket',
      class {
        constructor() {
          throw new Error('blocked');
        }
      },
    );
    client.connect();
    expect(client.status).toBe('reconnecting');
    expect(client.retryDelayMs).toBe(1_000);
    expect(client.events[0]?.type).toBe('ws.error');
  });

  it('resubscribes the remaining topics after a reconnection', () => {
    client.subscribe('a', ['logs', 'metrics']);
    client.subscribe('b', ['console']);
    client.subscribe('c', []);
    client.connect();
    handshake();
    client.unsubscribe('a', ['metrics']);
    client.unsubscribe('b', ['console']);

    lastSocket().drop();
    vi.advanceTimersByTime(1_000);
    lastSocket().open();

    expect(lastSocket().messages.filter((message) => message.type === 'subscribe')).toEqual([
      { type: 'subscribe', serverId: 'a', topics: ['logs'] },
    ]);
  });

  it('matches pongs to pings in FIFO order and measures latency', async () => {
    client.connect();
    handshake();

    const first = client.ping();
    vi.advanceTimersByTime(30);
    const second = client.ping();
    vi.advanceTimersByTime(20);
    lastSocket().receive('pong');
    await expect(first).resolves.toBe(50);
    vi.advanceTimersByTime(5);
    lastSocket().receive('pong', { timestamp: 't' });
    await expect(second).resolves.toBe(25);
    expect(client.latencyMs).toBe(25);
    expect(client.lastPong).toMatchObject({ serverTimestamp: 't', latencyMs: 25 });

    lastSocket().receive('pong');
    expect(client.lastPong?.latencyMs).toBeNull();
    expect(client.latencyMs).toBe(25);
  });

  it('drops the socket when a ping times out', async () => {
    client.connect();
    handshake();
    const socket = lastSocket();
    const result = expect(client.ping()).rejects.toThrow('Ping timed out');
    vi.advanceTimersByTime(5_000);
    await result;
    expect(socket.closeCodes).toEqual([1000]);
    expect(client.status).toBe('reconnecting');
    expect(client.latencyMs).toBeNull();
  });

  it('rejects pings when disconnected, before or during the ping', async () => {
    await expect(client.ping()).rejects.toThrow('not connected');
    client.connect();
    handshake();
    const result = expect(client.ping()).rejects.toThrow('Disconnected by client');
    client.disconnect();
    await result;
  });

  it('ignores malformed messages and survives a throwing handler', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const received: string[] = [];
    client.on('*', ({ type }) => received.push(type));
    client.on('boom', () => {
      throw new Error('handler');
    });
    client.connect();
    handshake();
    received.length = 0;

    const malformed: unknown[] = ['{', 'null', '[]', '{"type":1,"timestamp":"t"}', '{"type":"x"}',
      '{"type":"x","timestamp":"t","serverId":4}', new ArrayBuffer(1)];
    for (const raw of malformed) {
      lastSocket().receiveRaw(raw);
      expect(client.events[0]?.type).toBe('ws.invalid_message');
    }
    expect(received).toEqual([]);
    expect(client.status).toBe('connected');

    lastSocket().receive('boom');
    expect(received).toEqual(['boom']);
    expect(error).toHaveBeenCalledOnce();
  });

  it('stops calling a removed listener', () => {
    const handler = vi.fn();
    const off = client.on('system.hello', handler);
    client.connect();
    handshake();
    off();
    lastSocket().receive('system.hello', {});
    expect(handler).toHaveBeenCalledOnce();
  });

  it.each([
    ['online', () => window.dispatchEvent(new Event('online'))],
    ['visibilitychange', () => document.dispatchEvent(new Event('visibilitychange'))],
  ])('retries at once on %s during the backoff only', (_name, fire) => {
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    client.connect();
    handshake();
    fire();
    expect(sockets).toHaveLength(1);

    lastSocket().drop();
    fire();
    expect(sockets).toHaveLength(2);
    expect(client.retryDelayMs).toBeNull();
    // The cancelled backoff timer must not open a third socket.
    vi.advanceTimersByTime(1_000);
    expect(sockets).toHaveLength(2);

    client.disconnect();
    fire();
    expect(sockets).toHaveLength(2);
  });

  it('does not retry when the page becomes hidden', () => {
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    client.connect();
    lastSocket().drop();
    document.dispatchEvent(new Event('visibilitychange'));
    expect(sockets).toHaveLength(1);
  });

  it('caps the event log, newest first', () => {
    client.connect();
    handshake();
    for (let index = 0; index < EVENT_LOG_LIMIT + 10; index++) lastSocket().receive(`event.${index}`);
    expect(client.events).toHaveLength(EVENT_LOG_LIMIT);
    expect(client.events[0]?.type).toBe(`event.${EVENT_LOG_LIMIT + 9}`);
    expect(client.events.at(-1)?.type).toBe('event.10');
    client.clearEvents();
    expect(client.events).toEqual([]);
  });
});
