<script lang="ts">
  import { updateOverlay, type EditState, type TextOverlay } from "./edl";
  import { containRect } from "./geometry";
  import { rasterizeOverlay } from "./textRaster";

  interface Props {
    edl: EditState;
    playhead: number;
    boxW: number;
    boxH: number;
    videoW: number;
    videoH: number;
    selectedId: string;
    onSelect: (id: string) => void;
    onPreview: (s: EditState | null) => void;
    onCommit: (s: EditState) => void;
  }

  let { edl, playhead, boxW, boxH, videoW, videoH, selectedId, onSelect, onPreview, onCommit }: Props = $props();

  let rect = $derived(containRect(boxW, boxH, videoW, videoH));
  let scale = $derived(rect.width / videoW);
  let visible = $derived(edl.overlays.filter((o) => o.id === selectedId || (playhead >= o.start && playhead < o.end)));

  let drag: { id: string; orig: EditState; startX: number; startY: number; ox: number; oy: number } | null = null;
  let pending: EditState | null = null;

  function down(e: PointerEvent, o: TextOverlay) {
    e.stopPropagation();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    onSelect(o.id);
    drag = { id: o.id, orig: edl, startX: e.clientX, startY: e.clientY, ox: o.x, oy: o.y };
  }

  function move(e: PointerEvent) {
    if (!drag || rect.width <= 0 || rect.height <= 0) return;
    pending = updateOverlay(drag.orig, drag.id, {
      x: drag.ox + (e.clientX - drag.startX) / rect.width,
      y: drag.oy + (e.clientY - drag.startY) / rect.height,
    });
    onPreview(pending);
  }

  function up() {
    drag = null;
    const result = pending;
    pending = null;
    if (result) onCommit(result);
  }
</script>

<div class="absolute inset-0 pointer-events-none overflow-hidden">
  {#each visible as o (o.id)}
    {@const r = rasterizeOverlay(o, videoH)}
    {@const active = playhead >= o.start && playhead < o.end}
    <img
      src={r.dataURL}
      alt={o.text}
      draggable="false"
      class="absolute pointer-events-auto cursor-move {o.id === selectedId ? 'outline-2 outline-dashed outline-sky-400' : ''} {active
        ? ''
        : 'opacity-40'}"
      style:left="{rect.left + o.x * rect.width}px"
      style:top="{rect.top + o.y * rect.height}px"
      style:width="{r.width * scale}px"
      onpointerdown={(e) => down(e, o)}
      onpointermove={move}
      onpointerup={up}
      onpointercancel={up}
    />
  {/each}
</div>
