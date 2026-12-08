<script lang="ts">
  import {
    moveOverlay,
    moveSegment,
    segmentDuration,
    segmentStarts,
    totalDuration,
    trimSegment,
    updateOverlay,
    type EditState,
    type Segment,
    type TextOverlay,
  } from "./edl";
  import { formatTime, rulerStep } from "./geometry";

  interface Props {
    edl: EditState;
    sourceDuration: number;
    filmstrip: string[];
    keyframes: number[];
    playhead: number;
    selectedSegId: string;
    selectedOverlayId: string;
    onSeek: (t: number) => void;
    onSelectSegment: (id: string) => void;
    onSelectOverlay: (id: string) => void;
    onPreview: (s: EditState | null) => void;
    onCommit: (s: EditState) => void;
  }

  let {
    edl,
    sourceDuration,
    filmstrip,
    keyframes,
    playhead,
    selectedSegId,
    selectedOverlayId,
    onSeek,
    onSelectSegment,
    onSelectOverlay,
    onPreview,
    onCommit,
  }: Props = $props();

  let width = $state(600);
  let trackEl = $state<HTMLDivElement | null>(null);
  let total = $derived(Math.max(totalDuration(edl), 0.001));
  let pxPerSec = $derived(width / total);
  let starts = $derived(segmentStarts(edl));
  let step = $derived(rulerStep(total, width));
  let ticks = $derived(Array.from({ length: Math.floor(total / step) + 1 }, (_, i) => i * step));

  type Drag =
    | { kind: "scrub" }
    | { kind: "move"; orig: EditState; from: number; startX: number; mids: number[]; active: boolean }
    | { kind: "trim"; orig: EditState; id: string; edge: "start" | "end"; startX: number; origSrc: number; speed: number; pps: number }
    | { kind: "ovMove"; orig: EditState; id: string; startX: number; origStart: number; pps: number }
    | { kind: "ovResize"; orig: EditState; id: string; edge: "start" | "end"; startX: number; origVal: number; pps: number };

  let drag: Drag | null = null;
  let pending: EditState | null = null;

  function preview(s: EditState) {
    pending = s;
    onPreview(s);
  }

  function capture(e: PointerEvent) {
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
  }

  function timeAtClientX(clientX: number): number {
    if (!trackEl) return 0;
    const rect = trackEl.getBoundingClientRect();
    return Math.min(Math.max((clientX - rect.left) / pxPerSec, 0), total);
  }

  function thumbsFor(seg: Segment): string[] {
    if (filmstrip.length === 0) return [];
    const per = sourceDuration / filmstrip.length;
    const out = filmstrip.filter((_, i) => {
      const mid = (i + 0.5) * per;
      return mid >= seg.srcStart && mid < seg.srcEnd;
    });
    if (out.length > 0) return out;
    return [filmstrip[Math.min(filmstrip.length - 1, Math.floor(seg.srcStart / per))]];
  }

  function keyframeTicks(seg: Segment): number[] {
    if (keyframes.length > 300) return [];
    return keyframes.filter((k) => k > seg.srcStart && k < seg.srcEnd).map((k) => ((k - seg.srcStart) / seg.speed) * pxPerSec);
  }

  function onTrackDown(e: PointerEvent) {
    capture(e);
    drag = { kind: "scrub" };
    onSeek(timeAtClientX(e.clientX));
  }

  function onSegDown(e: PointerEvent, index: number) {
    e.stopPropagation();
    capture(e);
    onSelectSegment(edl.segments[index].id);
    const mids = edl.segments.map((s, i) => (starts[i] + segmentDuration(s) / 2) * pxPerSec);
    drag = { kind: "move", orig: edl, from: index, startX: e.clientX, mids, active: false };
  }

  function onHandleDown(e: PointerEvent, seg: Segment, edge: "start" | "end") {
    e.stopPropagation();
    capture(e);
    drag = {
      kind: "trim",
      orig: edl,
      id: seg.id,
      edge,
      startX: e.clientX,
      origSrc: edge === "start" ? seg.srcStart : seg.srcEnd,
      speed: seg.speed,
      pps: pxPerSec,
    };
  }

  function onOverlayDown(e: PointerEvent, ov: TextOverlay, part: "body" | "start" | "end") {
    e.stopPropagation();
    capture(e);
    onSelectOverlay(ov.id);
    if (part === "body") {
      drag = { kind: "ovMove", orig: edl, id: ov.id, startX: e.clientX, origStart: ov.start, pps: pxPerSec };
    } else {
      drag = {
        kind: "ovResize",
        orig: edl,
        id: ov.id,
        edge: part,
        startX: e.clientX,
        origVal: part === "start" ? ov.start : ov.end,
        pps: pxPerSec,
      };
    }
  }

  function onPointerMove(e: PointerEvent) {
    if (!drag) return;
    switch (drag.kind) {
      case "scrub":
        onSeek(timeAtClientX(e.clientX));
        break;
      case "move": {
        const dx = e.clientX - drag.startX;
        if (!drag.active && Math.abs(dx) < 5) return;
        drag.active = true;
        const x = (drag.mids[drag.from] ?? 0) + dx;
        const from = drag.from;
        const to = drag.mids.filter((m, i) => i !== from && m < x).length;
        preview(moveSegment(drag.orig, from, to));
        break;
      }
      case "trim": {
        const dSrc = ((e.clientX - drag.startX) / drag.pps) * drag.speed;
        preview(trimSegment(drag.orig, drag.id, drag.edge, drag.origSrc + dSrc, sourceDuration));
        break;
      }
      case "ovMove":
        preview(moveOverlay(drag.orig, drag.id, drag.origStart + (e.clientX - drag.startX) / drag.pps));
        break;
      case "ovResize": {
        const v = drag.origVal + (e.clientX - drag.startX) / drag.pps;
        preview(updateOverlay(drag.orig, drag.id, drag.edge === "start" ? { start: v } : { end: v }));
        break;
      }
    }
  }

  function onPointerUp() {
    const d = drag;
    drag = null;
    const result = pending;
    pending = null;
    if (!d || d.kind === "scrub") return;
    if (result) onCommit(result);
    else onPreview(null);
  }
</script>

<div
  class="select-none text-[10px] text-slate-400 shrink-0"
  onpointermove={onPointerMove}
  onpointerup={onPointerUp}
  onpointercancel={onPointerUp}
>
  <div class="relative h-4 overflow-hidden" bind:clientWidth={width}>
    {#each ticks as t}
      <span class="absolute top-0 font-mono" style:left="{t * pxPerSec}px">{formatTime(t)}</span>
    {/each}
  </div>

  <div
    bind:this={trackEl}
    class="relative h-16 rounded-md bg-slate-950 border border-slate-800 cursor-pointer overflow-hidden"
    role="slider"
    aria-label="Timeline"
    aria-valuemin={0}
    aria-valuemax={total}
    aria-valuenow={playhead}
    tabindex="-1"
    onpointerdown={onTrackDown}
  >
    {#each edl.segments as seg, i (seg.id)}
      <div
        class="absolute top-0 bottom-0 overflow-hidden rounded-sm border bg-slate-800 cursor-grab {seg.id === selectedSegId
          ? 'border-sky-400 ring-1 ring-sky-400 z-10'
          : 'border-slate-700'}"
        style:left="{starts[i] * pxPerSec}px"
        style:width="{segmentDuration(seg) * pxPerSec}px"
        role="button"
        tabindex="-1"
        onpointerdown={(e) => onSegDown(e, i)}
      >
        <div class="flex h-full bg-slate-950/90 opacity-90 pointer-events-none">
          {#each thumbsFor(seg) as th}
            <img src="data:image/jpeg;base64,{th}" alt="" class="h-full flex-1 min-w-0 object-contain border-r border-slate-900/70 last:border-r-0" draggable="false" />
          {/each}
        </div>
        {#each keyframeTicks(seg) as kx}
          <span class="absolute top-0 h-1.5 w-px bg-emerald-400/70 pointer-events-none" style:left="{kx}px"></span>
        {/each}
        {#if seg.speed !== 1}
          <span class="absolute top-0.5 right-1 px-1 rounded bg-amber-500 text-slate-950 font-bold pointer-events-none">{seg.speed}×</span>
        {/if}
        <span class="absolute bottom-0.5 left-1 px-1 rounded bg-slate-950/80 font-mono pointer-events-none">
          {formatTime(seg.srcStart)}–{formatTime(seg.srcEnd)}
        </span>
        {#if seg.id === selectedSegId}
          <div
            class="absolute left-0 top-0 bottom-0 w-2 bg-sky-400/80 cursor-ew-resize"
            role="button"
            tabindex="-1"
            aria-label="Trim start"
            onpointerdown={(e) => onHandleDown(e, seg, "start")}
          ></div>
          <div
            class="absolute right-0 top-0 bottom-0 w-2 bg-sky-400/80 cursor-ew-resize"
            role="button"
            tabindex="-1"
            aria-label="Trim end"
            onpointerdown={(e) => onHandleDown(e, seg, "end")}
          ></div>
        {/if}
      </div>
    {/each}
    <div class="absolute top-0 bottom-0 w-0.5 bg-rose-500 pointer-events-none z-20" style:left="{playhead * pxPerSec}px"></div>
  </div>

  <div
    class="relative h-6 mt-1 rounded-md bg-slate-950/60 border border-slate-800/60 overflow-hidden"
    role="presentation"
    onpointerdown={onTrackDown}
  >
    {#each edl.overlays as ov (ov.id)}
      <div
        class="absolute top-0.5 bottom-0.5 rounded flex items-center cursor-grab text-[10px] text-white {ov.id === selectedOverlayId
          ? 'bg-violet-500 ring-1 ring-violet-300'
          : 'bg-violet-700/80'}"
        style:left="{ov.start * pxPerSec}px"
        style:width="{Math.max(6, (ov.end - ov.start) * pxPerSec)}px"
        role="button"
        tabindex="-1"
        onpointerdown={(e) => onOverlayDown(e, ov, "body")}
      >
        <div class="absolute left-0 top-0 bottom-0 w-1.5 cursor-ew-resize" role="button" tabindex="-1" aria-label="Text start" onpointerdown={(e) => onOverlayDown(e, ov, "start")}></div>
        <span class="px-2 truncate pointer-events-none">{ov.text}</span>
        <div class="absolute right-0 top-0 bottom-0 w-1.5 cursor-ew-resize" role="button" tabindex="-1" aria-label="Text end" onpointerdown={(e) => onOverlayDown(e, ov, "end")}></div>
      </div>
    {/each}
    <div class="absolute top-0 bottom-0 w-0.5 bg-rose-500/60 pointer-events-none" style:left="{playhead * pxPerSec}px"></div>
  </div>
</div>
