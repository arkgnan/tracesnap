import type { TextOverlay } from "./edl";

export interface RasterResult {
  dataURL: string;
  base64: string; // tanpa prefix data URL, untuk dikirim ke Go
  width: number; // px pada resolusi asli video
  height: number;
}

const cache = new Map<string, RasterResult>();

export function overlayFontPx(o: Pick<TextOverlay, "fontScale">, videoH: number): number {
  return Math.max(12, Math.round(o.fontScale * videoH));
}

/**
 * Merender label menjadi PNG transparan pada resolusi asli video. PNG yang SAMA dipakai untuk
 * preview (diskalakan) dan export FFmpeg (overlay), sehingga hasil WYSIWYG di semua OS.
 */
export function rasterizeOverlay(o: TextOverlay, videoH: number): RasterResult {
  const key = `${o.text}|${o.color}|${o.bgColor}|${o.fontScale}|${videoH}`;
  const hit = cache.get(key);
  if (hit) return hit;

  const fontPx = overlayFontPx(o, videoH);
  const font = `bold ${fontPx}px sans-serif`;
  const padX = Math.round(fontPx * 0.6);
  const padY = Math.round(fontPx * 0.35);

  const measure = document.createElement("canvas").getContext("2d")!;
  measure.font = font;
  const textW = Math.ceil(measure.measureText(o.text).width);

  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, textW + padX * 2);
  canvas.height = Math.ceil(fontPx * 1.25) + padY * 2;
  const ctx = canvas.getContext("2d")!;

  if (o.bgColor !== "transparent") {
    ctx.fillStyle = o.bgColor;
    ctx.beginPath();
    ctx.roundRect(0, 0, canvas.width, canvas.height, Math.round(fontPx * 0.35));
    ctx.fill();
  }
  ctx.font = font;
  ctx.textBaseline = "middle";
  ctx.fillStyle = o.color;
  ctx.fillText(o.text, padX, canvas.height / 2);

  const dataURL = canvas.toDataURL("image/png");
  const res: RasterResult = {
    dataURL,
    base64: dataURL.slice(dataURL.indexOf(",") + 1),
    width: canvas.width,
    height: canvas.height,
  };
  if (cache.size > 64) cache.clear();
  cache.set(key, res);
  return res;
}
