<script lang="ts">
    import DropdownSelect from "./DropdownSelect.svelte";
    import type { adb } from "../../../wailsjs/go/models";

    interface Props {
        appVersion: string;
        isRecording: boolean;
        isStopping: boolean;
        recordingSeconds: number;
        recordingPreset: string;
        recordingPresets: readonly { value: string; label: string }[];
        connectedLabel: string;
        devices: adb.MobileDevice[];
        capturing: boolean;
        loadingDevices: boolean;
        hasUnreadWhatsNew: boolean;
        onPresetChange: (val: string) => void;
        onStartRecord: (mode: "desktop" | "mobile", serial?: string) => void;
        onStopRecord: () => void;
        onTakeScreenshot: () => void;
        onDisconnect: () => void;
        onRefresh: () => void;
        onOpenWirelessQR: () => void;
        onOpenSettings: () => void;
        onOpenRoadmap: () => void;
        onOpenWhatsNew: () => void;
    }

    let {
        appVersion,
        isRecording,
        isStopping,
        recordingSeconds,
        recordingPreset,
        recordingPresets,
        connectedLabel,
        devices,
        capturing,
        loadingDevices,
        hasUnreadWhatsNew,
        onPresetChange,
        onStartRecord,
        onStopRecord,
        onTakeScreenshot,
        onDisconnect,
        onRefresh,
        onOpenWirelessQR,
        onOpenSettings,
        onOpenRoadmap,
        onOpenWhatsNew,
    }: Props = $props();

    function formatDuration(sec: number): string {
        const m = Math.floor(sec / 60)
            .toString()
            .padStart(2, "0");
        const s = (sec % 60).toString().padStart(2, "0");
        return `${m}:${s}`;
    }
</script>

<header
    class="sticky top-0 z-40 w-full flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 bg-slate-900 border-b border-slate-800"
>
    <div class="flex items-center gap-2.5">
        <span class="text-base font-bold tracking-tight text-sky-400">
            TraceSnap
        </span>
        <button
            onclick={onOpenWhatsNew}
            class="text-[11px] px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 border border-slate-700 flex items-center gap-1.5 transition cursor-pointer"
            title="Lihat catatan pembaruan (What's New)"
        >
            <span>v{appVersion}</span>
            {#if hasUnreadWhatsNew}
                <span class="w-1.5 h-1.5 rounded-full bg-sky-400 animate-ping"
                ></span>
            {/if}
        </button>
    </div>

    <div class="flex flex-wrap items-center gap-2">
        {#if isRecording}
            <button
                onclick={onStopRecord}
                disabled={isStopping}
                class="px-3.5 py-1.5 rounded-lg text-xs font-bold bg-rose-600 hover:bg-rose-500 disabled:bg-amber-600 disabled:cursor-wait text-white flex items-center gap-2 {isStopping
                    ? ''
                    : 'animate-pulse'} cursor-pointer"
            >
                <span class="w-2 h-2 rounded-full bg-white"></span>
                <span>
                    {isStopping
                        ? "Processing..."
                        : `Stop REC (${formatDuration(recordingSeconds)})`}
                </span>
            </button>
        {:else if connectedLabel}
            <DropdownSelect
                value={recordingPreset}
                options={recordingPresets}
                onchange={onPresetChange}
                sizeClass="text-xs"
                minWidthClass="min-w-[215px]"
                menuWidthClass="w-64"
                buttonClass="bg-slate-800 hover:bg-slate-700 text-slate-200 border-slate-700"
                ariaLabel="Preset kualitas rekaman"
            />
            <button
                onclick={() => onStartRecord("desktop")}
                class="px-3 py-1.5 rounded-lg text-xs font-semibold bg-rose-600/20 hover:bg-rose-600 text-rose-300 hover:text-white border border-rose-500/40 transition cursor-pointer"
                title="Rekam Layar Desktop dengan Hardware Acceleration"
            >
                ● Rec Desktop
            </button>
        {/if}

        {#if !isRecording && devices.find((d) => d.state === "device")}
            {@const readyDev = devices.find((d) => d.state === "device")!}
            <button
                onclick={() => onStartRecord("mobile", readyDev.serial)}
                class="px-3 py-1.5 rounded-lg text-xs font-semibold bg-indigo-600/20 hover:bg-indigo-600 text-indigo-300 hover:text-white border border-indigo-500/40 transition cursor-pointer"
                title="Rekam Layar HP Android (Zero-Copy H.264 Remux)"
            >
                ● Rec Mobile
            </button>
        {/if}

        {#if connectedLabel}
            <button
                onclick={onTakeScreenshot}
                disabled={capturing}
                class="px-3.5 py-1.5 rounded-lg text-xs font-semibold bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white transition cursor-pointer"
            >
                {capturing ? "Capturing..." : "Snap Screenshot"}
            </button>

            <button
                onclick={onDisconnect}
                class="px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-rose-950/80 text-slate-300 hover:text-rose-300 border border-slate-700 hover:border-rose-800 transition cursor-pointer"
            >
                Disconnect
            </button>
        {/if}

        <button
            onclick={onRefresh}
            disabled={loadingDevices}
            class="px-3.5 py-1.5 rounded-lg text-xs font-semibold bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-slate-950 transition cursor-pointer"
        >
            {loadingDevices ? "Scanning..." : "Refresh"}
        </button>

        <button
            onclick={onOpenWirelessQR}
            class="px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition cursor-pointer"
            title="Hubungkan Android via Wi-Fi QR Code (Android 11+)"
        >
            Wireless QR
        </button>

        <div class="h-4 w-px bg-slate-800 mx-0.5"></div>

        <button
            onclick={onOpenRoadmap}
            class="px-2.5 py-1.5 rounded-lg text-xs font-medium bg-slate-800/80 hover:bg-slate-700 text-indigo-300 border border-slate-700 transition cursor-pointer"
            title="Roadmap & Voting Fitur"
        >
            Roadmap
        </button>

        <button
            onclick={onOpenSettings}
            class="px-2.5 py-1.5 rounded-lg text-xs font-medium bg-slate-800/80 hover:bg-slate-700 text-slate-200 border border-slate-700 transition cursor-pointer"
            title="Pengaturan Path Browser, Penyimpanan & Mode Portable"
        >
            ⚙ Settings
        </button>
    </div>
</header>
