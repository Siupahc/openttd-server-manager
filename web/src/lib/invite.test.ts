import { describe, expect, it } from 'vitest';
import type { ServerState, ServerView } from './api';
import { formatConnectAddress, formatInviteText, inviteVersion } from './invite';

interface Options {
  state?: ServerState;
  reported?: string;
  effectiveVersion?: string;
  publicHost?: string;
  publicStatus?: boolean;
  hasServerPassword?: boolean;
}

function server({
  state = 'stopped',
  reported = '',
  effectiveVersion = '15.3',
  publicHost = '',
  publicStatus = false,
  hasServerPassword = false,
}: Options = {}): ServerView {
  return {
    id: 'srv 1',
    name: 'My Server',
    description: '',
    gamePort: 3979,
    autoRestart: false,
    autoStart: false,
    startupSave: '',
    loadLatestAutosave: true,
    openttdVersion: effectiveVersion,
    effectiveVersion,
    flavor: 'vanilla',
    publicStatus,
    adminAccess: false,
    publicHost,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    config: {
      serverGameType: 'public',
      maxClients: 25,
      maxCompanies: 15,
      minActiveClients: 0,
      mapX: 8,
      mapY: 8,
      landscape: 'temperate',
      startingYear: 1950,
      townName: 'english',
      autosave: 'monthly',
      hasServerPassword,
      hasRconPassword: false,
    },
    runtime: {
      state,
      adminConnected: false,
      paused: false,
      pid: 0,
      startedAt: null,
      exitCode: null,
      lastError: '',
      gameDate: '',
      openttdVersion: reported,
      mapWidth: 256,
      mapHeight: 256,
      landscape: 'temperate',
      playerCount: 0,
      players: [],
      companies: [],
      metrics: { cpuPercent: 0, memoryBytes: 0 },
      pendingRestart: [],
    },
  };
}

describe('formatConnectAddress', () => {
  it('prefers the public host over the fallback', () => {
    expect(formatConnectAddress(' play.example.com ', 3979, 'panel.lan')).toBe(
      'play.example.com:3979',
    );
    expect(formatConnectAddress('   ', 3980, 'panel.lan')).toBe('panel.lan:3980');
  });

  it('brackets IPv6 addresses once', () => {
    expect(formatConnectAddress('2001:db8::1', 3979, 'x')).toBe('[2001:db8::1]:3979');
    expect(formatConnectAddress('[2001:db8::1]', 3979, 'x')).toBe('[2001:db8::1]:3979');
    expect(formatConnectAddress('', 3979, '[::1]')).toBe('[::1]:3979');
  });
});

describe('inviteVersion', () => {
  it('uses what a running server reports', () => {
    expect(inviteVersion(server({ state: 'running', reported: '15.2' }))).toBe('OpenTTD 15.2');
  });

  it.each<ServerState>(['stopped', 'crashed'])('uses the next release when %s', (state) => {
    expect(inviteVersion(server({ state, reported: '15.2' }))).toBe('OpenTTD 15.3');
  });

  it('falls back while a server has not reported yet', () => {
    expect(inviteVersion(server({ state: 'starting' }))).toBe('OpenTTD 15.3');
  });

  it('names JGRPP releases, and is empty when unknown', () => {
    expect(inviteVersion(server({ effectiveVersion: 'jgrpp-0.74.0' }))).toBe('JGRPP 0.74.0');
    expect(inviteVersion(server({ effectiveVersion: '' }))).toBe('');
  });
});

describe('formatInviteText', () => {
  const origin = 'https://panel.example.com';

  it('lists name, address and version', () => {
    expect(formatInviteText(server(), origin, 'panel.example.com')).toBe(
      'My Server\nConnect: panel.example.com:3979\nVersion: OpenTTD 15.3',
    );
  });

  it('mentions the password and the public status page', () => {
    const text = formatInviteText(
      server({ publicHost: 'play.example.com', publicStatus: true, hasServerPassword: true }),
      origin,
      'panel.example.com',
    );
    expect(text.split('\n')).toEqual([
      'My Server',
      'Connect: play.example.com:3979',
      'Version: OpenTTD 15.3',
      'Password: Required',
      'Status: https://panel.example.com/status/srv%201',
    ]);
  });

  it('leaves out an unknown version', () => {
    expect(formatInviteText(server({ effectiveVersion: '' }), origin, 'host')).toBe(
      'My Server\nConnect: host:3979',
    );
  });
});
