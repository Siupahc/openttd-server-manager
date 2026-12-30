<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import { link } from '../lib/router.svelte';
  import { openttdView, type Tone } from '../lib/status';
  import { system } from '../lib/system.svelte';
  import { flavorOf, formatVersionLabel, stripFlavor } from '../lib/versions.svelte';

  const view = $derived(openttdView(system.info, system.error));
  const available = $derived(!system.error && system.info?.openttdAvailable === true);
  const reported = $derived(system.info?.openttdVersion ?? '');
  const jgrpp = $derived(available && flavorOf(reported) === 'jgrpp');
  const detail = $derived(
    available
      ? // The reported version already starts with the product name.
        stripFlavor(reported) || view.label
      : view.label,
  );

  const textClasses: Record<Tone, string> = {
    ok: 'text-ok-fg',
    info: 'text-info-fg',
    warn: 'text-warn-fg',
    danger: 'text-danger-fg',
    neutral: 'text-muted',
  };
</script>

<a
  href="/system"
  use:link
  title={t('OpenTTD runtime: {version}', { version: jgrpp ? formatVersionLabel(reported) : detail })}
  class="flex min-w-0 items-center gap-2 rounded-lg border border-line bg-surface px-2.5 py-1 text-xs transition-colors hover:border-line-strong"
>
  <span class={jgrpp ? 'text-special-fg' : 'text-subtle'}>{jgrpp ? 'JGRPP' : 'OpenTTD'}</span>
  <span class="max-w-32 truncate font-mono {textClasses[view.tone]}">{detail}</span>
</a>
