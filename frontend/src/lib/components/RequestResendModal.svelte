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
        initialMode?: "detail" | "edit";
        replaying: boolean;
        replayResult: protocol.ReplayResponse | null;
        onClose: () => void;
        onSend: (req: protocol.ReplayRequest) => Promise<void>;
        onAttachToReport: (summary: string) => void;
    }

    let {
        netErr,
        initialMode = "detail",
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

    let viewMode = $state<"detail" | "edit">("detail");
    let detailTab = $state<"headers" | "request" | "response">("headers");
    let editTab = $state<"params" | "headers" | "body">("body");

    let method = $state("GET");
    let baseURL = $state("");
    let queryRows = $state<KVRow[]>([]);
    let headerRows = $state<KVRow[]>([]);
    let bodyText = $state("");
    let mode = $state<"backend" | "browser">("browser");
    let includeCredentials = $state(false);

    let prettyReqJSON = $state(true);
    let prettyResJSON = $state(true);
    let copiedTag = $state<string>("");
    let attachedSuccess = $state(false);
    let formatError = $state("");
    let lastLoadedKey = "";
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
        includeCredentials = false;
        formatError = "";
        copiedTag = "";
        attachedSuccess = false;
        detailTab = "headers";
        prettyReqJSON = true;
        prettyResJSON = true;

        if (
            bodyText.trim() !== "" ||
            method === "POST" ||
            method === "PUT" ||
            method === "PATCH"
        ) {
            editTab = "body";
        } else if (params.length > 0) {
            editTab = "params";
        } else {
            editTab = "headers";
        }
    }

    $effect(() => {
        if (netErr) {
            const nextKey = `${netErr.id}:${initialMode}`;
            if (nextKey !== lastLoadedKey) {
                lastLoadedKey = nextKey;
                viewMode = initialMode;
                resetFromNetErr(netErr);
            }
        } else {
            lastLoadedKey = "";
        }
    });

    let activeQueryCount = $derived(
        queryRows.filter((r) => r.enabled && r.key.trim() !== "").length,
    );
    let activeHeaderCount = $derived(
        headerRows.filter((r) => r.enabled && r.key.trim() !== "").length,
    );

    let sortedRespHeaders = $derived(
        Object.entries(netErr?.responseHeaders ?? {}).sort(([a], [b]) =>
            a.localeCompare(b),
        ),
    );
    let sortedReqHeaders = $derived(
        Object.entries(netErr?.requestHeaders ?? {}).sort(([a], [b]) =>
            a.localeCompare(b),
        ),
    );

    let detailQueryEntries = $derived(
        netErr ? splitUrlAndQuery(netErr.url || "").params : [],
    );

    function utf8ByteLength(str: string): number {
        return new TextEncoder().encode(str || "").length;
    }

    function formatByteCount(bytes: number): string {
        if (!bytes || bytes <= 0) return "0 B";
        if (bytes < 1024) return `${bytes} B`;
        if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
        return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
    }

    function formatBytes(str: string): string {
        return formatByteCount(utf8ByteLength(str));
    }

    function findHeaderCaseInsensitive(
        headers: Record<string, string> | undefined,
        name: string,
    ): string {
        if (!headers) return "";
        const target = name.toLowerCase();
        for (const [k, v] of Object.entries(headers)) {
            if (k.toLowerCase() === target) return v;
        }
        return "";
    }

    function inferResourceType(err: NetworkError): string {
        const ct =
            findHeaderCaseInsensitive(err.responseHeaders, "content-type") ||
            err.resourceType ||
            "";
        const low = ct.toLowerCase();
        if (low.includes("json")) return "json";
        if (low.includes("html")) return "html";
        if (low.includes("javascript") || low.includes("ecmascript")) {
            return "js";
        }
        if (low.includes("css")) return "css";
        if (low.includes("image/")) return "image";
        if (low.includes("font")) return "font";
        if (err.resourceType) return err.resourceType.toLowerCase();
        return "xhr";
    }

    function tryFormatJSON(raw: string): { isJSON: boolean; formatted: string } {
        const trimmed = (raw || "").trim();
        if (!trimmed || (trimmed[0] !== "{" && trimmed[0] !== "[")) {
            return { isJSON: false, formatted: raw };
        }
        try {
            return {
                isJSON: true,
                formatted: JSON.stringify(JSON.parse(trimmed), null, 2),
            };
        } catch {
            return { isJSON: false, formatted: raw };
        }
    }

    let detailSizeBytes = $derived.by(() => {
        if (!netErr) return 0;
        if (netErr.responseSize && netErr.responseSize > 0) {
            return netErr.responseSize;
        }
        return utf8ByteLength(netErr.responseBody || "");
    });

    let detailReqJSON = $derived(tryFormatJSON(netErr?.requestPayload || ""));
    let detailResJSON = $derived(tryFormatJSON(netErr?.responseBody || ""));

    async function copyWithBadge(tag: string, text: string) {
        await ClipboardSetText(text);
        copiedTag = tag;
        setTimeout(() => {
            if (copiedTag === tag) copiedTag = "";
        }, 2000);
    }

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

    function buildCurlCommand(useOriginal = false): string {
        if (useOriginal && netErr) {
            const m = (netErr.method || "GET").toUpperCase();
            const parts = [`curl -X ${m} ${shellEscapeSingle(netErr.url)}`];
            for (const [k, v] of Object.entries(netErr.requestHeaders ?? {})) {
                parts.push(`  -H ${shellEscapeSingle(`${k}: ${v}`)}`);
            }
            if (netErr.requestPayload && m !== "GET" && m !== "HEAD") {
                parts.push(
                    `  --data-raw ${shellEscapeSingle(netErr.requestPayload)}`,
                );
            }
            return parts.join(" \\\n");
        }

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

    function handleFormatJSON() {
        formatError = "";
        if (!bodyText.trim()) return;
        try {
            bodyText = JSON.stringify(JSON.parse(bodyText), null, 2);
        } catch (err: any) {
            formatError = `Invalid JSON: ${err?.message || err}`;
        }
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
            includeCredentials: mode === "browser" ? includeCredentials : false,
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

    function previewCap(text: string): string {
        if (text.length <= 100_000) return text;
        return (
            text.slice(0, 100_000) +
            `\n\n… [truncated in UI preview — ${text.length} chars total]`
        );
    }
</script>

{#if netErr}
    <div
        class="fixed inset-0 z-50 bg-slate-950/85 backdrop-blur-sm flex items-center justify-center p-4 text-left"
    >
        <div
            class="bg-slate-900 border border-slate-700 rounded-xl max-w-3xl w-full h-[90vh] max-h-[680px] flex flex-col shadow-2xl overflow-hidden"
        >
            <!-- Top Header with Detail / Edit & Resend Switcher -->
            <div
                class="flex items-center justify-between gap-3 px-4 py-2.5 border-b border-slate-800 shrink-0"
            >
                <div class="flex items-center gap-2.5 min-w-0">
                    <div
                        class="inline-flex items-center p-0.5 rounded-lg bg-slate-950 border border-slate-800 text-xs shrink-0"
                        role="group"
                        aria-label="Network modal view"
                    >
                        <button
                            onclick={() => (viewMode = "detail")}
                            class="px-2.5 py-1 rounded-md font-medium transition cursor-pointer {viewMode ===
                            'detail'
                                ? 'bg-sky-500/20 text-sky-300'
                                : 'text-slate-400 hover:text-slate-200'}"
                        >
                            Detail
                        </button>
                        <button
                            onclick={() => (viewMode = "edit")}
                            class="px-2.5 py-1 rounded-md font-medium transition cursor-pointer {viewMode ===
                            'edit'
                                ? 'bg-amber-500/20 text-amber-300'
                                : 'text-slate-400 hover:text-slate-200'}"
                        >
                            Edit &amp; Resend
                        </button>
                    </div>

                    <span
                        class="px-2 py-0.5 rounded text-[11px] font-mono font-bold bg-rose-500/20 text-rose-300 border border-rose-500/30 truncate"
                        title={netErr.statusText}
                    >
                        {netErr.status || "ERR"}
                        {netErr.statusText}
                    </span>
                </div>

                <button
                    onclick={onClose}
                    class="text-slate-400 hover:text-white cursor-pointer px-1.5 py-0.5 rounded hover:bg-slate-800 shrink-0"
                >
                    ✕
                </button>
            </div>

            {#if viewMode === "detail"}
                <!-- DETAIL MODE: Browser DevTools-style Network Inspector -->
                <div
                    class="px-4 py-2.5 bg-slate-950/85 border-b border-slate-800 flex flex-col gap-2 shrink-0 text-xs"
                >
                    <div
                        class="flex flex-wrap items-center justify-between gap-2"
                    >
                        <div class="flex flex-wrap items-center gap-1.5">
                            <span
                                class="px-2 py-0.5 rounded font-mono font-bold bg-slate-800 text-amber-300 border border-slate-700"
                            >
                                {(netErr.method || "GET").toUpperCase()}
                            </span>
                            <span
                                class="px-2 py-0.5 rounded font-mono font-bold bg-rose-500/20 text-rose-300 border border-rose-500/30"
                            >
                                {netErr.status || "ERR"}
                            </span>
                            <span
                                class="px-2 py-0.5 rounded font-mono bg-sky-500/15 text-sky-300 border border-sky-500/30"
                            >
                                Type: {inferResourceType(netErr)}
                            </span>
                            <span
                                class="px-2 py-0.5 rounded font-mono bg-slate-900 text-slate-300 border border-slate-800"
                            >
                                Size: {formatByteCount(detailSizeBytes)}
                            </span>
                            <span
                                class="px-2 py-0.5 rounded font-mono bg-slate-900 text-slate-300 border border-slate-800"
                            >
                                Duration: {netErr.durationMs} ms
                            </span>
                        </div>

                        <div class="flex items-center gap-1.5 shrink-0">
                            <button
                                onclick={() =>
                                    copyWithBadge("url", netErr?.url || "")}
                                class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-200 border border-slate-700 cursor-pointer"
                            >
                                {copiedTag === "url" ? "✓ Copied URL" : "Copy URL"}
                            </button>
                            <button
                                onclick={() =>
                                    copyWithBadge(
                                        "curl-detail",
                                        buildCurlCommand(true),
                                    )}
                                class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] font-mono text-sky-300 border border-slate-700 cursor-pointer"
                            >
                                {copiedTag === "curl-detail"
                                    ? "✓ Copied cURL"
                                    : "Copy cURL"}
                            </button>
                        </div>
                    </div>

                    <div
                        class="font-mono text-[11px] text-slate-200 break-all select-text bg-slate-900/80 border border-slate-800 rounded px-2.5 py-1.5"
                    >
                        {netErr.url}
                    </div>
                </div>

                <!-- DevTools Section Tabs -->
                <div
                    class="px-4 py-1.5 bg-slate-900/90 border-b border-slate-800 flex items-center gap-1.5 shrink-0 text-xs"
                >
                    {#each [{ id: "headers", label: `Headers (${sortedRespHeaders.length + sortedReqHeaders.length})` }, { id: "request", label: "Request" }, { id: "response", label: "Response" }] as tab (tab.id)}
                        <button
                            onclick={() =>
                                (detailTab = tab.id as
                                    | "headers"
                                    | "request"
                                    | "response")}
                            class="px-3 py-1 rounded-md font-medium transition cursor-pointer {detailTab ===
                            tab.id
                                ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40'
                                : 'text-slate-400 hover:text-slate-200'}"
                        >
                            {tab.label}
                        </button>
                    {/each}
                </div>

                <!-- Detail Tab Content -->
                <div
                    class="p-3.5 flex-1 min-h-0 overflow-y-auto flex flex-col gap-3 text-xs"
                >
                    {#if detailTab === "headers"}
                        <!-- General Summary -->
                        <section
                            class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden shrink-0"
                        >
                            <div
                                class="px-3 py-1.5 bg-slate-900/80 text-[11px] font-semibold text-slate-200"
                            >
                                General
                            </div>
                            <div
                                class="p-2.5 grid grid-cols-[120px_1fr] gap-x-3 gap-y-1.5 font-mono text-[11px] select-text"
                            >
                                <span class="text-slate-400">Request URL</span>
                                <span class="text-slate-200 break-all"
                                    >{netErr.url}</span
                                >
                                <span class="text-slate-400"
                                    >Request Method</span
                                >
                                <span class="text-amber-300"
                                    >{(netErr.method || "GET").toUpperCase()}</span
                                >
                                <span class="text-slate-400">Status Code</span>
                                <span class="text-rose-300">
                                    {netErr.status || "ERR"}
                                    {netErr.statusText}
                                </span>
                                <span class="text-slate-400">Type</span>
                                <span class="text-sky-300"
                                    >{inferResourceType(netErr)}</span
                                >
                                <span class="text-slate-400">Size</span>
                                <span class="text-slate-200"
                                    >{formatByteCount(detailSizeBytes)}</span
                                >
                                <span class="text-slate-400">Duration</span>
                                <span class="text-slate-200"
                                    >{netErr.durationMs} ms</span
                                >
                            </div>
                        </section>

                        <!-- Response Headers -->
                        <section
                            class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden shrink-0"
                        >
                            <div
                                class="px-3 py-1.5 bg-slate-900/80 text-[11px] font-semibold text-slate-200"
                            >
                                Response Headers ({sortedRespHeaders.length})
                            </div>
                            {#if sortedRespHeaders.length === 0}
                                <div class="p-2.5 text-[11px] text-slate-500">
                                    No response headers captured.
                                </div>
                            {:else}
                                <div
                                    class="p-2.5 grid grid-cols-[minmax(130px,auto)_1fr] gap-x-3 gap-y-1 font-mono text-[11px] select-text"
                                >
                                    {#each sortedRespHeaders as [k, v]}
                                        <span class="text-sky-300 break-all"
                                            >{k}:</span
                                        >
                                        <span class="text-slate-200 break-all"
                                            >{v}</span
                                        >
                                    {/each}
                                </div>
                            {/if}
                        </section>

                        <!-- Request Headers -->
                        <section
                            class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden shrink-0"
                        >
                            <div
                                class="px-3 py-1.5 bg-slate-900/80 text-[11px] font-semibold text-slate-200"
                            >
                                Request Headers ({sortedReqHeaders.length})
                            </div>
                            {#if sortedReqHeaders.length === 0}
                                <div class="p-2.5 text-[11px] text-slate-500">
                                    No request headers captured.
                                </div>
                            {:else}
                                <div
                                    class="p-2.5 grid grid-cols-[minmax(130px,auto)_1fr] gap-x-3 gap-y-1 font-mono text-[11px] select-text"
                                >
                                    {#each sortedReqHeaders as [k, v]}
                                        <span class="text-sky-300 break-all"
                                            >{k}:</span
                                        >
                                        <span class="text-slate-200 break-all"
                                            >{v}</span
                                        >
                                    {/each}
                                </div>
                            {/if}
                        </section>
                    {:else if detailTab === "request"}
                        {#if detailQueryEntries.length > 0}
                            <section
                                class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden shrink-0"
                            >
                                <div
                                    class="px-3 py-1.5 bg-slate-900/80 text-[11px] font-semibold text-slate-200"
                                >
                                    Query String Parameters ({detailQueryEntries.length})
                                </div>
                                <div
                                    class="p-2.5 grid grid-cols-[minmax(120px,auto)_1fr] gap-x-3 gap-y-1 font-mono text-[11px] select-text"
                                >
                                    {#each detailQueryEntries as q (q.id)}
                                        <span class="text-sky-300 break-all"
                                            >{q.key}:</span
                                        >
                                        <span class="text-slate-200 break-all"
                                            >{q.value}</span
                                        >
                                    {/each}
                                </div>
                            </section>
                        {/if}

                        <section
                            class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden shrink-0"
                        >
                            <div
                                class="px-3 py-1.5 bg-slate-900/80 flex items-center justify-between"
                            >
                                <span
                                    class="text-[11px] font-semibold text-slate-200"
                                >
                                    Request Payload ({formatBytes(
                                        netErr.requestPayload || "",
                                    )})
                                </span>
                                {#if netErr.requestPayload}
                                    <div class="flex items-center gap-1.5">
                                        {#if detailReqJSON.isJSON}
                                            <button
                                                onclick={() =>
                                                    (prettyReqJSON =
                                                        !prettyReqJSON)}
                                                class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-amber-300 border border-slate-700 cursor-pointer"
                                            >
                                                {prettyReqJSON
                                                    ? "Raw"
                                                    : "Pretty JSON"}
                                            </button>
                                        {/if}
                                        <button
                                            onclick={() =>
                                                copyWithBadge(
                                                    "req-body",
                                                    netErr?.requestPayload ||
                                                        "",
                                                )}
                                            class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-200 border border-slate-700 cursor-pointer"
                                        >
                                            {copiedTag === "req-body"
                                                ? "✓ Copied"
                                                : "Copy"}
                                        </button>
                                    </div>
                                {/if}
                            </div>
                            {#if !netErr.requestPayload}
                                <div class="p-3 text-[11px] text-slate-500">
                                    No request payload.
                                </div>
                            {:else}
                                <pre
                                    class="p-3 font-mono text-[11px] text-slate-200 overflow-auto max-h-80 select-text whitespace-pre-wrap break-all">{prettyReqJSON &&
                                    detailReqJSON.isJSON
                                        ? previewCap(detailReqJSON.formatted)
                                        : previewCap(netErr.requestPayload)}</pre>
                            {/if}
                        </section>
                    {:else}
                        <!-- Response Tab -->
                        {#if netErr.status === 0 && !netErr.responseBody}
                            <div
                                class="bg-rose-950/30 border border-rose-800/60 rounded-lg p-3.5 text-rose-200 font-mono text-xs shrink-0"
                            >
                                <div class="font-semibold text-rose-300 mb-1">
                                    Network Failure (No HTTP Response)
                                </div>
                                <div>
                                    {netErr.statusText ||
                                        "Request failed before receiving a server response."}
                                </div>
                            </div>
                        {:else}
                            <section
                                class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden shrink-0"
                            >
                                <div
                                    class="px-3 py-1.5 bg-slate-900/80 flex items-center justify-between"
                                >
                                    <span
                                        class="text-[11px] font-semibold text-slate-200"
                                    >
                                        Response Body ({formatByteCount(
                                            detailSizeBytes,
                                        )})
                                    </span>
                                    {#if netErr.responseBody}
                                        <div class="flex items-center gap-1.5">
                                            {#if detailResJSON.isJSON}
                                                <button
                                                    onclick={() =>
                                                        (prettyResJSON =
                                                            !prettyResJSON)}
                                                    class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-amber-300 border border-slate-700 cursor-pointer"
                                                >
                                                    {prettyResJSON
                                                        ? "Raw"
                                                        : "Pretty JSON"}
                                                </button>
                                            {/if}
                                            <button
                                                onclick={() =>
                                                    copyWithBadge(
                                                        "res-body",
                                                        netErr?.responseBody ||
                                                            "",
                                                    )}
                                                class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-200 border border-slate-700 cursor-pointer"
                                            >
                                                {copiedTag === "res-body"
                                                    ? "✓ Copied"
                                                    : "Copy"}
                                            </button>
                                        </div>
                                    {/if}
                                </div>
                                {#if !netErr.responseBody}
                                    <div class="p-3 text-[11px] text-slate-500">
                                        (Empty response body)
                                    </div>
                                {:else}
                                    <pre
                                        class="p-3 font-mono text-[11px] text-slate-200 overflow-auto max-h-96 select-text whitespace-pre-wrap break-all">{prettyResJSON &&
                                        detailResJSON.isJSON
                                            ? previewCap(detailResJSON.formatted)
                                            : previewCap(netErr.responseBody)}</pre>
                                {/if}
                            </section>
                        {/if}
                    {/if}
                </div>
            {:else}
                <!-- EDIT & RESEND MODE: Postman-style Replay Editor -->
                <!-- Request Bar: [Method] [Base URL] [Reset] [Send] -->
                <div
                    class="px-4 py-2.5 bg-slate-950/80 border-b border-slate-800 flex flex-wrap items-center gap-2 shrink-0"
                >
                    <DropdownSelect
                        value={method}
                        options={methodOptions}
                        onchange={(val) => (method = val)}
                        sizeClass="text-xs font-mono font-bold"
                        paddingClass="px-2.5 py-1.5"
                        minWidthClass="min-w-[88px]"
                        menuWidthClass="w-28"
                        buttonClass="h-8 rounded-md bg-slate-900 text-amber-300 border-slate-700 hover:border-amber-500/50"
                        ariaLabel="HTTP Method"
                    />

                    <input
                        type="text"
                        bind:value={baseURL}
                        placeholder="https://api.example.test/v1/endpoint"
                        class="flex-1 min-w-[200px] h-8 bg-slate-900 border border-slate-700 rounded-md px-2.5 text-xs font-mono text-slate-100 focus:outline-none focus:border-sky-500"
                    />

                    <button
                        onclick={() => resetFromNetErr(netErr)}
                        class="h-8 px-2.5 rounded-md text-xs bg-slate-800 hover:bg-slate-700 text-slate-300 border border-slate-700 cursor-pointer"
                        title="Restore original captured request state"
                    >
                        Reset
                    </button>

                    <button
                        onclick={handleTriggerSend}
                        disabled={replaying}
                        class="h-8 px-3.5 rounded-md text-xs font-semibold bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-slate-950 cursor-pointer"
                    >
                        {replaying ? "Sending..." : "Send"}
                    </button>
                </div>

                <!-- Scrollable Replay Workspace (every child shrink-0 so textarea never crushes) -->
                <div
                    class="p-3.5 flex-1 min-h-0 overflow-y-auto flex flex-col gap-3 text-xs"
                >
                    <!-- Tabbed Editor: Params | Headers | Body -->
                    <div
                        class="bg-slate-950/70 border border-slate-800 rounded-lg overflow-hidden shrink-0"
                    >
                        <div
                            class="px-3 py-1.5 bg-slate-900/80 border-b border-slate-800 flex flex-wrap items-center justify-between gap-2"
                        >
                            <div class="flex items-center gap-1.5">
                                <button
                                    onclick={() => (editTab = "params")}
                                    class="px-2.5 py-1 rounded text-[11px] font-semibold transition cursor-pointer {editTab ===
                                    'params'
                                        ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40'
                                        : 'text-slate-400 hover:text-slate-200'}"
                                >
                                    Params ({activeQueryCount})
                                </button>
                                <button
                                    onclick={() => (editTab = "headers")}
                                    class="px-2.5 py-1 rounded text-[11px] font-semibold transition cursor-pointer {editTab ===
                                    'headers'
                                        ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40'
                                        : 'text-slate-400 hover:text-slate-200'}"
                                >
                                    Headers ({activeHeaderCount})
                                </button>
                                <button
                                    onclick={() => (editTab = "body")}
                                    class="px-2.5 py-1 rounded text-[11px] font-semibold transition cursor-pointer {editTab ===
                                    'body'
                                        ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40'
                                        : 'text-slate-400 hover:text-slate-200'}"
                                >
                                    Body ({formatBytes(bodyText)})
                                </button>
                            </div>

                            {#if editTab === "params"}
                                <button
                                    onclick={() => {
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
                            {:else if editTab === "headers"}
                                <button
                                    onclick={() => {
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
                            {:else}
                                <button
                                    onclick={handleFormatJSON}
                                    class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-amber-300 border border-slate-700 cursor-pointer"
                                >
                                    Format JSON
                                </button>
                            {/if}
                        </div>

                        {#if editTab === "params"}
                            <div
                                class="p-2.5 flex flex-col gap-1.5 max-h-48 overflow-y-auto"
                            >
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
                                                    (queryRows =
                                                        queryRows.filter(
                                                            (q) =>
                                                                q.id !== row.id,
                                                        ))}
                                                class="px-1.5 py-0.5 text-slate-500 hover:text-rose-400 cursor-pointer"
                                            >
                                                ✕
                                            </button>
                                        </div>
                                    {/each}
                                {/if}
                            </div>
                        {:else if editTab === "headers"}
                            <div
                                class="p-2.5 flex flex-col gap-1.5 max-h-48 overflow-y-auto"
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
                                                    (headerRows =
                                                        headerRows.filter(
                                                            (h) =>
                                                                h.id !== row.id,
                                                        ))}
                                                class="px-1.5 py-0.5 text-slate-500 hover:text-rose-400 cursor-pointer"
                                            >
                                                ✕
                                            </button>
                                        </div>
                                    {/each}
                                {/if}
                            </div>
                        {:else}
                            <div class="p-2.5 flex flex-col gap-1.5">
                                <textarea
                                    rows="6"
                                    bind:value={bodyText}
                                    placeholder={'{"key": "value"}'}
                                    class="w-full min-h-[130px] resize-y bg-slate-900 border border-slate-700 rounded p-2 font-mono text-xs text-slate-200 focus:outline-none focus:border-sky-500"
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
                        class="flex items-center justify-between gap-2 bg-slate-950/70 border border-slate-800 rounded-lg px-3 py-2 shrink-0"
                    >
                        <div
                            class="flex flex-wrap items-center gap-3 text-slate-300 text-[11px] min-w-0"
                        >
                            <span class="text-slate-400 font-medium shrink-0">
                                Mode:
                            </span>
                            <label
                                class="flex items-center gap-1.5 cursor-pointer whitespace-nowrap"
                                title="Send via Active Browser Context (uses browser session & cookies)"
                            >
                                <input
                                    type="radio"
                                    bind:group={mode}
                                    value="browser"
                                    class="accent-sky-500"
                                />
                                <span>Browser Context</span>
                            </label>
                            <label
                                class="flex items-center gap-1.5 cursor-pointer whitespace-nowrap"
                                title="Send via Backend Go HTTP client (bypasses CORS)"
                            >
                                <input
                                    type="radio"
                                    bind:group={mode}
                                    value="backend"
                                    class="accent-sky-500"
                                />
                                <span>Backend (No CORS)</span>
                            </label>
                            {#if mode === "browser"}
                                <label
                                    class="flex items-center gap-1.5 cursor-pointer text-slate-300 border-l border-slate-800 pl-2.5 whitespace-nowrap"
                                    title="Sets fetch credentials: 'include' so auth cookies are sent to cross-origin / separate-port APIs (same-origin cookies are always sent automatically)"
                                >
                                    <input
                                        type="checkbox"
                                        bind:checked={includeCredentials}
                                        class="accent-sky-500 cursor-pointer"
                                    />
                                    <span>Cross-Origin Cookies</span>
                                </label>
                            {/if}
                        </div>

                        <button
                            onclick={() =>
                                copyWithBadge("curl-edit", buildCurlCommand(false))}
                            class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] font-mono text-sky-300 border border-slate-700 cursor-pointer shrink-0 whitespace-nowrap"
                        >
                            {copiedTag === "curl-edit"
                                ? "✓ Copied cURL!"
                                : "Copy as cURL"}
                        </button>
                    </div>

                    <!-- Replay Response Panel -->
                    {#if replayResult}
                        <div
                            class="bg-slate-950 border border-slate-800 rounded-lg p-3 flex flex-col gap-2 shrink-0"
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
                                        • Duration: {replayResult.durationMs} ms •
                                        Size: {formatBytes(
                                            replayResult.body || "",
                                        )} • via {replayResult.modeUsed}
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
                                    class="max-h-44 overflow-auto bg-slate-900 p-2 rounded text-[11px] font-mono text-slate-200">{previewCap(
                                        replayResult.body,
                                    )}</pre>
                            {/if}
                        </div>
                    {/if}
                </div>
            {/if}
        </div>
    </div>
{/if}
