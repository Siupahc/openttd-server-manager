<script lang="ts">
  import type { Company } from '../lib/api';
  import { affiliation } from '../lib/companies';
  import CompanySwatch from './CompanySwatch.svelte';

  interface Props {
    /** Zero based company index; 254 means joining, 255 spectator. */
    companyId: number;
    companies: readonly Company[];
  }

  let { companyId, companies }: Props = $props();

  const view = $derived(affiliation(companyId, companies));
</script>

<span class="badge max-w-full min-w-0 {companyId < 254 ? '!text-zinc-100' : '!text-zinc-400'}" title={view.label}>
  <CompanySwatch colour={view.colour} class="size-2" />
  <span class="max-w-40 truncate">{view.label}</span>
</span>
