<script lang="ts">
    import { ClipboardSetText } from "../../../wailsjs/runtime/runtime";
    import type { protocol } from "../../../wailsjs/go/models";
    import type { NetworkError } from "../types";
    import DropdownSelect from "./DropdownSelect.svelte";

    interface KVRow {
        id: string;
        enabled: boolean;
        key: string;
        value: string;
    }

    interface Props {
        netErr: NetworkError | null;
        replaying: boolean;
        replayResult: protocol.ReplayResponse | null;
        onClose: () => void;
        onSend: (req: protocol.ReplayRequest) => Promise<void>;
        onAttachToReport: (summary: string) => void;
    }

    let {
        netErr,
        replaying,
        replayResult,
        onClose,
        onSend,
        onAttachToReport,
    }: Props = $props();

    const methodOptions = [
        { value: "GET", label: "GET" },
        { value: "POST", label: "POST" },
        { value: "PUT", label: "PUT" },
        { value: "PATCH", label: "PATCH" },
        { value: "DELETE", label: "DELETE" },
        { value: "OPTIONS", label: "OPTIONS" },
        { value: "HEAD", label: "HEAD" },
    ] as const;

    let method = $state("POST");
    let baseURL = $state("");
    let queryRows = $state<KVRow[]>([]);
    let headerRows = $state<KVRow[]>([]);
    let bodyText = $state("");
    let mode = $state<"backend" | "browser">("backend");

    let showOriginalFailure = $state(false);
    let showQuerySection = $state(true);
    let showHeadersSection = $state(true);
    let showBodySection = $state(true);
    let curlCopied = $state(false);
    let attachedSuccess = $state(false);
    let formatError = $state("");
    let lastLoadedId = "";
    let rowSeq = 0;

    function splitUrlAndQuery(rawUrl: string): {
        cleanBase: string;
        params: KVRow[];
    } {
        try {
            const u = new URL(rawUrl);
            const params: KVRow[] = [];
            u.searchParams.forEach((v, k) => {
                params.push({
                    id: `q-${++rowSeq}`,
                    enabled: true,
                    key: k,
                    value: v,
                });
            });
            u.search = "";
            return { cleanBase: u.toString(), params };
        } catch {
            const qIdx = rawUrl.indexOf("?");
            if (qIdx === -1) return { cleanBase: rawUrl, params: [] };
            const cleanBase = rawUrl.slice(0, qIdx);
            const sp = new URLSearchParams(rawUrl.slice(qIdx + 1));
            const params: KVRow[] = [];
            sp.forEach((v, k) => {
                params.push({
                    id: `q-${++rowSeq}`,
                    enabled: true,
                    key: k,
                    value: v,
                });
            });
            return { cleanBase, params };
        }
    }

    function resetFromNetErr(target: NetworkError) {
        method = (target.method || "GET").toUpperCase();
        const { cleanBase, params } = splitUrlAndQuery(target.url || "");
        baseURL = cleanBase;
        queryRows = params;
        headerRows = Object.entries(target.requestHeaders ?? {}).map(
            ([k, v]) => ({
                id: `h-${++rowSeq}`,
                enabled: true,
                key: k,
                value: v,
            }),
        );
        bodyText = target.requestPayload || "";
        formatError = "";
        curlCopied = false;
        attachedSuccess = false;
    }

    $effect(() => {
        if (netErr && netErr.id !== lastLoadedId) {
            lastLoadedId = netErr.id;
            resetFromNetErr(netErr);
        }
        if (!netErr) {
            lastLoadedId = "";
        }
    });

    let activeQueryCount = $derived(
        queryRows.filter((r) => r.enabled && r.key.trim() !== "").length,
    );
    let activeHeaderCount = $derived(
        headerRows.filter((r) => r.enabled && r.key.trim() !== "").length,
    );

    function buildActiveMaps(): {
        queryParams: Record<string, string>;
        headers: Record<string, string>;
    } {
        const queryParams: Record<string, string> = {};
        for (const r of queryRows) {
            if (r.enabled && r.key.trim()) {
                queryParams[r.key.trim()] = r.value;
            }
        }
        const headers: Record<string, string> = {};
        for (const r of headerRows) {
            if (r.enabled && r.key.trim()) {
                headers[r.key.trim()] = r.value;
            }
        }
        return { queryParams, headers };
    }

    function buildFullUrl(
        base: string,
        qMap: Record<string, string>,
    ): string {
        const entries = Object.entries(qMap);
        if (entries.length === 0) return base.trim();
        const sp = new URLSearchParams();
        for (const [k, v] of entries) sp.set(k, v);
        const sep = base.includes("?") ? "&" : "?";
        return `${base.trim()}${sep}${sp.toString()}`;
    }

    function shellEscapeSingle(s: string): string {
        return `'${s.replace(/'/g, `'\\''`)}'`;
    }

    function buildCurlCommand(): string {
        const { queryParams, headers } = buildActiveMaps();
        const finalUrl = buildFullUrl(baseURL, queryParams);
        const parts = [`curl -X ${method} ${shellEscapeSingle(finalUrl)}`];
        for (const [k, v] of Object.entries(headers)) {
            parts.push(`  -H ${shellEscapeSingle(`${k}: ${v}`)}`);
        }
        if (bodyText && method !== "GET" && method !== "HEAD") {
            parts.push(`  --data-raw ${shellEscapeSingle(bodyText)}`);
        }
        return parts.join(" \\\n");
    }

    async function handleCopyCurl() {
        await ClipboardSetText(buildCurlCommand());
        curlCopied = true;
        setTimeout(() => (curlCopied = false), 2200);
    }

    function handleFormatJSON() {
        formatError = "";
        if (!bodyText.trim()) return;
        try {
            bodyText = JSON.stringify(JSON.parse(bodyText), null, 2);
        } catch (err: any) {
            formatError = `Invalid JSON: ${err?.message || err}`;
        }
    }

    function formatBytes(str: string): string {
        const bytes = new TextEncoder().encode(str || "").length;
        if (bytes < 1024) return `${bytes} B`;
        return `${(bytes / 1024).toFixed(1)} KB`;
    }

    async function handleTriggerSend() {
        if (!baseURL.trim()) return;
        const { queryParams, headers } = buildActiveMaps();
        await onSend({
            method,
            url: baseURL.trim(),
            queryParams,
            headers,
            body: bodyText,
            mode,
        });
    }

    function handleAttachResult() {
        if (!replayResult) return;
        const { queryParams } = buildActiveMaps();
        const finalUrl = buildFullUrl(baseURL, queryParams);
        const summary = [
            `- **Replayed Request:** \`${method} ${finalUrl}\` _(via ${replayResult.modeUsed})_`,
            `- **Result:** \`${replayResult.status} ${replayResult.statusText}\` • Duration: \`${replayResult.durationMs} ms\` • Size: \`${formatBytes(replayResult.body)}\``,
            replayResult.body
                ? `- **Response Snippet:** \`${replayResult.body.slice(0, 320).replace(/\s+/g, " ")}\``
                : "",
        ]
            .filter(Boolean)
            .join("\n");
        onAttachToReport(summary);
        attachedSuccess = true;
        setTimeout(() => (attachedSuccess = false), 2500);
    }
</script>

{#if netErr}
    <div
        class="fixed inset-0 z-50 bg-slate-950/85 backdrop-blur-sm flex items-center justify-center p-4 text-left"
    >
        <div
            class="bg-slate-900 border border-slate-700 rounded-xl max-w-3xl w-full max-h-[92vh] flex flex-col shadow-2xl overflow-hidden"
        >
            <!-- Top Header -->
            <div
                class="flex items-center justify-between px-4 py-3 border-b border-slate-800"
            >
                <div class="flex items-center gap-2.5">
                    <h3 class="text-sm font-semibold text-slate-100">
                        Failed Request Inspector &amp; Replay
                    </h3>
                    <span
                        class="px-2 py-0.5 rounded text-[11px] font-mono font-bold bg-rose-500/20 text-rose-300 border border-rose-500/30"
                    >
                        Original: {netErr.status || "ERR"}
                        {netErr.statusText}
                    </span>
                </div>
                <button
                    onclick={onClose}
                    class="text-slate-400 hover:text-white cursor-pointer px-1.5"
                >
                    ✕
                </button>
            </div>

            <!-- Request Bar: [Method] [Base URL] [Reset] [Send] -->
            <div
                class="px-4 py-2.5 bg-slate-950/80 border-b border-slate-800 flex flex-wrap items-center gap-2"
            >
                <DropdownSelect
                    value={method}
                    options={methodOptions}
                    onchange={(val) => (method = val)}
                    sizeClass="text-xs font-mono font-bold"
                    minWidthClass="min-w-[88px]"
                    menuWidthClass="w-28"
                    buttonClass="bg-slate-900 text-amber-300 border-slate-700 hover:border-amber-500/50"
                    ariaLabel="HTTP Method"
                />

                <input
                    type="text"
                    bind:value={baseURL}
                    placeholder="https://api.example.test/v1/endpoint"
                    class="flex-1 min-w-[200px] bg-slate-900 border border-slate-700 rounded-md px-2.5 py-1.5 text-xs font-mono text-slate-100 focus:outline-none focus:border-sky-500"
                />

                <button
                    onclick={() => resetFromNetErr(netErr)}
                    class="px-2.5 py-1.5 rounded-md text-xs bg-slate-800 hover:bg-slate-700 text-slate-300 border border-slate-700 cursor-pointer"
                    title="Restore original captured request state"
                >
                    Reset
                </button>

                <button
                    onclick={handleTriggerSend}
                    disabled={replaying}
                    class="px-3.5 py-1.5 rounded-md text-xs font-semibold bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-slate-950 cursor-pointer"
                >
                    {replaying ? "Sending..." : "Send"}
                </button>
            </div>

            <!-- Body Content -->
            <div class="p-4 flex-1 overflow-y-auto flex flex-col gap-3 text-xs">
                <!-- Original Failure Details Collapsible -->
                {#if netErr.responseBody || netErr.statusText}
                    <div
                        class="bg-rose-950/25 border border-rose-900/50 rounded-lg overflow-hidden"
                    >
                        <button
                            onclick={() =>
                                (showOriginalFailure = !showOriginalFailure)}
                            class="w-full px-3 py-1.5 flex items-center justify-between text-left text-[11px] font-semibold text-rose-300 hover:bg-rose-950/40 cursor-pointer"
                        >
                            <span>
                                {showOriginalFailure ? "▾" : "▸"} Original Captured
                                Error Response ({netErr.durationMs} ms • {formatBytes(
                                    netErr.responseBody || "",
                                )})
                            </span>
                            <span class="font-mono text-[10px] text-rose-400">
                                {showOriginalFailure ? "Hide" : "Show Detail"}
                            </span>
                        </button>
                        {#if showOriginalFailure}
                            <pre
                                class="max-h-32 overflow-auto p-2.5 bg-slate-950/90 border-t border-rose-900/40 font-mono text-[11px] text-rose-200">{netErr.responseBody ||
                                    "(Empty response body)"}</pre>
                        {/if}
                    </div>
                {/if}

                <!-- Collapsible 1: URL Query Parameters -->
                <div
                    class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden"
                >
                    <div
                        class="px-3 py-1.5 bg-slate-900/80 flex items-center justify-between"
                    >
                        <button
                            onclick={() =>
                                (showQuerySection = !showQuerySection)}
                            class="text-[11px] font-semibold text-slate-200 cursor-pointer"
                        >
                            {showQuerySection ? "▾" : "▸"} URL Query Parameters ({activeQueryCount}
                            active)
                        </button>
                        <button
                            onclick={() => {
                                showQuerySection = true;
                                queryRows = [
                                    ...queryRows,
                                    {
                                        id: `q-${++rowSeq}`,
                                        enabled: true,
                                        key: "",
                                        value: "",
                                    },
                                ];
                            }}
                            class="text-[11px] text-sky-400 hover:text-sky-300 cursor-pointer"
                        >
                            + Add Param
                        </button>
                    </div>
                    {#if showQuerySection}
                        <div class="p-2.5 flex flex-col gap-1.5">
                            {#if queryRows.length === 0}
                                <span class="text-[11px] text-slate-500">
                                    No query parameters.
                                </span>
                            {:else}
                                {#each queryRows as row (row.id)}
                                    <div class="flex items-center gap-1.5">
                                        <input
                                            type="checkbox"
                                            bind:checked={row.enabled}
                                            class="accent-sky-500 cursor-pointer"
                                        />
                                        <input
                                            type="text"
                                            bind:value={row.key}
                                            placeholder="param_key"
                                            class="w-36 bg-slate-900 border border-slate-700 rounded px-2 py-1 font-mono text-[11px] text-slate-200"
                                        />
                                        <input
                                            type="text"
                                            bind:value={row.value}
                                            placeholder="value"
                                            class="flex-1 bg-slate-900 border border-slate-700 rounded px-2 py-1 font-mono text-[11px] text-slate-200"
                                        />
                                        <button
                                            onclick={() =>
                                                (queryRows = queryRows.filter(
                                                    (q) => q.id !== row.id,
                                                ))}
                                            class="px-1.5 py-0.5 text-slate-500 hover:text-rose-400 cursor-pointer"
                                        >
                                            ✕
                                        </button>
                                    </div>
                                {/each}
                            {/if}
                        </div>
                    {/if}
                </div>

                <!-- Collapsible 2: Request Headers -->
                <div
                    class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden"
                >
                    <div
                        class="px-3 py-1.5 bg-slate-900/80 flex items-center justify-between"
                    >
                        <button
                            onclick={() =>
                                (showHeadersSection = !showHeadersSection)}
                            class="text-[11px] font-semibold text-slate-200 cursor-pointer"
                        >
                            {showHeadersSection ? "▾" : "▸"} Request Headers ({activeHeaderCount}
                            active)
                        </button>
                        <button
                            onclick={() => {
                                showHeadersSection = true;
                                headerRows = [
                                    ...headerRows,
                                    {
                                        id: `h-${++rowSeq}`,
                                        enabled: true,
                                        key: "",
                                        value: "",
                                    },
                                ];
                            }}
                            class="text-[11px] text-sky-400 hover:text-sky-300 cursor-pointer"
                        >
                            + Add Header
                        </button>
                    </div>
                    {#if showHeadersSection}
                        <div
                            class="p-2.5 flex flex-col gap-1.5 max-h-40 overflow-y-auto"
                        >
                            {#if headerRows.length === 0}
                                <span class="text-[11px] text-slate-500">
                                    No custom headers.
                                </span>
                            {:else}
                                {#each headerRows as row (row.id)}
                                    <div class="flex items-center gap-1.5">
                                        <input
                                            type="checkbox"
                                            bind:checked={row.enabled}
                                            class="accent-sky-500 cursor-pointer"
                                        />
                                        <input
                                            type="text"
                                            bind:value={row.key}
                                            placeholder="Header-Name"
                                            class="w-40 bg-slate-900 border border-slate-700 rounded px-2 py-1 font-mono text-[11px] text-sky-300"
                                        />
                                        <input
                                            type="text"
                                            bind:value={row.value}
                                            placeholder="Header value"
                                            class="flex-1 bg-slate-900 border border-slate-700 rounded px-2 py-1 font-mono text-[11px] text-slate-200"
                                        />
                                        <button
                                            onclick={() =>
                                                (headerRows = headerRows.filter(
                                                    (h) => h.id !== row.id,
                                                ))}
                                            class="px-1.5 py-0.5 text-slate-500 hover:text-rose-400 cursor-pointer"
                                        >
                                            ✕
                                        </button>
                                    </div>
                                {/each}
                            {/if}
                        </div>
                    {/if}
                </div>

                <!-- Collapsible 3: Body / Payload -->
                <div
                    class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden"
                >
                    <div
                        class="px-3 py-1.5 bg-slate-900/80 flex items-center justify-between"
                    >
                        <button
                            onclick={() => (showBodySection = !showBodySection)}
                            class="text-[11px] font-semibold text-slate-200 cursor-pointer"
                        >
                            {showBodySection ? "▾" : "▸"} Body / Payload ({formatBytes(
                                bodyText,
                            )})
                        </button>
                        <button
                            onclick={handleFormatJSON}
                            class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-amber-300 border border-slate-700 cursor-pointer"
                        >
                            Format JSON
                        </button>
                    </div>
                    {#if showBodySection}
                        <div class="p-2.5 flex flex-col gap-1">
                            <textarea
                                rows="4"
                                bind:value={bodyText}
                                placeholder={'{"key": "value"}'}
                                class="w-full bg-slate-900 border border-slate-700 rounded p-2 font-mono text-xs text-slate-200 focus:outline-none focus:border-sky-500"
                            ></textarea>
                            {#if formatError}
                                <span class="text-[11px] text-rose-400">
                                    {formatError}
                                </span>
                            {/if}
                        </div>
                    {/if}
                </div>

                <!-- Execution Mode + Copy as cURL -->
                <div
                    class="flex flex-wrap items-center justify-between gap-2 bg-slate-950/70 border border-slate-800 rounded-lg px-3 py-2"
                >
                    <div class="flex flex-wrap items-center gap-4 text-slate-300">
                        <span class="text-[11px] text-slate-400 font-medium">
                            Execution Mode:
                        </span>
                        <label class="flex items-center gap-1.5 cursor-pointer">
                            <input
                                type="radio"
                                bind:group={mode}
                                value="backend"
                                class="accent-sky-500"
                            />
                            <span>Send via Backend (No CORS)</span>
                        </label>
                        <label class="flex items-center gap-1.5 cursor-pointer">
                            <input
                                type="radio"
                                bind:group={mode}
                                value="browser"
                                class="accent-sky-500"
                            />
                            <span>Send via Active Browser Context</span>
                        </label>
                    </div>

                    <button
                        onclick={handleCopyCurl}
                        class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] font-mono text-sky-300 border border-slate-700 cursor-pointer"
                    >
                        {curlCopied ? "✓ Copied cURL!" : "Copy as cURL"}
                    </button>
                </div>

                <!-- Replay Response Panel -->
                {#if replayResult}
                    <div
                        class="bg-slate-950 border border-slate-800 rounded-lg p-3 flex flex-col gap-2"
                    >
                        <div
                            class="flex flex-wrap items-center justify-between gap-2"
                        >
                            <div class="flex items-center gap-2">
                                <span
                                    class="font-mono font-bold {replayResult.status >=
                                        200 && replayResult.status < 300
                                        ? 'text-emerald-400'
                                        : 'text-rose-400'}"
                                >
                                    {replayResult.status
                                        ? `[ ${replayResult.status} ${replayResult.statusText} ]`
                                        : "[ Request Error ]"}
                                </span>
                                <span class="text-slate-400">
                                    • Duration: {replayResult.durationMs} ms • Size:
                                    {formatBytes(replayResult.body || "")} • via {replayResult.modeUsed}
                                </span>
                            </div>

                            <button
                                onclick={handleAttachResult}
                                class="px-2.5 py-1 rounded text-[11px] font-medium bg-emerald-600/20 hover:bg-emerald-600 text-emerald-300 hover:text-white border border-emerald-500/40 transition cursor-pointer"
                            >
                                {attachedSuccess
                                    ? "✓ Attached to Bug Report!"
                                    : "+ Attach to Bug Report"}
                            </button>
                        </div>

                        {#if replayResult.headers && Object.keys(replayResult.headers).length > 0}
                            <div
                                class="text-[11px] font-mono text-slate-400 truncate"
                            >
                                content-type: {replayResult.headers[
                                    "Content-Type"
                                ] ||
                                    replayResult.headers["content-type"] ||
                                    "-"}
                            </div>
                        {/if}

                        {#if replayResult.error}
                            <div class="text-rose-300 font-mono">
                                {replayResult.error}
                            </div>
                        {:else}
                            <pre
                                class="max-h-44 overflow-auto bg-slate-900 p-2 rounded text-[11px] font-mono text-slate-200">{replayResult
                                    .body.length > 100_000
                                    ? replayResult.body.slice(0, 100_000) +
                                      `\n\n… [truncated in UI preview — ${replayResult.body.length} chars total]`
                                    : replayResult.body}</pre>
                        {/if}
                    </div>
                {/if}
            </div>
        </div>
    </div>
{/if}
