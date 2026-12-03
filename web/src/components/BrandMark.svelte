<script lang="ts">
  let { class: className = 'size-9' }: { class?: string } = $props();
</script>

<!-- A stretch of railway track. -->
<svg class={className} viewBox="0 0 32 32" aria-hidden="true">
  <rect width="32" height="32" rx="7" class="fill-emerald-600" />
  <path
    d="M11 6 8 26M21 6l3 20M10.5 10h11M10 16h12M9 22h14"
    class="stroke-emerald-50"
    stroke-width="2.2"
    stroke-linecap="round"
    fill="none"
  />
</svg>
