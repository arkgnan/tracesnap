<script lang="ts" generics="T">
    import type { Snippet } from "svelte";

    interface Props {
        items: T[];
        itemHeight?: number;
        overscan?: number;
        maxHeightClass?: string;
        getKey?: (item: T, index: number) => string | number;
        row: Snippet<[T, number]>;
    }

    let {
        items = [],
        itemHeight = 40,
        overscan = 6,
        maxHeightClass = "h-64",
        getKey,
        row,
    }: Props = $props();

    let scrollTop = $state(0);
    let viewportHeight = $state(260);
    let containerEl: HTMLDivElement | null = $state(null);

    let totalHeight = $derived(items.length * itemHeight);

    let startIndex = $derived(
        Math.max(0, Math.floor(scrollTop / itemHeight) - overscan),
    );

    let visibleCount = $derived(
        Math.ceil(viewportHeight / itemHeight) + overscan * 2,
    );

    let endIndex = $derived(Math.min(items.length, startIndex + visibleCount));

    let visibleSlice = $derived(items.slice(startIndex, endIndex));
    let offsetY = $derived(startIndex * itemHeight);

    function handleScroll() {
        if (containerEl) {
            scrollTop = containerEl.scrollTop;
        }
    }

    $effect(() => {
        if (!containerEl) return;
        viewportHeight = containerEl.clientHeight || 260;
        const ro = new ResizeObserver(() => {
            if (containerEl) {
                viewportHeight = containerEl.clientHeight || 260;
            }
        });
        ro.observe(containerEl);
        return () => ro.disconnect();
    });
</script>

<div
    bind:this={containerEl}
    onscroll={handleScroll}
    class="overflow-y-auto relative pr-1 {maxHeightClass}"
>
    <div style="height: {totalHeight}px; position: relative; width: 100%;">
        <div
            style="transform: translateY({offsetY}px); position: absolute; top: 0; left: 0; right: 0;"
            class="flex flex-col gap-1"
        >
            {#each visibleSlice as item, idx (getKey ? getKey(item, startIndex + idx) : startIndex + idx)}
                {@render row(item, startIndex + idx)}
            {/each}
        </div>
    </div>
</div>
