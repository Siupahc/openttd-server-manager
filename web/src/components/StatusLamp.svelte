<script lang="ts">
  import type { Tone } from '../lib/status';

  /**
   * A decorative status light: a three-aspect railway signal in the Signal
   * theme, a square LED in Pixel. Always pair it with a text label.
   */
  let { tone, pulse = false }: { tone: Tone; pulse?: boolean } = $props();
</script>

<span class="lamp" data-tone={tone} data-pulse={pulse || undefined} aria-hidden="true"><i></i><i></i><i></i></span>
