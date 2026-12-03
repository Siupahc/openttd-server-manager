<script lang="ts">
  import { connectionView } from '../lib/status';
  import { ws } from '../lib/ws.svelte';
  import StatusPill from './StatusPill.svelte';

  const view = $derived(connectionView(ws.status));
</script>

<span role="status" aria-label="Live connection: {view.label}">
  <StatusPill tone={view.tone} label={view.label} pulse={ws.isConnected} />
</span>
