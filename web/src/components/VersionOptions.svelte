<script lang="ts">
  import type { InstalledVersion } from '../lib/api';
  import { compareVersions, formatVersionLabel } from '../lib/versions.svelte';

  interface Props {
    installed: readonly InstalledVersion[];
    /** The label of the empty value, which follows the default binary. */
    defaultLabel: string;
    /** A selection that is not among the installed versions. */
    unlisted?: { value: string; label: string } | null;
  }

  let { installed, defaultLabel, unlisted = null }: Props = $props();

  function newestFirst(flavor: InstalledVersion['flavor']): InstalledVersion[] {
    return installed
      .filter((entry) => entry.flavor === flavor)
      .sort((a, b) => compareVersions(b.version, a.version));
  }

  const vanilla = $derived(newestFirst('vanilla'));
  const jgrpp = $derived(newestFirst('jgrpp'));
</script>

<option value="">{defaultLabel}</option>
{#if vanilla.length > 0}
  <optgroup label="Vanilla OpenTTD">
    {#each vanilla as entry (entry.version)}
      <option value={entry.version}>{formatVersionLabel(entry.version, entry.flavor)}</option>
    {/each}
  </optgroup>
{/if}
{#if jgrpp.length > 0}
  <optgroup label="JGR's Patch Pack (JGRPP)">
    {#each jgrpp as entry (entry.version)}
      <option value={entry.version}>{formatVersionLabel(entry.version, entry.flavor)}</option>
    {/each}
  </optgroup>
{/if}
{#if unlisted}
  <option value={unlisted.value}>{unlisted.label}</option>
{/if}
