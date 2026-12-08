<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { EventsOn } from "../../../wailsjs/runtime/runtime";
  import {
    CancelEditedRender,
    GetVideoFilmstrip,
    RenderEditedRecording,
  } from "../../../wailsjs/go/main/App";
  import { media } from "../../../wailsjs/go/models";
  import {
    SPEED_PRESETS,
    addOverlay,
    createInitialState,
    deleteSegment,
    isIdentity,
    locate,
    removeOverlay,
    setSpeed,
    splitAt,
    totalDuration,
    updateOverlay,
    type EditState,
  } from "./edl";
  import { commit, initHistory, redo, undo } from "./history";
  import { filmstripCount, formatTime, parseTimeInput } from "./geometry";
  import { rasterizeOverlay } from "./textRaster";
  import {
    MjpegPlayer,
    VideoElementPlayer,
    canPlayMp4,
    type EdlPlayer,
  } from "./playback";
  import Timeline from "./Timeline.svelte";
  import TextOverlayLayer from "./TextOverlayLayer.svelte";

  interface ExportProgress {
    percent: number;
    stage: string;
    mode: string;
    encoder: string;
  }

  interface Props {
    srcPath: string;
    info: media.VideoPreviewInfo;
    initialState?: EditState;
    onStateChange?: (s: EditState) => void;
  }

  let { srcPath, info, initialState, onStateChange }: Props = $props();

  const TEXT_COLORS = [
    "#FFFFFF",
    "#F43F5E",
    "#F59E0B",
    "#22C55E",
    "#38BDF8",
    "#0F172A",
  ];
  const BG_OPTIONS = [
    { value: "#0F172A", label: "Dark" },
    { value: "#FFFFFF", label: "Light" },
    { value: "#F59E0B", label: "Amber" },
    { value: "transparent", label: "None" },
  ];
  const btn =
    "px-1.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer shrink-0 whitespace-nowrap";
  const btnActive =
    "px-1.5 py-1 rounded bg-amber-500 text-slate-950 font-bold border border-amber-400 cursor-pointer shrink-0 whitespace-nowrap";

  let sourceDuration = $derived(info.durationSec || 1);
  let keyframes = $derived(info.probe?.keyframes ?? []);
  let videoW = $derived(info.probe?.width || 1280);
  let videoH = $derived(info.probe?.height || 720);

  // Komponen di-remount per video ({#key} di App), jadi nilai awal props cukup dibaca sekali.
  let history = $state.raw(
    initHistory<EditState>(
      untrack(() => initialState ?? createInitialState(info.durationSec || 1)),
    ),
  );
  let edit = $derived(history.present);
  let dragPreview = $state.raw<EditState | null>(null);
  let view = $derived(dragPreview ?? edit);
  let total = $derived(totalDuration(view));

  let playhead = $state(0);
  let playing = $state(false);
  let selectedSegId = $state("");
  let selectedOverlayId = $state("");
  let jumpText = $state("");
  let playerMode = $state<"video" | "mjpeg">(
    untrack(() => (canPlayMp4(info.preferMJPEG) ? "video" : "mjpeg")),
  );
  let mjpegSrc = $state("");
  let videoEl = $state<HTMLVideoElement | null>(null);
  let boxW = $state(0);
  let boxH = $state(0);
  let filmstrip = $state.raw<string[]>([]);
  let rendering = $state(false);
  let renderPct = $state(0);
  let renderLabel = $state("");
  let lastRender: { key: string; path: string } | null = null;
  let player: EdlPlayer | null = null;

  let selectedOverlay = $derived(
    view.overlays.find((o) => o.id === selectedOverlayId) ?? null,
  );
  let currentSpeed = $derived(
    (
      view.segments.find((s) => s.id === selectedSegId) ??
      locate(view, playhead)?.segment
    )?.speed ?? 1,
  );

  const callbacks = {
    getState: () => edit,
    onTime: (t: number) => {
      playhead = t;
    },
    onPlayingChange: (p: boolean) => {
      playing = p;
    },
  };

  function apply(next: EditState) {
    dragPreview = null;
    if (next === edit) return;
    player?.pause();
    history = commit(history, next);
    onStateChange?.(history.present);
    playhead = Math.min(playhead, totalDuration(next));
  }

  function stepHistory(fn: typeof undo) {
    const next = fn(history);
    if (next === history) return;
    player?.pause();
    history = next;
    onStateChange?.(history.present);
    playhead = Math.min(playhead, totalDuration(history.present));
  }

  $effect(() => {
    const mode = playerMode;
    const el = videoEl;
    const base = info.streamURL.replace(/\/stream$/, "");
    let p: EdlPlayer | null = null;
    if (mode === "video" && el) p = new VideoElementPlayer(el, callbacks);
    if (mode === "mjpeg")
      p = new MjpegPlayer(base, (u) => (mjpegSrc = u), callbacks);
    player = p;
    untrack(() => p?.seek(playhead));
    return () => p?.destroy();
  });

  function togglePlay() {
    if (!player) return;
    if (playing) player.pause();
    else player.play(playhead);
  }

  function seek(t: number) {
    const c = Math.min(Math.max(t, 0), total);
    player?.pause();
    if (player) player.seek(c);
    else playhead = c;
  }

  function targetSegmentId(): string {
    return selectedSegId || locate(edit, playhead)?.segment.id || "";
  }

  function doSplit() {
    apply(splitAt(edit, playhead, keyframes, true));
  }

  function doDelete() {
    if (selectedOverlayId) {
      apply(removeOverlay(edit, selectedOverlayId));
      selectedOverlayId = "";
      return;
    }
    const id = targetSegmentId();
    if (!id) return;
    apply(deleteSegment(edit, id));
    selectedSegId = "";
  }

  function doSpeed(speed: number) {
    const id = targetSegmentId();
    if (id) apply(setSpeed(edit, id, speed));
  }

  function doAddText() {
    const next = addOverlay(edit, playhead, "Note");
    apply(next);
    selectedOverlayId = next.overlays[next.overlays.length - 1]?.id ?? "";
    selectedSegId = "";
  }

  function jump() {
    const t = parseTimeInput(jumpText);
    if (t !== null) seek(t);
  }

  function handleKey(e: KeyboardEvent) {
    const tag = (e.target as HTMLElement)?.tagName;
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || rendering)
      return;
    const k = e.key.toLowerCase();
    if ((e.ctrlKey || e.metaKey) && k === "z") {
      e.preventDefault();
      stepHistory(e.shiftKey ? redo : undo);
      return;
    }
    if ((e.ctrlKey || e.metaKey) && k === "y") {
      e.preventDefault();
      stepHistory(redo);
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (k === " ") {
      e.preventDefault();
      togglePlay();
    } else if (k === "s") {
      e.preventDefault();
      doSplit();
    } else if (k === "t") {
      e.preventDefault();
      doAddText();
    } else if (k === "delete" || k === "backspace") {
      e.preventDefault();
      doDelete();
    } else if (k === "arrowleft" || k === "arrowright") {
      e.preventDefault();
      const d = (e.shiftKey ? 1 : 0.1) * (k === "arrowleft" ? -1 : 1);
      seek(playhead + d);
    }
  }

  /** Dipanggil App sebelum Save MP4 / Save Bundle. Mengembalikan path MP4 yang siap dipakai. */
  export async function ensureRendered(): Promise<string> {
    const state = edit;
    if (isIdentity(state, sourceDuration)) return srcPath;
    const key = JSON.stringify(state);
    if (lastRender?.key === key) return lastRender.path;
    player?.pause();
    rendering = true;
    renderPct = 0;
    renderLabel = "Preparing export…";
    try {
      const out = await RenderEditedRecording(
        srcPath,
        media.EditDecisionList.createFrom({
          segments: state.segments.map(({ id, srcStart, srcEnd, speed }) => ({
            id,
            srcStart,
            srcEnd,
            speed,
          })),
          overlays: state.overlays.map((o) => ({
            id: o.id,
            start: o.start,
            end: o.end,
            x: o.x,
            y: o.y,
            pngBase64: rasterizeOverlay(o, videoH).base64,
          })),
        }),
      );
      lastRender = { key, path: out };
      return out;
    } finally {
      rendering = false;
    }
  }

  onMount(() => {
    const thumbCount = filmstripCount(videoW, videoH, sourceDuration);
    void GetVideoFilmstrip(srcPath, sourceDuration, thumbCount)
      .then((f) => (filmstrip = f ?? []))
      .catch(() => (filmstrip = []));

    const offProgress = EventsOn(
      "editor:render_progress",
      (p: ExportProgress) => {
        renderPct = p.percent;
        renderLabel =
          p.stage === "fallback"
            ? `Retrying with ${p.encoder}…`
            : p.mode === "copy"
              ? "Fast export (stream copy)…"
              : `Encoding • ${p.encoder}`;
      },
    );

    const fallbackTimer =
      playerMode === "video"
        ? setTimeout(() => {
            if (playerMode === "video" && (!videoEl || videoEl.readyState < 1))
              playerMode = "mjpeg";
          }, 4000)
        : null;

    window.addEventListener("keydown", handleKey);
    return () => {
      offProgress();
      if (fallbackTimer !== null) clearTimeout(fallbackTimer);
      window.removeEventListener("keydown", handleKey);
    };
  });
</script>

<div class="flex flex-col gap-2 w-full h-full min-h-0">
  <div
    class="relative flex-1 min-h-[200px] rounded-lg border border-slate-800 bg-black overflow-hidden"
    bind:clientWidth={boxW}
    bind:clientHeight={boxH}
  >
    {#if playerMode === "video"}
      <video
        bind:this={videoEl}
        src={info.videoURL}
        preload="auto"
        muted
        playsinline
        class="absolute inset-0 w-full h-full object-contain"
        onerror={() => (playerMode = "mjpeg")}
      ></video>
    {:else if mjpegSrc}
      <img
        src={mjpegSrc}
        alt="Recording preview"
        class="absolute inset-0 w-full h-full object-contain select-none"
      />
    {/if}

    <TextOverlayLayer
      edl={view}
      {playhead}
      {boxW}
      {boxH}
      {videoW}
      {videoH}
      selectedId={selectedOverlayId}
      onSelect={(id) => {
        selectedOverlayId = id;
        selectedSegId = "";
      }}
      onPreview={(s) => (dragPreview = s)}
      onCommit={apply}
    />

    {#if rendering}
      <div
        class="absolute inset-0 z-30 bg-slate-950/85 flex flex-col items-center justify-center gap-3"
      >
        <div class="text-sm text-slate-200">{renderLabel}</div>
        <div class="w-2/3 h-2 rounded bg-slate-800 overflow-hidden">
          <div
            class="h-full bg-sky-500 transition-[width]"
            style:width="{renderPct}%"
          ></div>
        </div>
        <div class="font-mono text-xs text-slate-400">
          {renderPct.toFixed(0)}%
        </div>
        <button class={btn} onclick={() => CancelEditedRender()}>Cancel</button>
      </div>
    {/if}
  </div>

  <div
    class="flex flex-nowrap items-center gap-1 bg-slate-900 border border-slate-800 rounded-lg px-2 py-1.5 text-[11px] shrink-0 overflow-x-auto"
  >
    <button
      class="px-2.5 py-1 rounded bg-sky-500 hover:bg-sky-400 text-slate-950 font-semibold cursor-pointer shrink-0"
      onclick={togglePlay}
      title="Play / Pause (Space)"
      aria-label={playing ? "Pause" : "Play"}
    >
      {playing ? "⏸ Pause" : "▶ Play"}
    </button>
    <span class="font-mono text-slate-300 px-1 shrink-0 whitespace-nowrap">
      {formatTime(playhead)} / {formatTime(total)}
    </span>
    <input
      class="w-12 shrink-0 bg-slate-950 border border-slate-700 rounded px-1.5 py-1 font-mono text-slate-200"
      placeholder="0:20"
      title="Jump to time (seconds or m:ss), Enter"
      bind:value={jumpText}
      onkeydown={(e) => {
        if (e.key === "Enter") jump();
      }}
    />
    <span class="w-px h-4 bg-slate-700 mx-0.5 shrink-0"></span>
    <button class={btn} onclick={doSplit} title="Split at playhead (S)">
      ✂ Split
    </button>
    <button
      class={btn}
      onclick={doDelete}
      disabled={!selectedOverlayId && edit.segments.length <= 1}
      title="Delete selected segment or text (Del)"
      aria-label="Delete"
    >
      🗑
    </button>
    <div
      class="inline-flex items-center gap-0.5 shrink-0"
      title="Playback speed"
    >
      {#each SPEED_PRESETS as sp}
        <button
          class={currentSpeed === sp ? btnActive : btn}
          onclick={() => doSpeed(sp)}
        >
          {sp}×
        </button>
      {/each}
    </div>
    <button class={btn} onclick={doAddText} title="Add text at playhead (T)">
      T+ Text
    </button>
    <div
      class="ml-auto inline-flex items-center gap-1 shrink-0 pl-1 border-l border-slate-700"
    >
      <button
        class={btn}
        onclick={() => stepHistory(undo)}
        disabled={history.past.length === 0}
        title="Undo (Ctrl+Z)"
      >
        ↶
      </button>
      <button
        class={btn}
        onclick={() => stepHistory(redo)}
        disabled={history.future.length === 0}
        title="Redo (Ctrl+Shift+Z)"
      >
        ↷
      </button>
      <button
        class={btn}
        onclick={() => apply(createInitialState(sourceDuration))}
        disabled={isIdentity(edit, sourceDuration)}
      >
        Reset
      </button>
    </div>
  </div>

  {#if selectedOverlay}
    {@const o = selectedOverlay}
    <div
      class="flex flex-nowrap items-center gap-1.5 bg-slate-900 border border-violet-800/60 rounded-lg px-2 py-1.5 text-[11px] shrink-0 overflow-x-auto"
    >
      <span class="text-violet-300 font-semibold shrink-0">Text</span>
      <input
        class="flex-1 min-w-[100px] bg-slate-950 border border-slate-700 rounded px-2 py-1 text-slate-100"
        value={o.text}
        maxlength="120"
        onchange={(e) =>
          apply(
            updateOverlay(edit, o.id, {
              text: e.currentTarget.value.trim() || o.text,
            }),
          )}
      />
      {#each TEXT_COLORS as c}
        <button
          class="w-4 h-4 rounded border cursor-pointer shrink-0 {o.color === c
            ? 'border-sky-400 ring-1 ring-sky-400'
            : 'border-slate-600'}"
          style:background={c}
          aria-label="Text color {c}"
          onclick={() => apply(updateOverlay(edit, o.id, { color: c }))}
        ></button>
      {/each}
      <select
        class="bg-slate-950 border border-slate-700 rounded px-1.5 py-1 text-slate-200 shrink-0"
        value={o.bgColor}
        onchange={(e) =>
          apply(updateOverlay(edit, o.id, { bgColor: e.currentTarget.value }))}
      >
        {#each BG_OPTIONS as b}
          <option value={b.value}>{b.label}</option>
        {/each}
      </select>
      <label class="flex items-center gap-1 text-slate-400 shrink-0">
        Size
        <input
          class="w-16"
          type="range"
          min="0.025"
          max="0.09"
          step="0.005"
          value={o.fontScale}
          onchange={(e) =>
            apply(
              updateOverlay(edit, o.id, {
                fontScale: Number(e.currentTarget.value),
              }),
            )}
        />
      </label>
      <span class="font-mono text-slate-400 shrink-0 whitespace-nowrap">
        {formatTime(o.start)}–{formatTime(o.end)}
      </span>
      <button
        class={btn}
        title="Delete text"
        aria-label="Delete text"
        onclick={() => {
          apply(removeOverlay(edit, o.id));
          selectedOverlayId = "";
        }}
      >
        🗑
      </button>
    </div>
  {/if}

  <Timeline
    edl={view}
    {sourceDuration}
    {filmstrip}
    {keyframes}
    {playhead}
    {selectedSegId}
    {selectedOverlayId}
    onSeek={seek}
    onSelectSegment={(id) => {
      selectedSegId = id;
      selectedOverlayId = "";
    }}
    onSelectOverlay={(id) => {
      selectedOverlayId = id;
      selectedSegId = "";
    }}
    onPreview={(s) => (dragPreview = s)}
    onCommit={apply}
  />
</div>
