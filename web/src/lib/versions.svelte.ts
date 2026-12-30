/** The catalog of OpenTTD releases and the installations in progress. */
import { SvelteSet } from 'svelte/reactivity';
import {
  getVersions,
  installVersion,
  type Flavor,
  type ReleaseChannel,
  type ServerView,
  type VersionCatalog,
} from './api';
import { errorMessage, isUnauthorized } from './errors';
import { formatBytes } from './format';
import { t } from './i18n.svelte';
import { LiveResource } from './live.svelte';
import { toasts } from './toasts.svelte';

function normalize(catalog: VersionCatalog): VersionCatalog {
  return {
    ...catalog,
    installed: catalog.installed ?? [],
    available: catalog.available ?? [],
    usedBy: catalog.usedBy ?? {},
  };
}

/** `takeRefresh` says whether the next load must query the release server again. */
export function versionsResource(takeRefresh?: () => boolean): LiveResource<VersionCatalog> {
  return new LiveResource<VersionCatalog>({
    fetch: async () => normalize(await getVersions(takeRefresh?.() ?? false)),
    // Which servers are pinned to a version changes with their configuration.
    events: ['versions.changed', 'server.created', 'server.config_changed', 'server.deleted'],
  });
}

const JGRPP_PREFIX = 'jgrpp-';
/** What a JGRPP version starts with: its tag, or the name a running game reports. */
const JGRPP_NAME = /^jgrpp[-\s]/i;

/** The build a version belongs to: JGRPP releases are tagged `jgrpp-x.y.z`. */
export function flavorOf(version: string): Flavor {
  return JGRPP_NAME.test(version.trim().replace(/^OpenTTD\s+/i, '')) ? 'jgrpp' : 'vanilla';
}

/** The release number alone: `jgrpp-0.74.0` and `OpenTTD 15.3` become `0.74.0` and `15.3`. */
export function stripFlavor(version: string): string {
  const bare = version.trim().replace(/^OpenTTD\s+/i, '');
  return JGRPP_NAME.test(bare) ? bare.slice(JGRPP_PREFIX.length).trim() : bare;
}

export function flavorLabel(flavor: Flavor): string {
  return flavor === 'jgrpp' ? 'JGRPP' : 'Vanilla';
}

/** `JGRPP 0.74.0` or `OpenTTD 15.3`; the flavor defaults to the one the tag implies. */
export function formatVersionLabel(version: string, flavor: Flavor = flavorOf(version)): string {
  const bare = stripFlavor(version);
  if (!bare) return flavor === 'jgrpp' ? 'JGRPP' : 'OpenTTD';
  return `${flavor === 'jgrpp' ? 'JGRPP' : 'OpenTTD'} ${bare}`;
}

/** The build and release of a server: what runs now, else what starts next time. */
export function serverVersionLabel(server: ServerView): string {
  const { state, openttdVersion: reported } = server.runtime;
  const running = state !== 'stopped' && state !== 'crashed';
  const version = (running && reported) || server.effectiveVersion;
  return version ? formatVersionLabel(version) : formatVersionLabel('', server.flavor);
}

/** A pre-release (`15.0-RC1`, `jgrpp-0.66-rc1`) is on the testing channel. */
export function channelOf(version: string): ReleaseChannel {
  return stripFlavor(version).includes('-') ? 'testing' : 'stable';
}

/**
 * The default release if servers can be pinned to it, else `''`: once it is
 * installed, servers no longer follow the default binary.
 */
export function installedDefault(catalog: VersionCatalog | null): string {
  const version = catalog?.defaultVersion ?? '';
  return version !== '' && catalog?.installed.some((entry) => entry.version === version) ? version : '';
}

/** The translated label of the "default version" choice. */
export function defaultVersionLabel(catalog: VersionCatalog | null): string {
  if (!catalog?.defaultVersion) return t('Default');
  const flavor = catalog.defaultFlavor ?? flavorOf(catalog.defaultVersion);
  return t('Default ({version})', {
    version:
      flavor === 'jgrpp'
        ? formatVersionLabel(catalog.defaultVersion, flavor)
        : stripFlavor(catalog.defaultVersion),
  });
}

const VERSION_PATTERN = /(\d+)\.(\d+)(?:\.(\d+))?(?:-(\S+))?/;
const collator = new Intl.Collator('en', { numeric: true, sensitivity: 'base' });

/** Orders releases, a pre-release such as `15.0-RC1` coming before `15.0`. */
export function compareVersions(a: string, b: string): number {
  const left = VERSION_PATTERN.exec(stripFlavor(a));
  const right = VERSION_PATTERN.exec(stripFlavor(b));
  if (!left || !right) return collator.compare(a, b);
  for (let part = 1; part <= 3; part += 1) {
    const difference = Number(left[part] ?? 0) - Number(right[part] ?? 0);
    if (difference !== 0) return difference;
  }
  const [first, second] = [left[4], right[4]];
  if (first === undefined || second === undefined) {
    return Number(first === undefined) - Number(second === undefined);
  }
  return collator.compare(first, second);
}

/**
 * Installations started here. A download takes minutes, so they are tracked
 * outside of any component and survive a change of page.
 */
class Installations {
  readonly #pending = new SvelteSet<string>();

  has(version: string): boolean {
    return this.#pending.has(version);
  }

  /** Resolves once the attempt is over, whatever its outcome. */
  async start(version: string): Promise<void> {
    if (this.#pending.has(version)) return;
    this.#pending.add(version);
    try {
      const installed = await installVersion(version);
      toasts.success(
        t('{version} installed', { version: formatVersionLabel(installed.version, installed.flavor) }),
        formatBytes(installed.sizeBytes),
      );
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.error(t('Could not install {version}', { version: formatVersionLabel(version) }), errorMessage(error));
      }
    } finally {
      this.#pending.delete(version);
    }
  }
}

export const installations = new Installations();
