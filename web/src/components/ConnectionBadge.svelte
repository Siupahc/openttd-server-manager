<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import { connectionView } from '../lib/status';
  import { ws } from '../lib/ws.svelte';
  import StatusPill from './StatusPill.svelte';

  const view = $derived(connectionView(ws.status));
</script>

<span role="status" aria-label={t('Live connection: {status}', { status: view.label })}>
  <StatusPill tone={view.tone} label={view.label} pulse={ws.isConnected} />
</span>
