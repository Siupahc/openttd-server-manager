<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import { companyColour } from '../lib/openttd-colors';

  interface Props {
    /** OpenTTD palette index; `null` for players outside any company. */
    colour: number | null;
    class?: string;
  }

  let { colour, class: className = 'size-2.5' }: Props = $props();

  const view = $derived(colour === null ? null : companyColour(colour));
</script>

<!-- Decorative: the company is always named next to its colour. -->
<span
  class="inline-block shrink-0 rounded-pill {view ? 'ring-1 ring-white/20' : 'border border-line-hover'} {className}"
  style:background-color={view?.hex}
  title={view ? t(view.name) : undefined}
  aria-hidden="true"
></span>
