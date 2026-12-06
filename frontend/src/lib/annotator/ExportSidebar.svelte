<script lang="ts">
    interface Props {
        defaultTitle?: string;
        networkCount: number;
        consoleErrorCount: number;
        hasDOMDiff: boolean;
        hasReplayNote: boolean;
        hasImage: boolean;
        copyReportSuccess: string;
        savedBundlePath: string;
        busy: boolean;
        onCopyReport: (opts: {
            title: string;
            steps: string;
            includeMetadata: boolean;
            includeNetwork: boolean;
            includeConsole: boolean;
            includeDOMDiff: boolean;
            includeImage: boolean;
        }) => Promise<void>;
        onSaveZip: (opts: {
            title: string;
            steps: string;
            includeMetadata: boolean;
            includeNetwork: boolean;
            includeConsole: boolean;
            includeDOMDiff: boolean;
        }) => Promise<void>;
    }

    let {
        defaultTitle = "",
        networkCount,
        consoleErrorCount,
        hasDOMDiff,
        hasReplayNote,
        hasImage,
        copyReportSuccess,
        savedBundlePath,
        busy,
        onCopyReport,
        onSaveZip,
    }: Props = $props();

    let issueTitle = $state("");
    let reproSteps = $state("");
    let includeMetadata = $state(true);
    let includeNetwork = $state(true);
    let includeConsole = $state(true);
    let includeDOMDiff = $state(true);
    let initialized = false;

    $effect(() => {
        if (!initialized) {
            initialized = true;
            issueTitle = defaultTitle;
            includeDOMDiff = hasDOMDiff;
        }
    });

    function currentForm() {
        return {
            title: issueTitle.trim() || defaultTitle,
            steps: reproSteps.trim(),
            includeMetadata,
            includeNetwork,
            includeConsole,
            includeDOMDiff,
        };
    }
</script>

<aside
    class="w-full md:w-[250px] lg:w-[280px] shrink-0 overflow-y-auto bg-slate-900 border-t md:border-t-0 md:border-l border-slate-800 p-3 flex flex-col gap-2.5 text-xs text-left"
>
    <div>
        <div
            class="text-[11px] font-bold uppercase tracking-wider text-sky-400"
        >
            Bug Report Data
        </div>
        <p class="text-[11px] text-slate-400 mt-0.5">
            Enrich visual proof with live telemetry &amp; 1-click export.
        </p>
    </div>

    <div class="flex flex-col gap-1">
        <label for="bug-issue-title" class="text-[11px] font-medium text-slate-300">
            Issue Title
        </label>
        <input
            id="bug-issue-title"
            type="text"
            bind:value={issueTitle}
            placeholder={defaultTitle || "e.g., 500 Error on Checkout Form"}
            class="bg-slate-950 border border-slate-700 rounded-md px-2.5 py-1.5 text-xs text-slate-100 focus:outline-none focus:border-sky-500"
        />
    </div>

    <div class="flex flex-col gap-1">
        <label for="bug-repro-steps" class="text-[11px] font-medium text-slate-300">
            Steps to Reproduce
        </label>
        <textarea
            id="bug-repro-steps"
            rows="3"
            bind:value={reproSteps}
            placeholder={"1. Open checkout page\n2. Tap Pay Now button\n3. Observe 500 response"}
            class="bg-slate-950 border border-slate-700 rounded-md p-2 text-xs text-slate-200 focus:outline-none focus:border-sky-500 resize-none"
        ></textarea>
    </div>

    <div
        class="bg-slate-950/80 border border-slate-800 rounded-lg p-2.5 flex flex-col gap-1.5"
    >
        <span
            class="text-[10px] font-semibold uppercase tracking-wider text-slate-400"
        >
            Include in Report
        </span>

        <label class="flex items-center justify-between gap-2 cursor-pointer">
            <span class="flex items-center gap-2 text-slate-200">
                <input
                    type="checkbox"
                    bind:checked={includeMetadata}
                    class="accent-sky-500"
                />
                <span>Device &amp; Viewport</span>
            </span>
        </label>

        <label class="flex items-center justify-between gap-2 cursor-pointer">
            <span class="flex items-center gap-2 text-slate-200">
                <input
                    type="checkbox"
                    bind:checked={includeNetwork}
                    class="accent-sky-500"
                />
                <span>Failed Requests</span>
            </span>
            <span
                class="px-1.5 py-0.2 rounded text-[10px] font-mono bg-rose-500/20 text-rose-300"
            >
                {networkCount}
            </span>
        </label>

        <label class="flex items-center justify-between gap-2 cursor-pointer">
            <span class="flex items-center gap-2 text-slate-200">
                <input
                    type="checkbox"
                    bind:checked={includeConsole}
                    class="accent-sky-500"
                />
                <span>Console Errors</span>
            </span>
            <span
                class="px-1.5 py-0.2 rounded text-[10px] font-mono bg-amber-500/20 text-amber-300"
            >
                {consoleErrorCount}
            </span>
        </label>

        <label class="flex items-center justify-between gap-2 cursor-pointer">
            <span class="flex items-center gap-2 text-slate-200">
                <input
                    type="checkbox"
                    bind:checked={includeDOMDiff}
                    class="accent-sky-500"
                />
                <span>DOM / CSS Diff</span>
            </span>
            <span
                class="px-1.5 py-0.2 rounded text-[10px] font-mono {hasDOMDiff
                    ? 'bg-emerald-500/20 text-emerald-300'
                    : 'bg-slate-800 text-slate-500'}"
            >
                {hasDOMDiff ? "Active" : "None"}
            </span>
        </label>

        {#if hasReplayNote}
            <div
                class="mt-1 pt-1.5 border-t border-slate-800 text-[10px] text-emerald-300"
            >
                ✓ Replayed API result attached
            </div>
        {/if}
    </div>

    {#if copyReportSuccess}
        <div
            class="px-2.5 py-1.5 rounded bg-emerald-950/60 border border-emerald-700/60 text-[11px] text-emerald-300"
        >
            ✓ {copyReportSuccess}
        </div>
    {/if}

    {#if savedBundlePath}
        <div
            class="px-2.5 py-1.5 rounded bg-emerald-950/60 border border-emerald-700/60 text-[11px] text-emerald-300 truncate"
            title={savedBundlePath}
        >
            ✓ Zip: <span class="font-mono">{savedBundlePath}</span>
        </div>
    {/if}

    <div class="mt-auto flex flex-col gap-2 pt-1">
        {#if hasImage}
            <button
                onclick={() =>
                    onCopyReport({ ...currentForm(), includeImage: true })}
                disabled={busy}
                class="w-full py-2 px-3 rounded-lg text-xs font-semibold bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-slate-950 transition cursor-pointer"
                title="Copies annotated PNG image + structured Markdown to system clipboard"
            >
                Copy Report (Image + MD)
            </button>
        {/if}

        <button
            onclick={() =>
                onCopyReport({ ...currentForm(), includeImage: false })}
            disabled={busy}
            class="w-full py-1.5 px-3 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 disabled:opacity-50 text-slate-200 border border-slate-700 transition cursor-pointer"
            title="Copies structured Markdown text to clipboard (ideal for pasting into GitHub / Jira text fields)"
        >
            Copy Markdown Text
        </button>

        <button
            onclick={() => onSaveZip(currentForm())}
            disabled={busy}
            class="w-full py-2 px-3 rounded-lg text-xs font-semibold bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white transition cursor-pointer"
            title="Exports report.md, screenshot/video, network_trace.json (HAR), and dom_patch.diff"
        >
            Save Bundle (.zip)...
        </button>
    </div>
</aside>
