<script lang="ts" generics="T extends string">
  interface SelectOption<V extends string = string> {
    value: V;
    label: string;
  }

  let {
    value,
    options,
    onchange,
    minWidthClass = "min-w-[112px]",
    menuWidthClass = "w-36",
    sizeClass = "text-[11px]",
    buttonClass = "bg-slate-950 hover:bg-slate-900 text-slate-100 border-slate-700 hover:border-slate-600",
    ariaLabel = "Select option",
  }: {
    value: T;
    options: readonly SelectOption<T>[];
    onchange: (value: T) => void;
    minWidthClass?: string;
    menuWidthClass?: string;
    sizeClass?: string;
    buttonClass?: string;
    ariaLabel?: string;
  } = $props();

  let open = $state(false);

  let selectedLabel = $derived(
    options.find((o) => o.value === value)?.label ?? options[0]?.label ?? "",
  );

  function selectOption(next: T) {
    open = false;
    if (next !== value) {
      onchange(next);
    }
  }
</script>

<div class="relative inline-block">
  <button
    type="button"
    aria-label={ariaLabel}
    aria-expanded={open}
    onclick={() => (open = !open)}
    class="flex items-center justify-between gap-2 border rounded px-2 py-0.5 font-medium transition cursor-pointer {sizeClass} {minWidthClass} {buttonClass}"
  >
    <span>{selectedLabel}</span>
    <svg
      class="w-3 h-3 text-slate-400 shrink-0 transition-transform {open ? 'rotate-180' : ''}"
      viewBox="0 0 20 20"
      fill="currentColor"
    >
      <path
        fill-rule="evenodd"
        d="M5.23 7.21a.75.75 0 011.06.02L10 11.168l3.71-3.938a.75.75 0 111.08 1.04l-4.25 4.5a.75.75 0 01-1.08 0l-4.25-4.5a.75.75 0 01.02-1.06z"
        clip-rule="evenodd"
      />
    </svg>
  </button>

  {#if open}
    <button
      type="button"
      aria-label="Close menu"
      class="fixed inset-0 z-20 cursor-default bg-transparent"
      onclick={() => (open = false)}
    ></button>

    <div
      class="absolute right-0 top-full mt-1 z-30 {menuWidthClass} bg-slate-900 border border-slate-700 rounded-lg shadow-xl py-1 overflow-hidden"
    >
      {#each options as opt (opt.value)}
        <button
          type="button"
          onclick={() => selectOption(opt.value)}
          class="w-full text-left px-3 py-1.5 {sizeClass} transition cursor-pointer flex items-center justify-between {value ===
          opt.value
            ? 'bg-sky-500/20 text-sky-300 font-semibold'
            : 'text-slate-200 hover:bg-slate-800'}"
        >
          <span>{opt.label}</span>
          {#if value === opt.value}
            <span class="text-sky-400">✓</span>
          {/if}
        </button>
      {/each}
    </div>
  {/if}
</div>
