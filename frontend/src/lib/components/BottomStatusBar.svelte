<script lang="ts">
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

        <button
            onclick={onOpenSettings}
            class="px-2.5 py-0.5 rounded border text-[11px] font-medium cursor-pointer transition {storeInfo?.isPortable
                ? 'bg-emerald-950/60 text-emerald-300 border-emerald-700/60 hover:bg-emerald-900/60'
                : 'bg-slate-800 text-slate-200 border-slate-700 hover:bg-slate-700'}"
            title={storeInfo?.configPath
                ? `Settings (${storeInfo.isPortable ? 'Portable Mode' : 'Standard'}) — ${storeInfo.configPath}`
                : "Browser Paths, Storage & Portable Mode Settings"}
        >
            {storeInfo?.isPortable ? "● ⚙ Settings (Portable)" : "⚙ Settings"}
        </button>

        <span class="text-slate-500 hidden sm:inline">
            TraceSnap Local-First Inspector
        </span>
    </div>
</footer>
