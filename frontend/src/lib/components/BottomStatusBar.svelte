<script lang="ts">
    import { BrowserOpenURL } from "../../../wailsjs/runtime/runtime";
    import type { sysbin, config } from "../../../wailsjs/go/models";

    interface Props {
        sysStatus: sysbin.EnvironmentStatus | null;
        activeEncoderLabel: string;
        storeInfo: config.StoreInfo | null;
        onOpenRoadmap: () => void;
        onOpenSettings: () => void;
    }

    let {
        sysStatus,
        activeEncoderLabel,
        storeInfo,
        onOpenRoadmap,
        onOpenSettings,
    }: Props = $props();

    let showDonateMenu = $state(false);
    let donateWrapEl: HTMLDivElement | null = $state(null);

    const donateLinks = [
        {
            label: "GitHub Sponsors",
            url: "https://github.com/sponsors/arkgnan",
        },
        // {
        //     label: "Ko-fi",
        //     url: "https://ko-fi.com/arkgnan",
        // },
        // {
        //     label: "Trakteer",
        //     url: "https://trakteer.id/arkgnan",
        // },
        {
            label: "PayPal",
            url: "https://paypal.me/dediananto",
        },
    ] as const;

    $effect(() => {
        if (!showDonateMenu) return;
        const onPointerDown = (ev: PointerEvent) => {
            if (donateWrapEl && !donateWrapEl.contains(ev.target as Node)) {
                showDonateMenu = false;
            }
        };
        const onKeyDown = (ev: KeyboardEvent) => {
            if (ev.key === "Escape") showDonateMenu = false;
        };
        document.addEventListener("pointerdown", onPointerDown, true);
        document.addEventListener("keydown", onKeyDown, true);
        return () => {
            document.removeEventListener("pointerdown", onPointerDown, true);
            document.removeEventListener("keydown", onKeyDown, true);
        };
    });
</script>

<footer
    class="sticky bottom-0 w-full z-40 px-4 py-1.5 bg-slate-900 border-t border-slate-800 flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-400"
>
    <div class="flex flex-wrap items-center gap-3">
        <span>OS: {sysStatus?.os ?? "-"} ({sysStatus?.arch ?? "-"})</span>
        <span>• ADB: {sysStatus?.adb?.available ? "Ready" : "Missing"}</span>
        <span>
            • scrcpy: {sysStatus?.scrcpy?.available ? "Ready" : "Missing"}
        </span>
        <span>
            • FFmpeg: {sysStatus?.ffmpeg?.available ? "Ready" : "Missing"}
        </span>
        <span>
            • Encoder: {activeEncoderLabel || "Detecting..."}
        </span>
    </div>

    <div class="flex items-center gap-2">
        <button
            onclick={onOpenRoadmap}
            class="px-2.5 py-0.5 rounded border border-slate-700 bg-slate-800/80 hover:bg-slate-700 text-indigo-300 text-[11px] font-medium cursor-pointer transition"
            title="Roadmap & Feature Voting"
        >
            Roadmap
        </button>

        <div class="relative" bind:this={donateWrapEl}>
            <button
                onclick={() => (showDonateMenu = !showDonateMenu)}
                class="px-2.5 py-0.5 rounded border border-pink-500/35 bg-pink-950/30 hover:bg-pink-900/40 text-pink-300 text-[11px] font-medium cursor-pointer transition"
                title="Support TraceSnap open-source development"
            >
                ♥ Donate
            </button>

            {#if showDonateMenu}
                <div
                    class="absolute right-0 bottom-full mb-1.5 w-44 rounded-lg bg-slate-900 border border-slate-700 shadow-2xl py-1 z-50 flex flex-col"
                >
                    <div
                        class="px-3 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400 border-b border-slate-800"
                    >
                        Support TraceSnap
                    </div>
                    {#each donateLinks as item (item.url)}
                        <button
                            onclick={() => {
                                showDonateMenu = false;
                                BrowserOpenURL(item.url);
                            }}
                            class="px-3 py-1.5 text-left text-xs text-slate-200 hover:bg-slate-800 hover:text-pink-300 flex items-center justify-between cursor-pointer"
                        >
                            <span>{item.label}</span>
                            <span class="text-[10px] text-slate-500">↗</span>
                        </button>
                    {/each}
                </div>
            {/if}
        </div>

        <button
            onclick={onOpenSettings}
            class="px-2.5 py-0.5 rounded border text-[11px] font-medium cursor-pointer transition {storeInfo?.isPortable
                ? 'bg-emerald-950/60 text-emerald-300 border-emerald-700/60 hover:bg-emerald-900/60'
                : 'bg-slate-800 text-slate-200 border-slate-700 hover:bg-slate-700'}"
            title={storeInfo?.configPath
                ? `Settings (${storeInfo.isPortable ? "Portable Mode" : "Standard"}) — ${storeInfo.configPath}`
                : "Browser Paths, Storage & Portable Mode Settings"}
        >
            {storeInfo?.isPortable ? "● ⚙ Settings (Portable)" : "⚙ Settings"}
        </button>

        <!-- <span class="text-slate-500 hidden sm:inline">
            TraceSnap Local-First Inspector
        </span> -->
    </div>
</footer>
