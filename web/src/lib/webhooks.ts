/** The configured webhooks, and how their events and deliveries read. */
import { listWebhooks, type Webhook, type WebhookFormat } from './api';
import { capitalize, utf8Length } from './format';
import { LiveResource } from './live.svelte';

export const ALL_EVENTS = '*';

export const WEBHOOK_FORMATS: Record<WebhookFormat, { label: string; classes: string }> = {
  generic: { label: 'Generic', classes: '' },
  discord: { label: 'Discord', classes: '!border-violet-500/30 !bg-violet-500/10 !text-violet-300' },
  slack: { label: 'Slack', classes: '!border-sky-500/30 !bg-sky-500/10 !text-sky-300' },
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
  server: 'Servers',
  config: 'Configuration',
  player: 'Players',
  company: 'Companies',
  save: 'Savegames',
  backup: 'Backups',
  newgrf: 'NewGRFs',
};

export function eventLabel(event: string): string {
  if (event === ALL_EVENTS) return 'All events';
  if (event.endsWith('.')) return `All ${event.slice(0, -1)} events`;
  return capitalize(event.replaceAll('.', ' ')).replace(/newgrf/i, 'NewGRF');
}

export interface EventGroup {
  id: string;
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
      label: GROUP_LABELS[prefix] ?? capitalize(prefix),
      events: [],
    };
    group.events.push(event);
    groups.set(prefix, group);
  }
  return [...groups.values()];
}

const STATUS_TEXT: Record<number, string> = { 200: 'OK', 201: 'Created', 202: 'Accepted', 204: 'No Content' };

export function statusLabel(status: number): string {
  if (status === 0) return 'No response';
  const text = STATUS_TEXT[status];
  return text ? `${status} ${text}` : `HTTP ${status}`;
}

export function deliverySucceeded(webhook: Webhook): boolean {
  return webhook.lastStatus >= 200 && webhook.lastStatus < 300 && !webhook.lastError;
}

// Mirrors of the manager's checks, which remain the authority.

export function checkWebhookName(name: string): string | undefined {
  const trimmed = name.trim();
  if (!trimmed) return 'A name is required.';
  if (/\p{Cc}/u.test(trimmed)) return 'The name must not contain control characters.';
  return [...trimmed].length > 80 ? 'Use at most 80 characters.' : undefined;
}

export function checkWebhookUrl(value: string): string | undefined {
  const trimmed = value.trim();
  if (!trimmed) return 'A URL is required.';
  if (utf8Length(trimmed) > 2048) return 'The URL is too long.';
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return 'Enter a full URL, such as https://example.com/hook.';
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return 'Use an http or https URL.';
  return url.username || url.password ? 'The URL must not contain a username or password.' : undefined;
}

export function checkWebhookSecret(secret: string): string | undefined {
  if (/\p{Cc}/u.test(secret)) return 'The secret must not contain control characters.';
  return utf8Length(secret) > 256 ? 'Use at most 256 bytes.' : undefined;
}
