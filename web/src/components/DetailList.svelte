<script lang="ts" module>
  export interface Detail {
    label: string;
    value: string;
    mono?: boolean;
  }
</script>

<script lang="ts">
  let { items }: { items: readonly Detail[] } = $props();
</script>

<dl class="divide-y divide-line/70">
  {#each items as item (item.label)}
    <div class="grid gap-1 px-4 py-2.5 text-sm sm:grid-cols-[11rem_1fr] sm:gap-4 sm:px-5">
      <dt class="text-subtle">{item.label}</dt>
      <dd class="min-w-0 break-all text-fg {item.mono ? 'font-mono text-[13px]' : ''}">
        {item.value}
      </dd>
    </div>
  {/each}
</dl>
