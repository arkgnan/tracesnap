<script lang="ts">
    import { config } from "../../../wailsjs/go/models";
    import DropdownSelect from "./DropdownSelect.svelte";

    const browserEngineOptions = [
        { value: "chromium", label: "Chromium (CDP)" },
        { value: "gecko", label: "Firefox / Gecko [Beta]" },
    ] as const;

    interface Props {
        open: boolean;
        cfg: config.AppConfig;
        storeInfo: config.StoreInfo | null;
        onClose: () => void;
        onSave: (updated: config.AppConfig) => Promise<void>;
        onChooseDir: (title: string) => Promise<string>;
        onChooseExe: () => Promise<string>;
        onEnablePortable: () => Promise<void>;
        onDisablePortable: () => Promise<void>;
    }

    let {
        open,
        cfg,
        storeInfo,
        onClose,
        onSave,
        onChooseDir,
        onChooseExe,
        onEnablePortable,
        onDisablePortable,
    }: Props = $props();

    let draft = $state<config.AppConfig>(
        new config.AppConfig({
            customBrowsers: [],
            defaultSaveDir: "",
            defaultRecordingDir: "",
            defaultScreenshotDir: "",
            defaultLogDir: "",
            defaultPreset: "standard_1080p30",
            showcaseAlwaysOnTop: true,
            lastSeenVersion: "",
            votedFeatureIds: [],
        }),
    );

    let newBrowserName = $state("");
    let newBrowserPath = $state("");
    let newBrowserEngine = $state<"chromium" | "gecko">("chromium");
    let saving = $state(false);
    let wasOpen = false;

    $effect(() => {
        if (open && !wasOpen && cfg) {
            draft = config.AppConfig.createFrom({
                ...cfg,
                customBrowsers: [...(cfg.customBrowsers ?? [])],
                votedFeatureIds: [...(cfg.votedFeatureIds ?? [])],
            });
            newBrowserName = "";
            newBrowserPath = "";
            newBrowserEngine = "chromium";
        }
        wasOpen = open;
    });

    function addBrowser() {
        if (!newBrowserName.trim() || !newBrowserPath.trim()) return;
        draft.customBrowsers = [
            ...draft.customBrowsers,
            config.CustomBrowserEntry.createFrom({
                id: `custom-${Date.now()}`,
                name: newBrowserName.trim(),
                path: newBrowserPath.trim(),
                engine: newBrowserEngine,
            }),
        ];
        newBrowserName = "";
        newBrowserPath = "";
        newBrowserEngine = "chromium";
    }

    function removeBrowser(id: string) {
        draft.customBrowsers = draft.customBrowsers.filter((b) => b.id !== id);
    }

    async function handleSaveClick() {
        if (newBrowserName.trim() && newBrowserPath.trim()) {
            addBrowser();
        }
        saving = true;
        try {
            await onSave(draft);
            onClose();
        } finally {
            saving = false;
        }
    }
</script>

{#if open}
    <div
        class="fixed inset-0 z-50 bg-slate-950/85 backdrop-blur-sm flex items-center justify-center p-4"
    >
        <div
            class="bg-slate-900 border border-slate-700 rounded-xl max-w-2xl w-full max-h-[90vh] flex flex-col shadow-2xl overflow-hidden text-left"
        >
            <div
                class="flex items-center justify-between px-4 py-3 border-b border-slate-800"
            >
                <div>
                    <h3 class="text-sm font-semibold text-slate-100">
                        TraceSnap Settings
                    </h3>
                    <p
                        class="text-[11px] text-slate-400 font-mono truncate max-w-lg"
                    >
                        Config: {storeInfo?.configPath ?? "-"}
                    </p>
                </div>
                <button
                    onclick={onClose}
                    class="text-slate-400 hover:text-white cursor-pointer"
                >
                    ✕
                </button>
            </div>

            <div class="p-4 flex-1 overflow-y-auto flex flex-col gap-4 text-xs">
                <!-- Portable Mode -->
                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3 flex items-center justify-between gap-3"
                >
                    <div>
                        <div class="font-semibold text-slate-200">
                            Portable Mode (Windows / Linux)
                        </div>
                        <p class="text-[11px] text-slate-400 mt-0.5">
                            Stores <code class="text-sky-400">
                                config.json
                            </code>
                            and captures in the
                            <code class="text-sky-400">./data/</code> folder next
                            to the executable file.
                        </p>
                    </div>
                    {#if storeInfo?.isPortable}
                        <div class="flex items-center gap-2 shrink-0">
                            <span
                                class="px-2.5 py-1 rounded bg-emerald-500/20 text-emerald-300 border border-emerald-500/40 font-semibold"
                            >
                                ✓ Active
                            </span>
                            <button
                                onclick={onDisablePortable}
                                class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-rose-950/80 text-slate-300 hover:text-rose-300 border border-slate-700 hover:border-rose-800 font-medium transition cursor-pointer"
                                title="Move config.json back to the standard OS directory"
                            >
                                Disable
                            </button>
                        </div>
                    {:else}
                        <button
                            onclick={onEnablePortable}
                            class="px-3 py-1.5 rounded-lg bg-sky-500/20 hover:bg-sky-500 text-sky-300 hover:text-slate-950 border border-sky-500/40 font-semibold transition cursor-pointer shrink-0"
                        >
                            Enable ./data
                        </button>
                    {/if}
                </div>

                <!-- Default Storage Paths -->
                <div class="flex flex-col gap-2.5">
                    <div
                        class="text-[11px] font-semibold uppercase text-slate-400"
                    >
                        Default Storage Locations
                    </div>

                    <div class="flex flex-col gap-1">
                        <span class="text-slate-300">
                            Screen Recording Folder (.mp4)
                        </span>
                        <div class="flex items-center gap-2">
                            <input
                                type="text"
                                bind:value={draft.defaultRecordingDir}
                                class="flex-1 bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 font-mono text-slate-200"
                            />
                            <button
                                onclick={async () => {
                                    const p = await onChooseDir(
                                        "Select Screen Recording Folder",
                                    );
                                    if (p) draft.defaultRecordingDir = p;
                                }}
                                class="px-3 py-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer"
                            >
                                Browse...
                            </button>
                        </div>
                    </div>

                    <div class="flex flex-col gap-1">
                        <span class="text-slate-300">
                            Screenshot Folder (.png)
                        </span>
                        <div class="flex items-center gap-2">
                            <input
                                type="text"
                                bind:value={draft.defaultScreenshotDir}
                                class="flex-1 bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 font-mono text-slate-200"
                            />
                            <button
                                onclick={async () => {
                                    const p = await onChooseDir(
                                        "Select Screenshot Folder",
                                    );
                                    if (p) draft.defaultScreenshotDir = p;
                                }}
                                class="px-3 py-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer"
                            >
                                Browse...
                            </button>
                        </div>
                    </div>

                    <div class="flex flex-col gap-1">
                        <span class="text-slate-300">
                            Log Export Folder (.json)
                        </span>
                        <div class="flex items-center gap-2">
                            <input
                                type="text"
                                bind:value={draft.defaultLogDir}
                                class="flex-1 bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 font-mono text-slate-200"
                            />
                            <button
                                onclick={async () => {
                                    const p = await onChooseDir(
                                        "Select Log Export Folder",
                                    );
                                    if (p) draft.defaultLogDir = p;
                                }}
                                class="px-3 py-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer"
                            >
                                Browse...
                            </button>
                        </div>
                    </div>
                </div>

                <!-- Custom Browser Paths -->
                <div class="flex flex-col gap-2">
                    <div
                        class="text-[11px] font-semibold uppercase text-slate-400"
                    >
                        Custom Browser Path (Chromium / Gecko Portable)
                    </div>

                    {#if draft.customBrowsers.length > 0}
                        <div class="flex flex-col gap-1.5">
                            {#each draft.customBrowsers as cb (cb.id)}
                                <div
                                    class="flex items-center justify-between gap-2 bg-slate-950 border border-slate-800 rounded px-3 py-1.5"
                                >
                                    <div class="min-w-0">
                                        <div
                                            class="font-semibold text-slate-200 flex items-center gap-1.5"
                                        >
                                            <span>{cb.name}</span>
                                            <span
                                                class="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-300 uppercase"
                                            >
                                                {cb.engine || "chromium"}
                                            </span>
                                        </div>
                                        <div
                                            class="text-[11px] font-mono text-slate-400 truncate"
                                        >
                                            {cb.path}
                                        </div>
                                    </div>
                                    <button
                                        onclick={() => removeBrowser(cb.id)}
                                        class="text-rose-400 hover:text-rose-300 px-2 py-1 cursor-pointer"
                                    >
                                        Remove
                                    </button>
                                </div>
                            {/each}
                        </div>
                    {/if}

                    <div class="flex flex-wrap items-center gap-1.5 pt-1">
                        <input
                            type="text"
                            bind:value={newBrowserName}
                            placeholder="Name (e.g., Ungoogled Chromium)"
                            class="w-44 bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 text-slate-200"
                        />
                        <DropdownSelect
                            value={newBrowserEngine}
                            options={browserEngineOptions}
                            onchange={(val) => (newBrowserEngine = val)}
                            sizeClass="text-xs"
                            paddingClass="px-2.5 py-1.5"
                            minWidthClass="min-w-[170px]"
                            menuWidthClass="w-52"
                            alignClass="left-0"
                            menuPosition="top"
                            ariaLabel="Select custom browser engine"
                        />
                        <input
                            type="text"
                            bind:value={newBrowserPath}
                            placeholder="/usr/bin/chromium or C:\...\chrome.exe"
                            class="flex-1 min-w-[160px] bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 font-mono text-slate-200"
                        />
                        <button
                            onclick={async () => {
                                const exe = await onChooseExe();
                                if (exe) newBrowserPath = exe;
                            }}
                            class="px-2.5 py-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer"
                        >
                            Choose File...
                        </button>
                        <button
                            onclick={addBrowser}
                            class="px-3 py-1.5 rounded bg-emerald-600 hover:bg-emerald-500 text-white font-semibold cursor-pointer"
                        >
                            + Add
                        </button>
                    </div>
                </div>
            </div>

            <div
                class="flex items-center justify-end gap-2 px-4 py-3 border-t border-slate-800 bg-slate-900"
            >
                <button
                    onclick={onClose}
                    class="px-3 py-1.5 rounded-lg text-xs bg-slate-800 hover:bg-slate-700 text-slate-300 cursor-pointer"
                >
                    Cancel
                </button>
                <button
                    onclick={handleSaveClick}
                    disabled={saving}
                    class="px-4 py-1.5 rounded-lg text-xs font-semibold bg-sky-500 hover:bg-sky-400 text-slate-950 cursor-pointer"
                >
                    {saving ? "Saving..." : "Save Settings"}
                </button>
            </div>
        </div>
    </div>
{/if}
