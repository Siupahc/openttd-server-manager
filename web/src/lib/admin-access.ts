/** What other tools need to use a server's admin port. */

/** Where the manager keeps its data inside the container (`DATA_DIR`). */
const DATA_DIR = '/data';

/**
 * A name fit for the `game` tag of openttd-metrics: lower case letters, digits
 * and dashes. A name with none of those gives "openttd".
 */
export function gameTag(name: string): string {
  const tag = name
    .normalize('NFKD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
  return tag || 'openttd';
}

export interface AdminToolTarget {
  host: string;
  port: number;
  password: string;
  tag: string;
  serverId: string;
}

/**
 * The environment of openttd-metrics for one server, as the lines of an env
 * file. Values are written as they are: an admin password has no characters
 * that need quoting.
 */
export function adminToolEnv({ host, port, password, tag, serverId }: AdminToolTarget): string {
  return [
    `OTTD_HOST=${host}`,
    `OTTD_PORT=${port}`,
    `OTTD_PASSWORD=${password}`,
    `GAME_TAG=${tag}`,
    `OTTD_SAVE_DIR=${DATA_DIR}/servers/${serverId}/save`,
  ].join('\n');
}
