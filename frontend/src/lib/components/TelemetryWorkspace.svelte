<script lang="ts">
    import VirtualList from "./VirtualList.svelte";
    import type { ConsoleEntry, NetworkError, ViewportMetrics } from "../types";
    import type { protocol } from "../../../wailsjs/go/models";

    interface Props {
        connectedLabel: string;
        connectedURL: string;
        metadata: ViewportMetrics | null;
        networkProfile: string;
        networkErrors: NetworkError[];
        consoleLogs: ConsoleEntry[];
        isPickingElement: boolean;
        pickedElement: protocol.DOMElementState | null;
        editInnerText: string;
        editOuterHTML: string;
        newAttrName: string;
        newAttrValue: string;
        domDiff: protocol.DOMPatch | null;
        onOpenReplayDrawer: (err: NetworkError) => void;
        onStartDOMPicker: () => Promise<void>;
        onCancelDOMPicker: () => Promise<void>;
        onResetDOMElement: () => Promise<void>;
        onUpdateDOMText: (text: string) => Promise<void>;
        onUpdateDOMAttribute: (key: string, val: string) => Promise<void>;
        onRemoveDOMAttribute: (key: string) => Promise<void>;
        onUpdateDOMHTML: (html: string) => Promise<void>;
        onClearTelemetry: () => void;
        onExportLogs: () => Promise<void>;
    }

    let {
        connectedLabel,
        connectedURL,
        metadata,
        networkProfile,
        networkErrors,
        consoleLogs,
        isPickingElement,
        pickedElement,
        editInnerText = $bindable(),
        editOuterHTML = $bindable(),
        newAttrName = $bindable(),
        newAttrValue = $bindable(),
        domDiff,
        onOpenReplayDrawer,
        onStartDOMPicker,
        onCancelDOMPicker,
        onResetDOMElement,
        onUpdateDOMText,
        onUpdateDOMAttribute,
        onRemoveDOMAttribute,
        onUpdateDOMHTML,
        onClearTelemetry,
        onExportLogs,
    }: Props = $props();

    let activeTab = $state<"network" | "console" | "dom" | "session">(
        "network",
    );
    let consoleFilter = $state<"all" | "error" | "warning">("all");
    let searchQuery = $state<string>("");

    let filteredNetwork = $derived(
        searchQuery.trim() === ""
            ? networkErrors
            : networkErrors.filter((n) =>
                  n.url.toLowerCase().includes(searchQuery.toLowerCase()),
              ),
    );

    let filteredConsole = $derived(
        consoleLogs.filter((c) => {
            const matchLevel =
                consoleFilter === "all" || c.level === consoleFilter;
            const matchText =
                searchQuery.trim() === "" ||
                c.message.toLowerCase().includes(searchQuery.toLowerCase());
            return matchLevel && matchText;
        }),
    );

    function formatTime(ts: number): string {
        return new Date(ts).toLocaleTimeString("id-ID", { hour12: false });
    }
</script>

<section
    class="bg-slate-900/80 border border-slate-800 rounded-xl flex flex-col flex-1 min-h-[250px] overflow-hidden"
>
    <!-- Tab Bar -->
    <div
        class="flex flex-wrap items-center justify-between gap-2 px-4 py-2 border-b border-slate-800 bg-slate-900"
    >
        <div class="flex flex-wrap items-center gap-1.5">
            <button
                onclick={() => (activeTab = "network")}
                class="px-3 py-1 rounded-md text-xs font-medium transition cursor-pointer {activeTab ===
                'network'
                    ? 'bg-rose-500/20 text-rose-300 border border-rose-500/40'
                    : 'text-slate-400 hover:text-slate-200'}"
            >
                1. Failed Requests ({networkErrors.length})
            </button>

            <button
                onclick={() => (activeTab = "console")}
                class="px-3 py-1 rounded-md text-xs font-medium transition cursor-pointer {activeTab ===
                'console'
                    ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40'
                    : 'text-slate-400 hover:text-slate-200'}"
            >
                2. Console Logs ({consoleLogs.length})
            </button>

            <button
                onclick={() => (activeTab = "dom")}
                class="px-3 py-1 rounded-md text-xs font-medium transition cursor-pointer {activeTab ===
                'dom'
                    ? 'bg-emerald-500/20 text-emerald-300 border border-emerald-500/40'
                    : 'text-slate-400 hover:text-slate-200'}"
            >
                3. DOM Inspector
            </button>

            <button
                onclick={() => (activeTab = "session")}
                class="px-3 py-1 rounded-md text-xs font-medium transition cursor-pointer {activeTab ===
                'session'
                    ? 'bg-indigo-500/20 text-indigo-300 border border-indigo-500/40'
                    : 'text-slate-400 hover:text-slate-200'}"
            >
                4. Environment & Export
            </button>
        </div>

        <div class="flex items-center gap-2">
            {#if activeTab === "network" || activeTab === "console"}
                <input
                    type="text"
                    bind:value={searchQuery}
                    placeholder="Filter log / URL..."
                    class="bg-slate-950 border border-slate-700 rounded px-2.5 py-0.5 text-xs text-slate-200 w-40 focus:outline-none focus:border-sky-500"
                />
            {/if}

            {#if activeTab === "console"}
                <div class="flex items-center gap-1 text-[11px]">
                    {#each ["all", "error", "warning"] as lvl}
                        <button
                            onclick={() => (consoleFilter = lvl as any)}
                            class="px-2 py-0.5 rounded capitalize cursor-pointer {consoleFilter ===
                            lvl
                                ? 'bg-slate-700 text-white'
                                : 'text-slate-400 hover:text-slate-200'}"
                        >
                            {lvl}
                        </button>
                    {/each}
                </div>
            {/if}

            {#if networkErrors.length > 0 || consoleLogs.length > 0}
                <button
                    onclick={onClearTelemetry}
                    class="px-2 py-0.5 rounded text-[11px] bg-slate-800 hover:bg-slate-700 text-slate-300 border border-slate-700 cursor-pointer"
                    title="Bersihkan daftar log dan request"
                >
                    Clear
                </button>
            {/if}
        </div>
    </div>

    <!-- Tab Content -->
    <div class="flex-1 p-3 font-mono text-xs overflow-hidden flex flex-col">
        {#if activeTab === "network"}
            {#if filteredNetwork.length === 0}
                <p class="text-slate-500 text-center py-8 font-sans">
                    Belum ada request gagal (4xx / 5xx) yang cocok dengan
                    filter.
                </p>
            {:else}
                <VirtualList
                    items={filteredNetwork}
                    itemHeight={42}
                    maxHeightClass="flex-1 min-h-[210px] max-h-[340px]"
                >
                    {#snippet row(err)}
                        <div
                            class="h-[38px] flex items-center justify-between gap-3 px-3 rounded bg-slate-950/90 border border-rose-900/50"
                        >
                            <div class="flex items-center gap-2.5 min-w-0">
                                <span
                                    class="px-1.5 py-0.5 rounded bg-rose-500/20 text-rose-300 font-bold shrink-0"
                                >
                                    {err.method}
                                    {err.status || "ERR"}
                                </span>
                                <span class="truncate text-slate-200">
                                    {err.url}
                                </span>
                            </div>
                            <div class="flex items-center gap-2 shrink-0">
                                <span class="text-slate-500">
                                    {err.durationMs} ms
                                </span>
                                <button
                                    onclick={() => onOpenReplayDrawer(err)}
                                    class="px-2 py-0.5 rounded bg-amber-500/20 hover:bg-amber-500 text-amber-300 hover:text-slate-950 border border-amber-500/40 font-sans font-medium transition cursor-pointer"
                                >
                                    Edit & Resend
                                </button>
                            </div>
                        </div>
                    {/snippet}
                </VirtualList>
            {/if}
        {:else if activeTab === "console"}
            {#if filteredConsole.length === 0}
                <p class="text-slate-500 text-center py-8 font-sans">
                    Belum ada log console yang tertangkap.
                </p>
            {:else}
                <VirtualList
                    items={filteredConsole}
                    itemHeight={38}
                    maxHeightClass="flex-1 min-h-[210px] max-h-[340px]"
                >
                    {#snippet row(item)}
                        <div
                            class="h-[34px] px-2.5 rounded border flex items-center justify-between gap-2 {item.level ===
                            'error'
                                ? 'bg-rose-950/30 border-rose-900/50 text-rose-200'
                                : item.level === 'warning'
                                  ? 'bg-amber-950/30 border-amber-900/50 text-amber-200'
                                  : 'bg-slate-950/70 border-slate-800/80 text-slate-300'}"
                        >
                            <span class="truncate">{item.message}</span>
                            <span class="text-[10px] text-slate-500 shrink-0">
                                {formatTime(item.timestamp)}
                            </span>
                        </div>
                    {/snippet}
                </VirtualList>
            {/if}
        {:else if activeTab === "dom"}
            <div class="font-sans flex flex-col gap-3 overflow-y-auto pr-1">
                <div class="flex items-center justify-between gap-2">
                    <div class="flex items-center gap-2">
                        {#if !isPickingElement}
                            <button
                                onclick={onStartDOMPicker}
                                disabled={!connectedLabel}
                                class="px-3.5 py-1.5 rounded-lg bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-slate-950 text-xs font-semibold cursor-pointer"
                            >
                                Pick Element on Page
                            </button>
                        {:else}
                            <button
                                onclick={onCancelDOMPicker}
                                class="px-3.5 py-1.5 rounded-lg bg-amber-500/20 text-amber-300 border border-amber-500/50 text-xs font-semibold animate-pulse cursor-pointer"
                            >
                                Klik elemen di browser / HP... (Batal)
                            </button>
                        {/if}
                    </div>

                    {#if pickedElement}
                        <div class="flex items-center gap-2">
                            <button
                                onclick={onResetDOMElement}
                                disabled={!domDiff?.hasChanges}
                                class="px-2.5 py-1 rounded-md text-xs font-medium border transition cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed bg-amber-500/15 hover:bg-amber-500 text-amber-300 hover:text-slate-950 border-amber-500/40"
                            >
                                Reset Element
                            </button>

                            <span class="text-xs font-mono text-emerald-300">
                                Selected: &lt;{pickedElement.tagName}&gt;
                            </span>
                        </div>
                    {/if}
                </div>

                {#if pickedElement}
                    <div
                        class="bg-slate-950 border border-slate-800 rounded-lg p-3 flex flex-col gap-3"
                    >
                        <div class="flex flex-col gap-1">
                            <span
                                class="text-[11px] font-semibold uppercase text-slate-400"
                            >
                                Text Content (innerText)
                            </span>
                            <div class="flex items-center gap-2">
                                <input
                                    type="text"
                                    bind:value={editInnerText}
                                    class="flex-1 bg-slate-900 border border-slate-700 rounded px-2.5 py-1 text-xs font-mono text-slate-100"
                                />
                                <button
                                    onclick={() =>
                                        onUpdateDOMText(editInnerText)}
                                    class="px-3 py-1 rounded bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer"
                                >
                                    Apply Text
                                </button>
                            </div>
                        </div>

                        <div class="flex flex-col gap-1.5">
                            <span
                                class="text-[11px] font-semibold uppercase text-slate-400"
                            >
                                Attributes
                            </span>
                            <div class="flex flex-col gap-1.5">
                                {#each Object.entries(pickedElement.attributes ?? {}) as [attrKey, attrVal]}
                                    <div class="flex items-center gap-1.5">
                                        <span
                                            class="w-28 truncate font-mono text-xs text-sky-300 bg-slate-900 px-2 py-1 rounded border border-slate-800"
                                        >
                                            {attrKey}
                                        </span>
                                        <input
                                            type="text"
                                            value={attrVal}
                                            onchange={(e) =>
                                                onUpdateDOMAttribute(
                                                    attrKey,
                                                    (
                                                        e.target as HTMLInputElement
                                                    ).value,
                                                )}
                                            class="flex-1 bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-100"
                                        />
                                        <button
                                            onclick={() =>
                                                onRemoveDOMAttribute(attrKey)}
                                            title="Hapus atribut"
                                            class="px-2 py-1 rounded bg-rose-950/60 hover:bg-rose-600 text-rose-300 hover:text-white text-xs cursor-pointer"
                                        >
                                            ✕
                                        </button>
                                    </div>
                                {/each}
                            </div>

                            <div class="flex items-center gap-1.5 pt-1">
                                <input
                                    type="text"
                                    bind:value={newAttrName}
                                    placeholder="attr (misal: disabled / type)"
                                    class="w-40 bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-200"
                                />
                                <input
                                    type="text"
                                    bind:value={newAttrValue}
                                    placeholder="value"
                                    class="flex-1 bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-200"
                                />
                                <button
                                    onclick={async () => {
                                        if (!newAttrName.trim()) return;
                                        await onUpdateDOMAttribute(
                                            newAttrName.trim(),
                                            newAttrValue,
                                        );
                                        newAttrName = "";
                                        newAttrValue = "";
                                    }}
                                    class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 text-xs cursor-pointer"
                                >
                                    + Add Attr
                                </button>
                            </div>
                        </div>

                        <div class="flex flex-col gap-1">
                            <div class="flex items-center justify-between">
                                <span
                                    class="text-[11px] font-semibold uppercase text-slate-400"
                                >
                                    Outer HTML
                                </span>
                                <button
                                    onclick={() =>
                                        onUpdateDOMHTML(editOuterHTML)}
                                    class="px-2.5 py-0.5 rounded bg-indigo-500/20 hover:bg-indigo-500 text-indigo-300 hover:text-white border border-indigo-500/40 text-[11px] cursor-pointer"
                                >
                                    Apply HTML
                                </button>
                            </div>
                            <textarea
                                rows="3"
                                bind:value={editOuterHTML}
                                class="w-full bg-slate-900 border border-slate-700 rounded p-2 text-xs font-mono text-slate-200"
                            ></textarea>
                        </div>

                        {#if domDiff?.hasChanges}
                            <div>
                                <div class="text-[11px] text-slate-400 mb-1">
                                    DOM Diff:
                                </div>
                                <pre
                                    class="text-[11px] font-mono bg-slate-900 p-2 rounded border border-slate-800 text-amber-300 overflow-x-auto">{domDiff.diffText}</pre>
                            </div>
                        {/if}
                    </div>
                {:else}
                    <p class="text-slate-500 text-xs">
                        Klik <strong>Pick Element on Page</strong> lalu arahkan kursor
                        dan klik elemen apa pun di browser desktop atau layar HP
                        untuk mengedit teks, atribut, atau HTML-nya secara langsung.
                    </p>
                {/if}
            </div>
        {:else}
            <!-- TAB 4: Environment & Telemetry Export -->
            <div class="font-sans flex flex-col gap-3 overflow-y-auto">
                <div
                    class="grid grid-cols-1 md:grid-cols-3 gap-3 bg-slate-950/80 border border-slate-800 rounded-lg p-3 text-xs"
                >
                    <div>
                        <div class="text-[11px] text-slate-500 uppercase">
                            Target Aktif
                        </div>
                        <div
                            class="font-semibold text-slate-200 mt-0.5 truncate"
                        >
                            {connectedLabel || "Tidak ada sesi aktif"}
                        </div>
                        <div
                            class="text-[11px] text-slate-400 font-mono truncate mt-0.5"
                        >
                            {connectedURL || "-"}
                        </div>
                    </div>

                    <div>
                        <div class="text-[11px] text-slate-500 uppercase">
                            Viewport & Network
                        </div>
                        <div class="font-semibold text-slate-200 mt-0.5">
                            {metadata
                                ? `${metadata.width}×${metadata.height}px (DPR ${metadata.devicePixelRatio})`
                                : "Belum terukur"}
                        </div>
                        <div class="text-[11px] text-sky-400 capitalize mt-0.5">
                            Profil Jaringan: {networkProfile}
                        </div>
                    </div>

                    <div>
                        <div class="text-[11px] text-slate-500 uppercase">
                            Ringkasan Telemetri
                        </div>
                        <div class="font-semibold text-slate-200 mt-0.5">
                            {networkErrors.length} Failed Requests • {consoleLogs.length}
                            Console Logs
                        </div>
                        <div class="text-[11px] text-slate-400 mt-0.5">
                            Buffer virtualized (hingga 5.000 baris)
                        </div>
                    </div>
                </div>

                <div class="flex items-center justify-between">
                    <span class="text-xs text-slate-400">
                        Ekspor seluruh log telemetri, DOM diff, dan metadata
                        sesi ke file JSON untuk dilampirkan ke bug report.
                    </span>
                    <button
                        onclick={onExportLogs}
                        class="px-3.5 py-1.5 rounded-lg text-xs font-semibold bg-indigo-600 hover:bg-indigo-500 text-white transition cursor-pointer shrink-0"
                    >
                        Export Bundle JSON...
                    </button>
                </div>
            </div>
        {/if}
    </div>
</section>
