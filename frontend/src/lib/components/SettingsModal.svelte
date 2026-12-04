<script lang="ts">
    import { config } from "../../../wailsjs/go/models";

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
    let saving = $state(false);

    $effect(() => {
        if (open && cfg) {
            draft = config.AppConfig.createFrom({
                ...cfg,
                customBrowsers: [...(cfg.customBrowsers ?? [])],
                votedFeatureIds: [...(cfg.votedFeatureIds ?? [])],
            });
        }
    });

    function addBrowser() {
        if (!newBrowserName.trim() || !newBrowserPath.trim()) return;
        draft.customBrowsers = [
            ...draft.customBrowsers,
            {
                id: `custom-${Date.now()}`,
                name: newBrowserName.trim(),
                path: newBrowserPath.trim(),
            },
        ];
        newBrowserName = "";
        newBrowserPath = "";
    }

    function removeBrowser(id: string) {
        draft.customBrowsers = draft.customBrowsers.filter((b) => b.id !== id);
    }

    async function handleSaveClick() {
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
                        Pengaturan TraceSnap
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
                <!-- Mode Portable -->
                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3 flex items-center justify-between gap-3"
                >
                    <div>
                        <div class="font-semibold text-slate-200">
                            Mode Portable (Windows / Linux)
                        </div>
                        <p class="text-[11px] text-slate-400 mt-0.5">
                            Menyimpan <code class="text-sky-400">
                                config.json
                            </code>
                            dan hasil tangkapan di folder
                            <code class="text-sky-400">./data/</code> berdampingan
                            dengan file executable.
                        </p>
                    </div>
                    {#if storeInfo?.isPortable}
                        <div class="flex items-center gap-2 shrink-0">
                            <span
                                class="px-2.5 py-1 rounded bg-emerald-500/20 text-emerald-300 border border-emerald-500/40 font-semibold"
                            >
                                ✓ Aktif
                            </span>
                            <button
                                onclick={onDisablePortable}
                                class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-rose-950/80 text-slate-300 hover:text-rose-300 border border-slate-700 hover:border-rose-800 font-medium transition cursor-pointer"
                                title="Pindahkan kembali config.json ke direktori standar OS"
                            >
                                Nonaktifkan
                            </button>
                        </div>
                    {:else}
                        <button
                            onclick={onEnablePortable}
                            class="px-3 py-1.5 rounded-lg bg-sky-500/20 hover:bg-sky-500 text-sky-300 hover:text-slate-950 border border-sky-500/40 font-semibold transition cursor-pointer shrink-0"
                        >
                            Aktifkan ./data
                        </button>
                    {/if}
                </div>

                <!-- Default Storage Paths -->
                <div class="flex flex-col gap-2.5">
                    <div
                        class="text-[11px] font-semibold uppercase text-slate-400"
                    >
                        Lokasi Penyimpanan Default
                    </div>

                    <div class="flex flex-col gap-1">
                        <span class="text-slate-300">
                            Folder Screen Recording (.mp4)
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
                                        "Pilih Folder Screen Recording",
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
                            Folder Screenshot (.png)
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
                                        "Pilih Folder Screenshot",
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
                            Folder Export Log (.json)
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
                                        "Pilih Folder Export Log",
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
                        Custom Browser Path (Chromium / Portable Browser)
                    </div>

                    {#if draft.customBrowsers.length > 0}
                        <div class="flex flex-col gap-1.5">
                            {#each draft.customBrowsers as cb}
                                <div
                                    class="flex items-center justify-between gap-2 bg-slate-950 border border-slate-800 rounded px-3 py-1.5"
                                >
                                    <div class="min-w-0">
                                        <div
                                            class="font-semibold text-slate-200"
                                        >
                                            {cb.name}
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
                                        Hapus
                                    </button>
                                </div>
                            {/each}
                        </div>
                    {/if}

                    <div class="flex flex-wrap items-center gap-1.5 pt-1">
                        <input
                            type="text"
                            bind:value={newBrowserName}
                            placeholder="Nama (misal: Ungoogled Chromium)"
                            class="w-48 bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 text-slate-200"
                        />
                        <input
                            type="text"
                            bind:value={newBrowserPath}
                            placeholder="/usr/bin/chromium atau C:\...\chrome.exe"
                            class="flex-1 min-w-[180px] bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 font-mono text-slate-200"
                        />
                        <button
                            onclick={async () => {
                                const exe = await onChooseExe();
                                if (exe) newBrowserPath = exe;
                            }}
                            class="px-2.5 py-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer"
                        >
                            Pilih File...
                        </button>
                        <button
                            onclick={addBrowser}
                            class="px-3 py-1.5 rounded bg-emerald-600 hover:bg-emerald-500 text-white font-semibold cursor-pointer"
                        >
                            + Tambah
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
                    Batal
                </button>
                <button
                    onclick={handleSaveClick}
                    disabled={saving}
                    class="px-4 py-1.5 rounded-lg text-xs font-semibold bg-sky-500 hover:bg-sky-400 text-slate-950 cursor-pointer"
                >
                    {saving ? "Menyimpan..." : "Simpan Pengaturan"}
                </button>
            </div>
        </div>
    </div>
{/if}
