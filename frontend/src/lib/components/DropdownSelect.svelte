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
    paddingClass = "px-2 py-0.5",
    alignClass = "right-0",
    menuPosition = "bottom",
    buttonClass = "bg-slate-950 hover:bg-slate-900 text-slate-100 border-slate-700 hover:border-slate-600",
    ariaLabel = "Select option",
  }: {
    value: T;
    options: readonly SelectOption<T>[];
    onchange: (value: T) => void;
    minWidthClass?: string;
    menuWidthClass?: string;
    sizeClass?: string;
    paddingClass?: string;
    alignClass?: string;
    menuPosition?: "bottom" | "top";
    buttonClass?: string;
    ariaLabel?: string;
  } = $props();

  let open = $state(false);
  let wrapperEl: HTMLDivElement | null = $state(null);

  let selectedLabel = $derived(
    options.find((o) => o.value === value)?.label ?? options[0]?.label ?? "",
  );

  function selectOption(next: T) {
    open = false;
    if (next !== value) {
      onchange(next);
    }
  }

  $effect(() => {
    if (!open) return;

    const handlePointerDown = (e: PointerEvent) => {
      if (wrapperEl && !wrapperEl.contains(e.target as Node)) {
        open = false;
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        open = false;
      }
    };

    document.addEventListener("pointerdown", handlePointerDown, true);
    document.addEventListener("keydown", handleKeyDown, true);
    return () => {
      document.removeEventListener("pointerdown", handlePointerDown, true);
      document.removeEventListener("keydown", handleKeyDown, true);
    };
  });
</script>

<div bind:this={wrapperEl} class="relative inline-block">
  <button
    type="button"
    aria-label={ariaLabel}
    aria-expanded={open}
    onclick={() => (open = !open)}
    class="flex items-center justify-between gap-2 border rounded {paddingClass} font-medium transition cursor-pointer {sizeClass} {minWidthClass} {buttonClass}"
  >
    <span class="truncate">{selectedLabel}</span>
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
    <div
      class="absolute {alignClass} {menuPosition === 'top'
        ? 'bottom-full mb-1'
        : 'top-full mt-1'} z-50 {menuWidthClass} bg-slate-900 border border-slate-700 rounded-lg shadow-2xl py-1 overflow-hidden"
    >
      {#each options as opt (opt.value)}
        <button
          type="button"
          onclick={() => selectOption(opt.value)}
          class="w-full text-left px-3 py-1.5 {sizeClass} transition cursor-pointer flex items-center justify-between gap-2 {value ===
          opt.value
            ? 'bg-sky-500/20 text-sky-300 font-semibold'
            : 'text-slate-200 hover:bg-slate-800'}"
        >
          <span>{opt.label}</span>
          {#if value === opt.value}
            <span class="text-sky-400 shrink-0">✓</span>
          {/if}
        </button>
      {/each}
    </div>
  {/if}
</div>
