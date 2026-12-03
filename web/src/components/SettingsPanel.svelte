<script lang="ts">
  import type { ServerView } from '../lib/api';
  import GuidedSettings from './GuidedSettings.svelte';
  import PillGroup from './PillGroup.svelte';
  import RawConfigEditor from './RawConfigEditor.svelte';
  import ServerVersionCard from './ServerVersionCard.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  type Mode = 'guided' | 'raw';

  const MODES: readonly { value: Mode; label: string }[] = [
    { value: 'guided', label: 'Guided Settings' },
    { value: 'raw', label: 'Raw INI' },
  ];

  let mode = $state<Mode>('guided');
  /** The raw editor loads on first use, then stays so that edits survive. */
  let rawOpened = $state(false);
  let guidedDirty = $state(false);
  let rawDirty = $state(false);
  let versionDirty = $state(false);

  function select(next: Mode): void {
    mode = next;
    if (next === 'raw') rawOpened = true;
  }
</script>

<svelte:window
  onbeforeunload={(event) => {
    if (guidedDirty || rawDirty || versionDirty) event.preventDefault();
  }}
/>

<div class="space-y-4">
  <ServerVersionCard {server} ondirty={(dirty) => (versionDirty = dirty)} />

  <PillGroup label="Editing mode" variant="segmented" options={MODES} value={mode} onselect={select} />

  <div hidden={mode !== 'guided'}>
    <GuidedSettings {server} ondirty={(dirty) => (guidedDirty = dirty)} />
  </div>
  {#if rawOpened}
    <div hidden={mode !== 'raw'}>
      <RawConfigEditor {server} ondirty={(dirty) => (rawDirty = dirty)} />
    </div>
  {/if}
</div>
