<script lang="ts">
  import type { InstalledVersion } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { compareVersions, formatVersionLabel } from '../lib/versions.svelte';

  interface Props {
    installed: readonly InstalledVersion[];
    /** The label of the empty value, which follows the default binary; without it, there is no such option. */
    defaultLabel?: string | null;
    /** The release bundled in the image, marked as such. */
    bundledVersion?: string | null;
    /** A selection that is not among the installed versions. */
    unlisted?: { value: string; label: string } | null;
  }

  let { installed, defaultLabel = null, bundledVersion = null, unlisted = null }: Props = $props();

  function label(entry: InstalledVersion): string {
    const name = formatVersionLabel(entry.version, entry.flavor);
    return bundledVersion && entry.version === bundledVersion ? t('{version} (bundled)', { version: name }) : name;
  }

  function newestFirst(flavor: InstalledVersion['flavor']): InstalledVersion[] {
    return installed
      .filter((entry) => entry.flavor === flavor)
      .sort((a, b) => compareVersions(b.version, a.version));
  }

  const vanilla = $derived(newestFirst('vanilla'));
  const jgrpp = $derived(newestFirst('jgrpp'));
</script>

{#if defaultLabel}
  <option value="">{defaultLabel}</option>
{/if}
{#if vanilla.length > 0}
  <optgroup label={t('Vanilla OpenTTD')}>
    {#each vanilla as entry (entry.version)}
      <option value={entry.version}>{label(entry)}</option>
    {/each}
  </optgroup>
{/if}
{#if jgrpp.length > 0}
  <optgroup label="JGR's Patch Pack (JGRPP)">
    {#each jgrpp as entry (entry.version)}
      <option value={entry.version}>{label(entry)}</option>
    {/each}
  </optgroup>
{/if}
{#if unlisted}
  <option value={unlisted.value}>{unlisted.label}</option>
{/if}
