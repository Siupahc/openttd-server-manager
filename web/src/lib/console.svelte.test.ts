import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, getServerLogs, type LogEntry } from './api';
import { ConsoleSession, MAX_COMMAND_BYTES, clearCommandHistory } from './console.svelte';
import { ws } from './ws.svelte';

vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  getServerLogs: vi.fn(),
}));

const getLogs = vi.mocked(getServerLogs);

interface Sent {
  type: string;
  serverId?: string;
  topics?: string[];
  data?: { command: string; requestId: string };
}

class FakeWebSocket {
  static readonly OPEN = 1;
  static latest: FakeWebSocket | null = null;

  readyState = 0;
  url = '';
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  readonly sent: Sent[] = [];

  constructor() {
    FakeWebSocket.latest = this;
  }

  send(data: string): void {
    this.sent.push(JSON.parse(data) as Sent);
  }

  close(): void {
    this.readyState = 3;
  }
}

function socket(): FakeWebSocket {
  if (!FakeWebSocket.latest) throw new Error('no socket');
  return FakeWebSocket.latest;
}

function emit(type: string, data?: unknown, serverId = 'srv'): void {
  socket().onmessage?.({
    data: JSON.stringify({ type, serverId, timestamp: '2026-01-01T00:00:00Z', data }),
  });
}

function entry(id: number, second = id): LogEntry {
  return {
    id,
    timestamp: new Date(Date.UTC(2026, 0, 1, 0, 0, second)).toISOString(),
    source: 'stdout',
    origin: '',
    line: `line ${id}`,
  };
}

const flush = (): Promise<unknown> => vi.advanceTimersByTimeAsync(0);

describe('ConsoleSession', () => {
  let session: ConsoleSession;
  let stop: () => void;
  const ids = (): number[] => session.entries.map((item) => item.id);

  beforeEach(async () => {
    vi.useFakeTimers();
    vi.stubGlobal('WebSocket', FakeWebSocket);
    getLogs.mockReset().mockResolvedValue({ entries: [entry(1), entry(2)] });
    ws.connect();
    socket().readyState = FakeWebSocket.OPEN;
    socket().onopen?.();
    emit('system.hello', {});
    emit('pong');
    session = new ConsoleSession('srv');
    stop = session.start();
  });

  afterEach(() => {
    stop();
    ws.disconnect();
    ws.clearEvents();
    clearCommandHistory();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  /** Answers the ping which precedes the history request. */
  async function ready(): Promise<void> {
    emit('pong');
    await flush();
  }

  function lastRequestId(): string {
    const id = socket().sent.findLast((message) => message.type === 'console.command')?.data?.requestId;
    if (!id) throw new Error('no command sent');
    return id;
  }

  const result = (requestId: string, error?: string): void => emit('server.rcon_result', { requestId, error });

  it('subscribes, then loads the history once the pong arrives', async () => {
    expect(socket().sent).toContainEqual({
      type: 'subscribe',
      serverId: 'srv',
      topics: ['logs', 'console', 'metrics'],
    });
    expect(session.historyStatus).toBe('loading');
    expect(getLogs).not.toHaveBeenCalled();
    await ready();
    expect(getLogs).toHaveBeenCalledWith('srv');
    expect(session.historyStatus).toBe('ready');
    expect(ids()).toEqual([1, 2]);
  });

  it('merges live lines, before and after the history', async () => {
    emit('server.log', entry(3));
    await ready();
    emit('server.console', entry(4));
    emit('server.log', entry(5), 'other');
    emit('server.log', { id: 'bad' });
    expect(ids()).toEqual([1, 2, 3, 4]);
  });

  it('reports a history error and reloads on the next handshake', async () => {
    getLogs.mockRejectedValueOnce(new ApiError('X', 'no logs', 500));
    await ready();
    expect(session.historyStatus).toBe('error');
    expect(session.historyError).toBe('no logs');
    emit('system.hello', {});
    await ready();
    expect(session.historyStatus).toBe('ready');
    expect(session.historyError).toBeNull();
  });

  it('unsubscribes and ignores late answers once stopped', async () => {
    stop();
    expect(socket().sent).toContainEqual({
      type: 'unsubscribe',
      serverId: 'srv',
      topics: ['logs', 'console', 'metrics'],
    });
    await ready();
    emit('server.log', entry(3));
    expect(getLogs).not.toHaveBeenCalled();
    expect(ids()).toEqual([]);
  });

  describe('send()', () => {
    beforeEach(ready);

    it('trims, and rejects empty or oversized commands', () => {
      expect(session.send('   ')).toBe(false);
      expect(session.commandError).toBeNull();
      // Two bytes per character.
      expect(session.send('é'.repeat(250))).toBe(false);
      expect(session.commandError).toContain(`${MAX_COMMAND_BYTES} bytes`);
      session.dismissError();
      expect(session.commandError).toBeNull();
      expect(socket().sent.some((message) => message.type === 'console.command')).toBe(false);

      expect(session.send(`  ${'a'.repeat(MAX_COMMAND_BYTES)}  `)).toBe(true);
      expect(session.pendingCommand).toBe('a'.repeat(MAX_COMMAND_BYTES));
    });

    it('allows one command at a time and correlates the result', () => {
      expect(session.send(' clients ')).toBe(true);
      expect(session.send('second')).toBe(false);
      result('someone-else');
      expect(session.pendingCommand).toBe('clients');
      emit('server.rcon_result', { requestId: lastRequestId() }, 'other');
      expect(session.pendingCommand).toBe('clients');
      result(lastRequestId(), 'unknown command');
      expect(session.pendingCommand).toBeNull();
      expect(session.commandError).toBe('unknown command');

      expect(session.send('pause')).toBe(true);
      expect(session.commandError).toBeNull();
      result(lastRequestId());
      expect(session.commandError).toBeNull();
    });

    it('times out after 30 s', () => {
      session.send('clients');
      vi.advanceTimersByTime(29_999);
      expect(session.pendingCommand).toBe('clients');
      vi.advanceTimersByTime(1);
      expect(session.pendingCommand).toBeNull();
      expect(session.commandError).toContain('clients');
    });

    it('gives up when the connection is lost', () => {
      session.connectionLost();
      expect(session.commandError).toBeNull();
      session.send('clients');
      const id = lastRequestId();
      session.connectionLost();
      expect(session.pendingCommand).toBeNull();
      expect(session.commandError).toContain('Connection lost');
      result(id, 'late');
      expect(session.commandError).toContain('Connection lost');
    });

    it('fails while disconnected', () => {
      ws.disconnect();
      expect(session.send('clients')).toBe(false);
      expect(session.commandError).toContain('Not connected');
      expect(session.previousCommand('')).toBeNull();
    });
  });

  describe('command history', () => {
    beforeEach(async () => {
      await ready();
      for (const command of ['one', 'two', 'two']) {
        session.send(command);
        result(lastRequestId());
      }
    });

    it('browses without consecutive duplicates and restores the draft', () => {
      expect(session.nextCommand()).toBeNull();
      expect(session.previousCommand('draft')).toBe('two');
      expect(session.previousCommand('ignored')).toBe('one');
      expect(session.previousCommand('ignored')).toBe('one');
      expect(session.nextCommand()).toBe('two');
      expect(session.nextCommand()).toBe('draft');
      expect(session.nextCommand()).toBeNull();
    });

    it('takes a new draft after resetCursor()', () => {
      session.previousCommand('old');
      session.resetCursor();
      expect(session.previousCommand('new')).toBe('two');
      expect(session.nextCommand()).toBe('new');
    });

    it('is shared by the sessions of a server until cleared', () => {
      expect(new ConsoleSession('srv').previousCommand('')).toBe('two');
      expect(new ConsoleSession('other').previousCommand('')).toBeNull();
      clearCommandHistory();
      expect(new ConsoleSession('srv').previousCommand('')).toBeNull();
    });
  });

  describe('clear()', () => {
    beforeEach(ready);

    it('hides older lines, even when the history is loaded again', async () => {
      session.clear();
      expect(ids()).toEqual([]);
      const reload = session.loadHistory();
      emit('pong');
      await reload;
      expect(getLogs).toHaveBeenCalledTimes(2);
      expect(ids()).toEqual([]);
      emit('server.log', entry(3));
      expect(ids()).toEqual([3]);
    });

    it('shows the lines of a restarted manager', () => {
      session.clear();
      emit('server.log', entry(1, 60));
      expect(ids()).toEqual([1]);
    });
  });
});
