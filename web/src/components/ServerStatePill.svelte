<script lang="ts">
  import type { ServerState } from '../lib/api';
  import { serverStateView } from '../lib/server-meta';
  import StatusPill from './StatusPill.svelte';

  let { state }: { state: ServerState } = $props();

  const view = $derived(serverStateView(state));
</script>

<StatusPill tone={view.tone} label={view.label} pulse={view.pulse} />
