<script lang="ts">
  interface Props {
    checked: boolean;
    onchange: (checked: boolean) => void;
    id?: string;
    /** Id of the element naming the switch. */
    labelledby: string;
    describedby?: string;
    disabled?: boolean;
  }

  let { checked, onchange, id, labelledby, describedby, disabled = false }: Props = $props();
</script>

<button
  {id}
  type="button"
  role="switch"
  aria-checked={checked}
  aria-labelledby={labelledby}
  aria-describedby={describedby}
  {disabled}
  class="inline-flex h-6 w-11 shrink-0 items-center rounded-pill border px-0.5 transition-colors disabled:cursor-not-allowed disabled:opacity-50 {checked
    ? 'border-accent-hi/60 bg-accent'
    : 'border-line-hover bg-raised'}"
  onclick={() => onchange(!checked)}
>
  <span
    class="size-4.5 rounded-pill shadow transition-transform motion-reduce:transition-none {checked
      ? 'translate-x-5 bg-fg-strong'
      : 'translate-x-0 bg-muted'}"
  ></span>
</button>
