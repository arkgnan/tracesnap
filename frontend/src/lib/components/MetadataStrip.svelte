<script lang="ts">
    import DropdownSelect from "./DropdownSelect.svelte";
    import { parseUserAgentSummary, type ViewportMetrics } from "../types";

    interface Props {
        connectedLabel: string;
        connectedURL: string;
        metadata: ViewportMetrics | null;
        networkProfile: string;
        isDesktopSession?: boolean;
        viewportPreset?: string;
        viewportOptions?: readonly { value: string; label: string }[];
        statusMessage: string;
        onNetworkChange: (profile: string) => void;
        onViewportChange?: (preset: string) => void;
        onClearSiteData: () => void;
    }

    let {
        connectedLabel,
        connectedURL,
        metadata,
        networkProfile,
        isDesktopSession = false,
        viewportPreset = "native",
        viewportOptions = [],
        statusMessage,
        onNetworkChange,
        onViewportChange,
        onClearSiteData,
    }: Props = $props();

    const networkOptions = [
        { value: "online", label: "Online" },
        { value: "fast-3g", label: "Fast 3G" },
        { value: "slow-3g", label: "Slow 3G" },
        { value: "offline", label: "Offline" },
    ] as const;

    let uaInfo = $derived(parseUserAgentSummary(metadata?.userAgent));
</script>

{#if connectedLabel}
    <div
        class="flex flex-wrap items-center justify-between gap-2 px-4 py-2 bg-emerald-950/35 border-b border-emerald-800/60 text-xs"
    >
        <div class="flex items-center gap-2 min-w-0">
            <span
                class="w-2 h-2 rounded-full bg-emerald-400 animate-pulse shrink-0"
            ></span>
            <span class="font-semibold text-emerald-300 shrink-0">
                {connectedLabel}
            </span>
            {#if uaInfo.osSummary || uaInfo.browserVersion}
                <span class="text-slate-300 shrink-0 hidden sm:inline">
                    • {[uaInfo.osSummary, uaInfo.browserVersion]
                        .filter(Boolean)
                        .join(" • ")}
                </span>
            {/if}
            {#if metadata}
                <span class="text-slate-400 shrink-0">
                    • {metadata.width}×{metadata.height}px (DPR {metadata.devicePixelRatio})
                </span>
            {/if}
            <span class="truncate text-slate-400 hidden md:inline">
                • {connectedURL}
            </span>
        </div>

        <div class="flex flex-wrap items-center gap-2 shrink-0">
            {#if isDesktopSession && viewportOptions.length > 0 && onViewportChange}
                <div class="flex items-center gap-1.5 text-slate-300">
                    <span class="text-slate-400">Viewport:</span>
                    <DropdownSelect
                        value={viewportPreset}
                        options={viewportOptions}
                        onchange={onViewportChange}
                        sizeClass="text-xs"
                        minWidthClass="min-w-[138px]"
                        menuWidthClass="w-48"
                        buttonClass="bg-slate-900 hover:bg-slate-800 text-slate-200 border-slate-700 hover:border-slate-600"
                        ariaLabel="Select desktop viewport preset"
                    />
                </div>
            {/if}

            <div class="flex items-center gap-1.5 text-slate-300">
                <span class="text-slate-400">Net:</span>
                <DropdownSelect
                    value={networkProfile}
                    options={networkOptions}
                    onchange={onNetworkChange}
                    sizeClass="text-xs"
                    minWidthClass="min-w-[96px]"
                    menuWidthClass="w-32"
                    buttonClass="bg-slate-900 hover:bg-slate-800 text-slate-200 border-slate-700 hover:border-slate-600"
                    ariaLabel="Select network profile"
                />
            </div>

            <button
                onclick={onClearSiteData}
                class="px-2.5 py-0.5 rounded bg-slate-900 hover:bg-amber-950/60 text-amber-300 border border-slate-700 hover:border-amber-700 transition cursor-pointer"
            >
                Clear Site Data
            </button>
        </div>
    </div>
{:else if statusMessage}
    <div
        class="px-4 py-1.5 bg-slate-900/70 border-b border-slate-800 text-xs text-slate-400"
    >
        {statusMessage}
    </div>
{/if}
