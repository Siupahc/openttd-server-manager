import { describe, expect, it } from 'vitest';
import { adminToolEnv, gameTag } from './admin-access';

describe('gameTag', () => {
  it.each([
    ['Main server', 'main-server'],
    ['Příliš žluťoučký kůň', 'prilis-zlutoucky-kun'],
    ['  --Creative #2--  ', 'creative-2'],
    ['東京', 'openttd'],
    ['', 'openttd'],
  ])('%j -> %j', (name, tag) => {
    expect(gameTag(name)).toBe(tag);
  });
});

describe('adminToolEnv', () => {
  it('names what openttd-metrics reads', () => {
    expect(
      adminToolEnv({ host: 'ottd.example.com', port: 14000, password: 'secret', tag: 'main', serverId: 'abc' }),
    ).toBe(
      [
        'OTTD_HOST=ottd.example.com',
        'OTTD_PORT=14000',
        'OTTD_PASSWORD=secret',
        'GAME_TAG=main',
        'OTTD_SAVE_DIR=/data/servers/abc/save',
      ].join('\n'),
    );
  });
});
