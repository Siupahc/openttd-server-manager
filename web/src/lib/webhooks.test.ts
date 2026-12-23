import { describe, expect, it } from 'vitest';
import type { Webhook } from './api';
import {
  checkWebhookName,
  checkWebhookSecret,
  checkWebhookUrl,
  deliverySucceeded,
  eventLabel,
  groupEvents,
  statusLabel,
} from './webhooks';

function webhook(lastStatus: number, lastError = ''): Webhook {
  return {
    id: 'w1',
    name: 'Hook',
    url: 'https://example.com/hook',
    hasSecret: false,
    format: 'generic',
    events: ['*'],
    serverId: '',
    enabled: true,
    lastStatus,
    lastError,
    lastSentAt: '',
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  };
}

describe('checkWebhookName', () => {
  it('requires a name without control characters', () => {
    expect(checkWebhookName('Discord')).toBeUndefined();
    expect(checkWebhookName('   ')).toBe('A name is required.');
    expect(checkWebhookName('a\nb')).toBe('The name must not contain control characters.');
  });

  it('limits characters rather than bytes', () => {
    expect(checkWebhookName('🚂'.repeat(80))).toBeUndefined();
    expect(checkWebhookName('a'.repeat(81))).toBe('Use at most 80 characters.');
  });
});

describe('checkWebhookUrl', () => {
  it('accepts http and https URLs', () => {
    expect(checkWebhookUrl('http://localhost:8080/hook')).toBeUndefined();
    expect(checkWebhookUrl('  https://example.com/a?b=c  ')).toBeUndefined();
  });

  it('requires a full URL', () => {
    expect(checkWebhookUrl(' ')).toBe('A URL is required.');
    for (const value of ['example.com', '/hook']) {
      expect(checkWebhookUrl(value)).toBe('Enter a full URL, such as https://example.com/hook.');
    }
  });

  it.each(['ftp://example.com', 'javascript:alert(1)', 'data:text/plain,hi'])(
    'rejects %s',
    (value) => {
      expect(checkWebhookUrl(value)).toBe('Use an http or https URL.');
    },
  );

  it.each(['https://user:pass@example.com', 'https://user@example.com', 'https://:pass@example.com'])(
    'rejects credentials in %s',
    (value) => {
      expect(checkWebhookUrl(value)).toBe('The URL must not contain a username or password.');
    },
  );

  it('limits the length to 2048 bytes', () => {
    const base = 'https://example.com/';
    expect(checkWebhookUrl(base + 'a'.repeat(2048 - base.length))).toBeUndefined();
    expect(checkWebhookUrl(base + 'a'.repeat(2049 - base.length))).toBe('The URL is too long.');
  });
});

describe('checkWebhookSecret', () => {
  it('accepts an empty or short secret', () => {
    expect(checkWebhookSecret('')).toBeUndefined();
    expect(checkWebhookSecret('é'.repeat(128))).toBeUndefined();
  });

  it('rejects control characters and more than 256 bytes', () => {
    expect(checkWebhookSecret('a\rb')).toBe('The secret must not contain control characters.');
    expect(checkWebhookSecret('é'.repeat(129))).toBe('Use at most 256 bytes.');
  });
});

describe('eventLabel', () => {
  it.each([
    ['*', 'All events'],
    ['server.', 'All server events'],
    ['server.started', 'Server started'],
    ['newgrf.uploaded', 'NewGRF uploaded'],
  ])('labels %s', (event, label) => {
    expect(eventLabel(event)).toBe(label);
  });
});

describe('groupEvents', () => {
  it('groups by prefix in order of appearance, without "*"', () => {
    expect(
      groupEvents(['*', 'player.joined', 'server.started', 'player.left', 'custom.thing']),
    ).toEqual([
      { id: 'player', label: 'Players', events: ['player.joined', 'player.left'] },
      { id: 'server', label: 'Servers', events: ['server.started'] },
      { id: 'custom', label: 'Custom', events: ['custom.thing'] },
    ]);
    expect(groupEvents([])).toEqual([]);
  });
});

describe('statusLabel', () => {
  it.each([
    [0, 'No response'],
    [200, '200 OK'],
    [204, '204 No Content'],
    [500, 'HTTP 500'],
  ])('labels %d', (status, label) => {
    expect(statusLabel(status)).toBe(label);
  });
});

describe('deliverySucceeded', () => {
  it('requires a 2xx status and no error', () => {
    expect(deliverySucceeded(webhook(200))).toBe(true);
    expect(deliverySucceeded(webhook(299))).toBe(true);
    expect(deliverySucceeded(webhook(200, 'boom'))).toBe(false);
    for (const status of [0, 199, 300, 500]) {
      expect(deliverySucceeded(webhook(status))).toBe(false);
    }
  });
});
