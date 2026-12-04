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

    // Ganti ke slug repo GitHub resmi Anda (owner/repo)
    const GITHUB_REPO_SLUG = "tracesnap/tracesnap";
    const GITHUB_REPO_URL = `https://github.com/${GITHUB_REPO_SLUG}`;

    let remoteItems = $state<community.RoadmapItem[]>([]);
    let loadingRemote = $state(false);
    let syncedWithGitHub = $state(false);

    let customSuggestions = $state<community.RoadmapItem[]>([]);
    let suggestionTitle = $state("");
    let suggestionDesc = $state("");
    let suggestionSubmitted = $state(false);

    const fallbackRoadmap: community.RoadmapItem[] = [
        // --- VERSI 1.1+ (Prioritas Implementasi Terdekat) ---
        {
            id: "dual-browser-view",
            versionGroup: "v1.1+",
            title: "Side-by-Side Dual Browser View",
            desc: "Tampilkan dan kendalikan dua engine browser serentak (Chromium di kiri & Firefox di kanan) dalam satu kanvas pengujian untuk validasi perbedaan rendering lintas engine secara instan.",
            status: "Prioritas Terdekat",
            baseVotes: 58,
            githubIssueNumber: 0,
            githubUrl: "",
            fromGithub: false,
        },
        {
            id: "in-app-video-trimmer",
            versionGroup: "v1.1+",
            title: "In-App Video Trimmer",
            desc: "Pemangkas video sederhana di dalam pratinjau/galeri sesi untuk membuang detik awal atau akhir yang tidak relevan sebelum mengekspor MP4.",
            status: "Prioritas Terdekat",
            baseVotes: 46,
            githubIssueNumber: 0,
            githubUrl: "",
            fromGithub: false,
        },
        {
            id: "direct-issue-tracker",
            versionGroup: "v1.1+",
            title: "Direct Issue Tracker Integration (Jira, Linear, GitHub)",
            desc: "Ekspor laporan bug lengkap beserta screenshot, video, dan log telemetri langsung ke REST API Jira Cloud, Linear, dan GitHub Issues menggunakan Personal Access Token lokal.",
            status: "Prioritas Terdekat",
            baseVotes: 51,
            githubIssueNumber: 0,
            githubUrl: "",
            fromGithub: false,
        },
        // --- VERSI 1.2+ (Ekosistem Apple & Pengujian Perangkat Nyata iPhone) ---
        {
            id: "ios-real-device-bridge",
            versionGroup: "v1.2+",
            title: "Koneksi Perangkat Nyata iPhone Lintas OS (Windows, Linux & macOS)",
            desc: "Menggunakan usbmuxd, libimobiledevice (ideviceinfo, idevicescreenshot, iproxy), dan WebKit Inspector Protocol (WIP) tanpa mewajibkan perangkat Mac.",
            status: "Terencana",
            baseVotes: 63,
            githubIssueNumber: 0,
            githubUrl: "",
            fromGithub: false,
        },
        {
            id: "ios-agentless-silent-mode",
            versionGroup: "v1.2+",
            title: "Inspeksi Safari iOS Agentless (Silent Mode)",
            desc: "Cukup aktifkan Web Inspector di iPhone untuk memantau Console Logs, Failed Network 4xx/5xx, Edit & Resend, Live DOM/CSS Editor, Slow Network, dan Screenshot Annotator.",
            status: "Terencana",
            baseVotes: 49,
            githubIssueNumber: 0,
            githubUrl: "",
            fromGithub: false,
        },
        {
            id: "smart-dom-search-bar",
            versionGroup: "v1.2+",
            title: "Smart DOM Search Bar (Human-Friendly Element Finder)",
            desc: "Pencarian elemen tanpa sintaks CSS selector—mencocokkan teks tombol/link, placeholder, name, id, hingga input[type='hidden'] (token CSRF) sebagai pelengkap Point-and-Click Picker.",
            status: "Terencana",
            baseVotes: 44,
            githubIssueNumber: 0,
            githubUrl: "",
            fromGithub: false,
        },
    ];

    $effect(() => {
        if (showRoadmap && !syncedWithGitHub && !loadingRemote) {
            loadingRemote = true;
            FetchGitHubRoadmap(GITHUB_REPO_SLUG)
                .then((items) => {
                    if (items && items.length > 0) {
                        remoteItems = items;
                        syncedWithGitHub = true;
                    }
                })
                .catch(() => {
                    // Offline / repo belum dipublikasikan -> gunakan fallbackRoadmap
                })
                .finally(() => {
                    loadingRemote = false;
                });
        }
    });

    let activeCatalog = $derived(
        remoteItems.length > 0 ? remoteItems : fallbackRoadmap,
    );

    let v11Items = $derived(
        [...customSuggestions, ...activeCatalog].filter(
            (i) => i.versionGroup === "v1.1+",
        ),
    );

    let v12Items = $derived(
        activeCatalog.filter((i) => i.versionGroup === "v1.2+"),
    );

    function handleSendSuggestionToGitHub() {
        if (!suggestionTitle.trim()) return;
        const title = suggestionTitle.trim();
        const desc =
            suggestionDesc.trim() || "Usulan fitur dari aplikasi TraceSnap.";

        customSuggestions = [
            {
                id: `user-${Date.now()}`,
                versionGroup: "v1.1+",
                title,
                desc,
                status: "Prioritas Terdekat",
                baseVotes: 1,
                githubIssueNumber: 0,
                githubUrl: "",
                fromGithub: false,
            },
            ...customSuggestions,
        ];

        const issueURL = `${GITHUB_REPO_URL}/issues/new?labels=roadmap,feature-request&title=${encodeURIComponent(
            `[Feature Request] ${title}`,
        )}&body=${encodeURIComponent(
            `### Deskripsi Usulan Fitur\n${desc}\n\n---\n*Dikirim dari TraceSnap v${appVersion}*`,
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

<!-- ROADMAP DRAWER (Slide-over Kanan) -->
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
                        {#if syncedWithGitHub}
                            <span
                                class="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/20 text-emerald-300 border border-emerald-500/30"
                            >
                                Live GitHub Issues
                            </span>
                        {/if}
                    </div>
                    <p class="text-[11px] text-slate-400">
                        Rencana v1.1+ & v1.2+ • Upvote & usulan terhubung ke
                        GitHub Issues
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
                <!-- Form Saran Fitur -> GitHub Issue Pre-filled -->
                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3 flex flex-col gap-2"
                >
                    <div class="flex items-center justify-between">
                        <span class="font-semibold text-slate-200">
                            Usulkan Fitur Baru
                        </span>
                        <button
                            onclick={() =>
                                BrowserOpenURL(
                                    `${GITHUB_REPO_URL}/issues?q=label%3Aroadmap`,
                                )}
                            class="text-[11px] text-sky-400 hover:underline cursor-pointer"
                        >
                            Lihat Semua di GitHub ↗
                        </button>
                    </div>
                    <input
                        type="text"
                        bind:value={suggestionTitle}
                        placeholder="Judul fitur (misal: Auto-masking token di Network Replay)"
                        class="bg-slate-900 border border-slate-700 rounded px-2.5 py-1.5 text-slate-200 focus:outline-none focus:border-sky-500"
                    />
                    <textarea
                        rows="2"
                        bind:value={suggestionDesc}
                        placeholder="Jelaskan skenario penggunaan dan manfaatnya..."
                        class="bg-slate-900 border border-slate-700 rounded px-2.5 py-1.5 text-slate-200 focus:outline-none focus:border-sky-500"
                    ></textarea>
                    <div class="flex items-center justify-between pt-0.5">
                        {#if suggestionSubmitted}
                            <span class="text-emerald-400 text-[11px]">
                                ✓ Draft GitHub Issue dibuka di browser!
                            </span>
                        {:else}
                            <span class="text-[11px] text-slate-500">
                                Terpublikasi langsung ke GitHub Issues
                            </span>
                        {/if}
                        <button
                            onclick={handleSendSuggestionToGitHub}
                            class="px-3 py-1.5 rounded bg-indigo-600 hover:bg-indigo-500 text-white font-semibold cursor-pointer shrink-0"
                        >
                            Kirim ke GitHub ↗
                        </button>
                    </div>
                </div>

                <!-- KELOMPOK 1: Versi 1.1+ -->
                <div class="flex flex-col gap-2">
                    <span
                        class="text-[11px] font-bold uppercase tracking-wider text-sky-400"
                    >
                        Versi 1.1+ (Prioritas Implementasi Terdekat)
                    </span>

                    {#each v11Items as item}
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
                                    ? "Upvote lokal & beri reaksi 👍 di GitHub Issue"
                                    : "Upvote fitur ini"}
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

                <!-- KELOMPOK 2: Versi 1.2+ -->
                <div class="flex flex-col gap-2 pt-1">
                    <span
                        class="text-[11px] font-bold uppercase tracking-wider text-indigo-400"
                    >
                        Versi 1.2+ (Ekosistem Apple & Pengujian iPhone)
                    </span>

                    {#each v12Items as item}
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
                                    ? "Upvote lokal & beri reaksi 👍 di GitHub Issue"
                                    : "Upvote fitur ini"}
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

<!-- WHAT'S NEW DRAWER (Slide-over Kanan Pasca-Update) -->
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
                        Rilis terbaru & peningkatan performa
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
                        1. Wayland ScreenCast Portal + Hardware Acceleration
                    </div>
                    <p class="text-slate-300 leading-relaxed">
                        Perekaman layar desktop di Linux Wayland (KDE Plasma /
                        GNOME) kini menggunakan D-Bus ScreenCast Portal +
                        PipeWire tanpa layar hitam.
                    </p>
                </div>

                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3.5 flex flex-col gap-2"
                >
                    <div class="font-semibold text-emerald-400">
                        2. Virtualized Telemetry Workspace (4 Tab)
                    </div>
                    <p class="text-slate-300 leading-relaxed">
                        Mampu menampung ribuan baris Failed Requests dan Console
                        Logs secara mulus tanpa membuat UI melambat, lengkap
                        dengan tab Environment & Export JSON.
                    </p>
                </div>

                <div
                    class="bg-slate-950 border border-slate-800 rounded-lg p-3.5 flex flex-col gap-2"
                >
                    <div class="font-semibold text-indigo-400">
                        3. Mode Portable & Konfigurasi Lokal
                    </div>
                    <p class="text-slate-300 leading-relaxed">
                        Cukup buat folder <code class="text-sky-300">
                            ./data/
                        </code> di sebelah executable untuk menjalankan TraceSnap
                        secara portable beserta custom browser path dan lokasi simpan
                        default.
                    </p>
                </div>
            </div>

            <div class="px-4 py-3 border-t border-slate-800 bg-slate-900">
                <button
                    onclick={onCloseWhatsNew}
                    class="w-full py-2 rounded-lg text-xs font-semibold bg-sky-500 hover:bg-sky-400 text-slate-950 cursor-pointer"
                >
                    Mulai Gunakan TraceSnap v{appVersion}
                </button>
            </div>
        </div>
    </div>
{/if}
