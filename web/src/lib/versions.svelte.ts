/** The catalog of OpenTTD releases and the installations in progress. */
import { SvelteSet } from 'svelte/reactivity';
import { getVersions, installVersion, type VersionCatalog } from './api';
import { errorMessage, isUnauthorized } from './errors';
import { formatBytes } from './format';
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

export function defaultVersionLabel(catalog: VersionCatalog | null): string {
  return catalog?.defaultVersion ? `Default (${catalog.defaultVersion})` : 'Default';
}

const VERSION_PATTERN = /(\d+)\.(\d+)(?:\.(\d+))?(?:-(\S+))?/;
const collator = new Intl.Collator('en', { numeric: true, sensitivity: 'base' });

/** Orders releases, a pre-release such as `15.0-RC1` coming before `15.0`. */
export function compareVersions(a: string, b: string): number {
  const left = VERSION_PATTERN.exec(a);
  const right = VERSION_PATTERN.exec(b);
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
      toasts.success(`OpenTTD ${installed.version} installed`, formatBytes(installed.sizeBytes));
    } catch (error) {
      if (!isUnauthorized(error)) {
        toasts.error(`Could not install OpenTTD ${version}`, errorMessage(error));
      }
    } finally {
      this.#pending.delete(version);
    }
  }
}

export const installations = new Installations();
