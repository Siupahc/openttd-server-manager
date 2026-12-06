<script lang="ts">
  import Pause from '@lucide/svelte/icons/pause';
  import type { RuntimeState } from '../lib/api';

  let { runtime }: { runtime: RuntimeState } = $props();
</script>

{#if runtime.state === 'running' && runtime.paused}
  <span class="badge !tone-warn" title="The game clock is stopped">
    <Pause class="size-3" />
    Paused
  </span>
{/if}
