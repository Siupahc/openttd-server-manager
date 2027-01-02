<script lang="ts">
  import Pause from '@lucide/svelte/icons/pause';
  import type { RuntimeState } from '../lib/api';
  import { t } from '../lib/i18n.svelte';

  let { runtime }: { runtime: RuntimeState } = $props();
</script>

{#if runtime.state === 'running' && runtime.paused}
  <span class="badge !tone-warn" title={t('The game clock is stopped')}>
    <Pause class="size-3" />
    {t('Paused')}
  </span>
{/if}
