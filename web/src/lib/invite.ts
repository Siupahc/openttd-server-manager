/** The text shared to invite people to a server. */
import type { ServerView } from './api';
import { t } from './i18n.svelte';
import { publicStatusHref } from './router.svelte';
import { formatVersionLabel } from './versions.svelte';

/**
 * `host:port` as OpenTTD's join dialog takes it. The configured public host
 * wins over the host the panel is reached on; an IPv6 address is bracketed,
 * whether or not it came with brackets (as `location.hostname` has them).
 */
export function formatConnectAddress(
  publicHost: string,
  gamePort: number,
  fallbackHostname: string,
): string {
  const host = (publicHost.trim() || fallbackHostname.trim()).replace(/^\[(.*)\]$/, '$1');
  return `${host.includes(':') ? `[${host}]` : host}:${gamePort}`;
}

/** The release of the server, such as `JGRPP 0.74.0`: what runs now, else what starts next time. */
export function inviteVersion(server: ServerView): string {
  const running = server.runtime.state !== 'stopped' && server.runtime.state !== 'crashed';
  const reported = running ? server.runtime.openttdVersion : '';
  const version = reported || server.effectiveVersion;
  return version ? formatVersionLabel(version) : '';
}

/** A block ready to paste into a chat. */
export function formatInviteText(server: ServerView, origin: string, fallbackHostname: string): string {
  const lines = [
    server.name,
    t('Connect: {address}', {
      address: formatConnectAddress(server.publicHost, server.gamePort, fallbackHostname),
    }),
  ];
  const version = inviteVersion(server);
  if (version) lines.push(t('Version: {version}', { version }));
  if (server.config.hasServerPassword) lines.push(t('Password: Required'));
  if (server.publicStatus) lines.push(t('Status: {url}', { url: `${origin}${publicStatusHref(server.id)}` }));
  return lines.join('\n');
}
