<script lang="ts">
  import { encode } from 'uqr';

  interface Props {
    /** The encoded text. It never leaves the browser. */
    value: string;
    label: string;
  }

  let { value, label }: Props = $props();

  /** Light modules around the code, which scanners need to find it. */
  const QUIET_ZONE = 4;

  const code = $derived(encode(value, { ecc: 'M', border: QUIET_ZONE }));
  const path = $derived(
    code.data
      .flatMap((row, y) => row.flatMap((dark, x) => (dark ? [`M${x} ${y}h1v1h-1z`] : [])))
      .join(''),
  );
</script>

<!-- Dark on light in every theme: many scanners cannot read inverted codes. -->
<svg
  viewBox="0 0 {code.size} {code.size}"
  role="img"
  aria-label={label}
  shape-rendering="crispEdges"
  class="size-48 shrink-0 rounded-lg bg-white text-black"
>
  <path d={path} fill="currentColor" />
</svg>
