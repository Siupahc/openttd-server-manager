<script lang="ts">
  import type { Flavor } from '../lib/api';
  import { t } from '../lib/i18n.svelte';

  interface Props {
    label: string;
    flavor: Flavor;
    mono?: boolean;
  }

  let { label, flavor, mono = false }: Props = $props();
</script>

<span
  class="badge {mono ? 'font-mono' : ''} {flavor === 'jgrpp' ? '!tone-special' : ''}"
  title={flavor === 'jgrpp' ? "JGR's Patch Pack" : t('Vanilla OpenTTD')}
>
  {label}
</span>
