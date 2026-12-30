/** The configured webhooks, and how their events and deliveries read. */
import { listWebhooks, type Webhook, type WebhookFormat } from './api';
import { capitalize, utf8Length } from './format';
import { msg, t } from './i18n.svelte';
import { LiveResource } from './live.svelte';

export const ALL_EVENTS = '*';

/** `label` is English, or a brand name: translate it with `t()` where it is shown. */
export const WEBHOOK_FORMATS: Record<WebhookFormat, { label: string; classes: string }> = {
  generic: { label: msg('Generic'), classes: '' },
  discord: { label: 'Discord', classes: '!tone-special' },
  slack: { label: 'Slack', classes: '!tone-info' },
};

export interface WebhookList {
  webhooks: readonly Webhook[];
  supportedEvents: readonly string[];
}

export function webhooksResource(): LiveResource<WebhookList> {
  return new LiveResource<WebhookList>({
    fetch: async () => {
      const { webhooks, supportedEvents } = await listWebhooks();
      return { webhooks: webhooks ?? [], supportedEvents: supportedEvents ?? [] };
    },
    events: ['webhooks.changed'],
  });
}

const GROUP_LABELS: Record<string, string> = {
  server: msg('Servers'),
  config: msg('Configuration'),
  player: msg('Players'),
  company: msg('Companies'),
  save: msg('Savegames'),
  backup: msg('Backups'),
  newgrf: msg('NewGRFs'),
};

/** The patterns selecting every event of a group, such as `server.`. */
const PREFIX_LABELS: Record<string, string> = {
  server: msg('All server events'),
  config: msg('All config events'),
  player: msg('All player events'),
  company: msg('All company events'),
  save: msg('All save events'),
  backup: msg('All backup events'),
  newgrf: msg('All newgrf events'),
  version: msg('All version events'),
};

/** The events the manager reports. Others are named after their identifier. */
const EVENT_LABELS: Record<string, string> = {
  'server.created': msg('Server created'),
  'server.deleted': msg('Server deleted'),
  'server.started': msg('Server started'),
  'server.stopped': msg('Server stopped'),
  'server.restarted': msg('Server restarted'),
  'server.crashed': msg('Server crashed'),
  'server.paused': msg('Server paused'),
  'server.unpaused': msg('Server unpaused'),
  'config.updated': msg('Config updated'),
  'player.joined': msg('Player joined'),
  'player.left': msg('Player left'),
  'player.kicked': msg('Player kicked'),
  'player.banned': msg('Player banned'),
  'player.unbanned': msg('Player unbanned'),
  'player.moved': msg('Player moved'),
  'company.founded': msg('Company founded'),
  'company.removed': msg('Company removed'),
  'company.reset': msg('Company reset'),
  'save.created': msg('Save created'),
  'save.uploaded': msg('Save uploaded'),
  'save.loaded': msg('Save loaded'),
  'save.deleted': msg('Save deleted'),
  'backup.created': msg('Backup created'),
  'backup.deleted': msg('Backup deleted'),
  'backup.restored': msg('Backup restored'),
  'newgrf.uploaded': msg('NewGRF uploaded'),
  'newgrf.deleted': msg('NewGRF deleted'),
  'version.installed': msg('Version installed'),
  'version.deleted': msg('Version deleted'),
};

/** The translated name of an event or event pattern. */
export function eventLabel(event: string): string {
  if (event === ALL_EVENTS) return t('All events');
  if (event.endsWith('.')) {
    const group = event.slice(0, -1);
    return Object.hasOwn(PREFIX_LABELS, group) ? t(PREFIX_LABELS[group]) : t('All {group} events', { group });
  }
  if (Object.hasOwn(EVENT_LABELS, event)) return t(EVENT_LABELS[event]);
  return capitalize(event.replaceAll('.', ' ')).replace(/newgrf/i, 'NewGRF');
}

export interface EventGroup {
  id: string;
  /** Translated. */
  label: string;
  events: string[];
}

/** Groups events by their prefix, in order of appearance; `*` is left out. */
export function groupEvents(events: readonly string[]): EventGroup[] {
  const groups = new Map<string, EventGroup>();
  for (const event of events) {
    if (event === ALL_EVENTS) continue;
    const prefix = event.split('.')[0];
    const group = groups.get(prefix) ?? {
      id: prefix,
      label: Object.hasOwn(GROUP_LABELS, prefix) ? t(GROUP_LABELS[prefix]) : capitalize(prefix),
      events: [],
    };
    group.events.push(event);
    groups.set(prefix, group);
  }
  return [...groups.values()];
}

const STATUS_TEXT: Record<number, string> = { 200: 'OK', 201: 'Created', 202: 'Accepted', 204: 'No Content' };

export function statusLabel(status: number): string {
  if (status === 0) return t('No response');
  const text = STATUS_TEXT[status];
  return text ? `${status} ${text}` : `HTTP ${status}`;
}

export function deliverySucceeded(webhook: Webhook): boolean {
  return webhook.lastStatus >= 200 && webhook.lastStatus < 300 && !webhook.lastError;
}

// Mirrors of the manager's checks, which remain the authority.

export function checkWebhookName(name: string): string | undefined {
  const trimmed = name.trim();
  if (!trimmed) return t('A name is required.');
  if (/\p{Cc}/u.test(trimmed)) return t('The name must not contain control characters.');
  return [...trimmed].length > 80 ? t('Use at most 80 characters.') : undefined;
}

export function checkWebhookUrl(value: string): string | undefined {
  const trimmed = value.trim();
  if (!trimmed) return t('A URL is required.');
  if (utf8Length(trimmed) > 2048) return t('The URL is too long.');
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return t('Enter a full URL, such as https://example.com/hook.');
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return t('Use an http or https URL.');
  return url.username || url.password ? t('The URL must not contain a username or password.') : undefined;
}

export function checkWebhookSecret(secret: string): string | undefined {
  if (/\p{Cc}/u.test(secret)) return t('The secret must not contain control characters.');
  return utf8Length(secret) > 256 ? t('Use at most 256 bytes.') : undefined;
}
