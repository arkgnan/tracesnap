<script lang="ts">
    import { FetchGitHubRoadmap } from "../../../wailsjs/go/main/App";
    import { BrowserOpenURL } from "../../../wailsjs/runtime/runtime";
    import type { community } from "../../../wailsjs/go/models";

    interface Props {
        showRoadmap: boolean;
        showWhatsNew: boolean;
        appVersion: string;
        votedIds: string[];
        onCloseRoadmap: () => void;
        onCloseWhatsNew: () => void;
        onToggleVote: (featureId: string) => Promise<void>;
    }

    let {
        showRoadmap,
        showWhatsNew,
        appVersion,
        votedIds = [],
        onCloseRoadmap,
        onCloseWhatsNew,
        onToggleVote,
    }: Props = $props();

    // Replace with your official GitHub repo slug (owner/repo)
    const GITHUB_REPO_SLUG = "arkgnan/tracesnap";
    const GITHUB_REPO_URL = `https://github.com/${GITHUB_REPO_SLUG}`;

    let remoteItems = $state<community.RoadmapItem[]>([]);
    let loadingRemote = $state(false);
    let syncedWithGitHub = $state(false);
    let hasAttemptedSync = $state(false);
    let syncError = $state("");

    let customSuggestions = $state<community.RoadmapItem[]>([]);
    let suggestionTitle = $state("");
    let suggestionDesc = $state("");
    let suggestionSubmitted = $state(false);

    const fallbackRoadmap: community.RoadmapItem[] = [
        // --- UP NEXT (Near-Term Implementation Priority) ---
        {
            id: "gh-1",
            versionGroup: "up-next",
            title: "Side-by-Side Dual Browser View",
            desc: "Display and control two browser engines simultaneously (Chromium on the left & Firefox on the right) in a single testing canvas to instantly validate cross-engine rendering differences.",
            status: "Up Next",
            baseVotes: 0,
            githubIssueNumber: 1,
            githubUrl: `${GITHUB_REPO_URL}/issues/1`,
            fromGithub: false,
        },
        {
            id: "gh-2",
            versionGroup: "up-next",
            title: "In-App Lightweight Video Editor (Trim, Cut, Speed Up & Delete)",
            desc: "Lightweight timeline editor inside the video preview to trim, split/cut segments, delete unwanted middle sections, and speed up specific clips before exporting MP4.",
            status: "Up Next",
            baseVotes: 0,
            githubIssueNumber: 2,
            githubUrl: `${GITHUB_REPO_URL}/issues/2`,
            fromGithub: false,
        },
        {
            id: "gh-3",
            versionGroup: "up-next",
            title: "Direct Issue Tracker Integration (Jira, Linear, GitHub)",
            desc: "Export full bug reports along with screenshots, videos, and telemetry logs directly to Jira Cloud, Linear, and GitHub Issues REST APIs using a local Personal Access Token.",
            status: "Up Next",
            baseVotes: 0,
            githubIssueNumber: 3,
            githubUrl: `${GITHUB_REPO_URL}/issues/3`,
            fromGithub: false,
        },
        {
            id: "gh-6",
            versionGroup: "up-next",
            title: "Smart DOM Search Bar (Human-Friendly Element Finder)",
            desc: "Search elements without CSS selector syntax—matches button/link text, placeholder, name, id, and even input[type='hidden'] (CSRF tokens) to complement the Point-and-Click Picker.",
            status: "Up Next",
            baseVotes: 0,
            githubIssueNumber: 6,
            githubUrl: `${GITHUB_REPO_URL}/issues/6`,
            fromGithub: false,
        },
        // --- PLANNED (Apple Ecosystem & iPhone Real Device Testing) ---
        {
            id: "gh-4",
            versionGroup: "planned",
            title: "Cross-OS iPhone Real Device Bridge (Windows, Linux & macOS)",
            desc: "Uses usbmuxd, libimobiledevice (ideviceinfo, idevicescreenshot, iproxy), and WebKit Inspector Protocol (WIP) without requiring a Mac.",
            status: "Planned",
            baseVotes: 0,
            githubIssueNumber: 4,
            githubUrl: `${GITHUB_REPO_URL}/issues/4`,
            fromGithub: false,
        },
        {
            id: "gh-5",
            versionGroup: "planned",
            title: "Agentless iOS Safari Inspection (Silent Mode)",
            desc: "Simply enable Web Inspector on iPhone to monitor Console Logs, Failed Network 4xx/5xx, Edit & Resend, Live DOM/CSS Editor, Slow Network, and Screenshot Annotator.",
            status: "Planned",
            baseVotes: 0,
            githubIssueNumber: 5,
            githubUrl: `${GITHUB_REPO_URL}/issues/5`,
            fromGithub: false,
        },
    ];

    async function syncRoadmapFromGitHub() {
        if (loadingRemote) return;
        loadingRemote = true;
        syncError = "";
        try {
            const items = await FetchGitHubRoadmap(GITHUB_REPO_SLUG);
            if (items && items.length > 0) {
                remoteItems = items;
                syncedWithGitHub = true;
            }
        } catch (err: any) {
            // Offline / API rate-limited -> keep fallbackRoadmap
            syncError = String(err || "Offline");
        } finally {
            loadingRemote = false;
        }
    }

    $effect(() => {
        if (showRoadmap && !hasAttemptedSync) {
            hasAttemptedSync = true;
            void syncRoadmapFromGitHub();
        }
        if (!showRoadmap) {
            hasAttemptedSync = false;
        }
    });

    let activeCatalog = $derived(
        remoteItems.length > 0 ? remoteItems : fallbackRoadmap,
    );

    function totalVotes(item: community.RoadmapItem): number {
        return item.baseVotes + (votedIds.includes(item.id) ? 1 : 0);
    }

    function sortByVotesDesc(
        list: community.RoadmapItem[],
    ): community.RoadmapItem[] {
        return [...list].sort((a, b) => {
            const diff = totalVotes(b) - totalVotes(a);
            if (diff !== 0) return diff;
            const aNum = a.githubIssueNumber || Number.MAX_SAFE_INTEGER;
            const bNum = b.githubIssueNumber || Number.MAX_SAFE_INTEGER;
            return aNum - bNum;
        });
    }

    let upNextItems = $derived(
        sortByVotesDesc(
            [...customSuggestions, ...activeCatalog].filter(
                (i) =>
                    i.versionGroup === "up-next" || i.versionGroup === "v1.1+",
            ),
        ),
    );

    let plannedItems = $derived(
        sortByVotesDesc(
            activeCatalog.filter(
                (i) =>
                    i.versionGroup === "planned" || i.versionGroup === "v1.2+",
            ),
        ),
    );

    function handleSendSuggestionToGitHub() {
        if (!suggestionTitle.trim()) return;
        const title = suggestionTitle.trim();
        const desc =
            suggestionDesc.trim() || "Feature suggestion from TraceSnap app.";

        customSuggestions = [
            {
                id: `user-${Date.now()}`,
                versionGroup: "up-next",
                title,
                desc,
                status: "Up Next",
                baseVotes: 1,
                githubIssueNumber: 0,
                githubUrl: "",
                fromGithub: false,
            },
            ...customSuggestions,
        ];

        const issueURL = `${GITHUB_REPO_URL}/issues/new?labels=roadmap,up%20next&title=${encodeURIComponent(
            `[Feature Request] ${title}`,
        )}&body=${encodeURIComponent(
            `### Feature Request Description\n${desc}\n\n---\n*Submitted from TraceSnap v${appVersion}*`,
        )}`;

        BrowserOpenURL(issueURL);

        suggestionTitle = "";
        suggestionDesc = "";
        suggestionSubmitted = true;
        setTimeout(() => (suggestionSubmitted = false), 4000);
    }

    function handleVoteClick(item: community.RoadmapItem) {
        onToggleVote(item.id);
        if (item.githubUrl) {
            BrowserOpenURL(item.githubUrl);
        }
    }
</script>

<!-- ROADMAP DRAWER (Right Slide-over) -->
{#if showRoadmap}
    <div
        class="fixed inset-0 z-50 bg-slate-950/70 backdrop-blur-xs flex justify-end"
    >
        <div
            class="w-full max-w-lg bg-slate-900 border-l border-slate-800 h-full flex flex-col shadow-2xl text-left"
        >
            <div
                class="flex items-center justify-between px-4 py-3 border-b border-slate-800"
            >
                <div>
                    <div class="flex items-center gap-2">
                        <h3 class="text-sm font-semibold text-slate-100">
                            Product Roadmap & Voting
                        </h3>
                        {#if loadingRemote}
                            <span
                                class="text-[10px] px-1.5 py-0.5 rounded bg-sky-500/20 text-sky-300 border border-sky-500/30"
                            >
                                Syncing...
                            </span>
                        {:else if syncedWithGitHub}
                            <span
                                class="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/20 text-emerald-300 border border-emerald-500/30"
                            >
                                Live GitHub Issues
                            </span>
                        {:else}
                            <span
                                class="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 border border-slate-700"
                                title={syncError || "Offline fallback"}
                            >
                                {syncError.includes("403")
                                    ? "Rate Limited (Offline)"
                                    : "Offline Fallback"}
                            </span>
                        {/if}
                        <button
                            onclick={() => void syncRoadmapFromGitHub()}
                            disabled={loadingRemote}
                            title="Refresh roadmap & 👍 counts from GitHub"
                            class="text-[11px] text-slate-400 hover:text-sky-400 disabled:opacity-40 cursor-pointer"
                        >
                            ↻
                        </button>
                    </div>
                    <p class="text-[11px] text-slate-400">
                        Up Next &amp; Planned Roadmap • Sorted by highest votes • Linked to GitHub Issues
                    </p>
                </div>
                <button
                    onclick={onCloseRoadmap}
                    class="text-slate-400 hover:text-white cursor-pointer"
                >
                    ✕
                </button>
            </div>

            <div class="p-4 flex-1 overflow-y-auto flex flex-col gap-4 text-xs">
                <!-- Feature Suggestion Form -> Pre-filled GitHub Issue -->
                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3 flex flex-col gap-2"
                >
                    <div class="flex items-center justify-between">
                        <span class="font-semibold text-slate-200">
                            Suggest a New Feature
                        </span>
                        <button
                            onclick={() =>
                                BrowserOpenURL(
                                    `${GITHUB_REPO_URL}/issues?q=label%3Aroadmap`,
                                )}
                            class="text-[11px] text-sky-400 hover:underline cursor-pointer"
                        >
                            View All on GitHub ↗
                        </button>
                    </div>
                    <input
                        type="text"
                        bind:value={suggestionTitle}
                        placeholder="Feature title (e.g., Auto-masking tokens in Network Replay)"
                        class="bg-slate-900 border border-slate-700 rounded px-2.5 py-1.5 text-slate-200 focus:outline-none focus:border-sky-500"
                    />
                    <textarea
                        rows="2"
                        bind:value={suggestionDesc}
                        placeholder="Describe the use case and benefits..."
                        class="bg-slate-900 border border-slate-700 rounded px-2.5 py-1.5 text-slate-200 focus:outline-none focus:border-sky-500"
                    ></textarea>
                    <div class="flex items-center justify-between pt-0.5">
                        {#if suggestionSubmitted}
                            <span class="text-emerald-400 text-[11px]">
                                ✓ GitHub Issue draft opened in browser!
                            </span>
                        {:else}
                            <span class="text-[11px] text-slate-500">
                                Published directly to GitHub Issues
                            </span>
                        {/if}
                        <button
                            onclick={handleSendSuggestionToGitHub}
                            class="px-3 py-1.5 rounded bg-indigo-600 hover:bg-indigo-500 text-white font-semibold cursor-pointer shrink-0"
                        >
                            Submit to GitHub ↗
                        </button>
                    </div>
                </div>

                <!-- GROUP 1: Up Next -->
                <div class="flex flex-col gap-2">
                    <span
                        class="text-[11px] font-bold uppercase tracking-wider text-sky-400"
                    >
                        Up Next
                    </span>

                    {#each upNextItems as item (item.id)}
                        {@const voted = votedIds.includes(item.id)}
                        <div
                            class="bg-slate-950/90 border border-slate-800 rounded-lg p-3 flex items-start justify-between gap-3"
                        >
                            <div class="min-w-0">
                                <div class="font-semibold text-slate-100">
                                    {item.title}
                                </div>
                                <p
                                    class="text-[11px] text-slate-400 mt-1 leading-relaxed"
                                >
                                    {item.desc}
                                </p>
                                <div class="flex items-center gap-2 mt-2">
                                    <span
                                        class="text-[10px] px-2 py-0.5 rounded font-semibold bg-amber-500/20 text-amber-300 border border-amber-500/30"
                                    >
                                        {item.status}
                                    </span>
                                    {#if item.githubIssueNumber > 0}
                                        <button
                                            onclick={() =>
                                                BrowserOpenURL(item.githubUrl)}
                                            class="text-[10px] font-mono text-slate-400 hover:text-sky-400 cursor-pointer"
                                        >
                                            #{item.githubIssueNumber} ↗
                                        </button>
                                    {/if}
                                </div>
                            </div>

                            <button
                                onclick={() => handleVoteClick(item)}
                                class="px-2.5 py-1.5 rounded-lg border flex flex-col items-center shrink-0 transition cursor-pointer {voted
                                    ? 'bg-sky-500/20 border-sky-500 text-sky-300'
                                    : 'bg-slate-900 border-slate-700 text-slate-400 hover:text-slate-200'}"
                                title={item.fromGithub
                                    ? "Local upvote & add 👍 reaction on GitHub Issue"
                                    : "Upvote this feature"}
                            >
                                <span class="text-xs leading-none">▲</span>
                                <span
                                    class="font-mono font-bold text-xs mt-0.5"
                                >
                                    {item.baseVotes + (voted ? 1 : 0)}
                                </span>
                            </button>
                        </div>
                    {/each}
                </div>

                <!-- GROUP 2: Planned -->
                <div class="flex flex-col gap-2 pt-1">
                    <span
                        class="text-[11px] font-bold uppercase tracking-wider text-indigo-400"
                    >
                        Planned
                    </span>

                    {#each plannedItems as item (item.id)}
                        {@const voted = votedIds.includes(item.id)}
                        <div
                            class="bg-slate-950/90 border border-slate-800 rounded-lg p-3 flex items-start justify-between gap-3"
                        >
                            <div class="min-w-0">
                                <div class="font-semibold text-slate-100">
                                    {item.title}
                                </div>
                                <p
                                    class="text-[11px] text-slate-400 mt-1 leading-relaxed"
                                >
                                    {item.desc}
                                </p>
                                <div class="flex items-center gap-2 mt-2">
                                    <span
                                        class="text-[10px] px-2 py-0.5 rounded font-semibold bg-indigo-500/20 text-indigo-300 border border-indigo-500/30"
                                    >
                                        {item.status}
                                    </span>
                                    {#if item.githubIssueNumber > 0}
                                        <button
                                            onclick={() =>
                                                BrowserOpenURL(item.githubUrl)}
                                            class="text-[10px] font-mono text-slate-400 hover:text-sky-400 cursor-pointer"
                                        >
                                            #{item.githubIssueNumber} ↗
                                        </button>
                                    {/if}
                                </div>
                            </div>

                            <button
                                onclick={() => handleVoteClick(item)}
                                class="px-2.5 py-1.5 rounded-lg border flex flex-col items-center shrink-0 transition cursor-pointer {voted
                                    ? 'bg-sky-500/20 border-sky-500 text-sky-300'
                                    : 'bg-slate-900 border-slate-700 text-slate-400 hover:text-slate-200'}"
                                title={item.fromGithub
                                    ? "Local upvote & add 👍 reaction on GitHub Issue"
                                    : "Upvote this feature"}
                            >
                                <span class="text-xs leading-none">▲</span>
                                <span
                                    class="font-mono font-bold text-xs mt-0.5"
                                >
                                    {item.baseVotes + (voted ? 1 : 0)}
                                </span>
                            </button>
                        </div>
                    {/each}
                </div>
            </div>
        </div>
    </div>
{/if}

<!-- WHAT'S NEW DRAWER (Post-Update Right Slide-over) -->
{#if showWhatsNew}
    <div
        class="fixed inset-0 z-50 bg-slate-950/70 backdrop-blur-xs flex justify-end"
    >
        <div
            class="w-full max-w-md bg-slate-900 border-l border-slate-800 h-full flex flex-col shadow-2xl text-left"
        >
            <div
                class="flex items-center justify-between px-4 py-3 border-b border-slate-800"
            >
                <div>
                    <h3 class="text-sm font-semibold text-slate-100">
                        What's New in TraceSnap v{appVersion}
                    </h3>
                    <p class="text-[11px] text-slate-400">
                        Latest release & performance improvements
                    </p>
                </div>
                <button
                    onclick={onCloseWhatsNew}
                    class="text-slate-400 hover:text-white cursor-pointer"
                >
                    ✕
                </button>
            </div>

            <div class="p-4 flex-1 overflow-y-auto flex flex-col gap-3 text-xs">
                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3.5 flex flex-col gap-2"
                >
                    <div class="font-semibold text-sky-400">
                        1. Zero-Dependency CDP Screencast &amp; Auto-Downloader
                    </div>
                    <p class="text-slate-300 leading-relaxed">
                        Chromium Desktop recording on Linux Wayland, macOS, and
                        Windows now streams directly via CDP
                        <code class="text-sky-300">Page.startScreencast</code>
                        with hardware-accelerated H.264 encoding, plus automatic
                        first-run download for missing
                        <code class="text-sky-300">adb</code>,
                        <code class="text-sky-300">scrcpy</code>, and
                        <code class="text-sky-300">ffmpeg</code>.
                    </p>
                </div>

                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3.5 flex flex-col gap-2"
                >
                    <div class="font-semibold text-emerald-400">
                        2. One-Click Bug Report Exporter &amp; Replay Editor
                    </div>
                    <p class="text-slate-300 leading-relaxed">
                        Annotate screenshots with a 280px Bug Report sidebar to
                        copy Image + Markdown simultaneously or export a
                        <code class="text-emerald-300">.zip</code> bundle (HAR
                        trace + DOM diff), alongside granular Replay
                        headers/params and
                        <code class="text-emerald-300">Copy as cURL</code>.
                    </p>
                </div>

                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3.5 flex flex-col gap-2"
                >
                    <div class="font-semibold text-indigo-400">
                        3. Wireless ADB Auto-Heal &amp; Portable Mode
                    </div>
                    <p class="text-slate-300 leading-relaxed">
                        Seamless mDNS Wireless Debugging recovery, automatic
                        mobile browser tab focus, persistent ADB device
                        tracking, and <code class="text-sky-300">./data/</code>
                        Portable Mode across Windows, Linux AppImage, and macOS.
                    </p>
                </div>

                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3.5 flex flex-col gap-2"
                >
                    <div class="font-semibold text-amber-400">
                        4. In-App Lightweight Video Editor
                    </div>
                    <p class="text-slate-300 leading-relaxed">
                        Trim, split, delete, reorder segments, speed up clips
                        (<code class="text-amber-300">1.5×/2×/4×</code>), and add
                        WYSIWYG text notes directly in the recording preview with
                        undo/redo before exporting a compact
                        <code class="text-amber-300">.mp4</code> or Bug Report
                        bundle.
                    </p>
                </div>
            </div>

            <div class="px-4 py-3 border-t border-slate-800 bg-slate-900">
                <button
                    onclick={onCloseWhatsNew}
                    class="w-full py-2 rounded-lg text-xs font-semibold bg-sky-500 hover:bg-sky-400 text-slate-950 cursor-pointer"
                >
                    Get Started with TraceSnap v{appVersion}
                </button>
            </div>
        </div>
    </div>
{/if}
