<script lang="ts">
    import { onMount } from "svelte";

    interface Props {
        imageBase64: string;
        onExport: (annotatedBase64: string) => void;
    }

    let { imageBase64, onExport }: Props = $props();

    type Tool =
        | "select"
        | "rect"
        | "arrow"
        | "line"
        | "highlighter"
        | "pen"
        | "text"
        | "blur"
        | "censor";

    interface DrawShape {
        id: string;
        tool: Exclude<Tool, "select">;
        color: string;
        strokeWidth: number;
        x1: number;
        y1: number;
        x2: number;
        y2: number;
        points?: { x: number; y: number }[];
        text?: string;
        hasBg?: boolean;
        bgColor?: string;
    }

    const PALETTE = [
        { hex: "#E11D48", name: "Crimson" },
        { hex: "#F59E0B", name: "Amber" },
        { hex: "#10B981", name: "Emerald" },
        { hex: "#2563EB", name: "Sapphire" },
        { hex: "#0F172A", name: "Black" },
    ] as const;

    const TEXT_BG_PALETTE = [
        { hex: "#0F172A", name: "Black" },
        { hex: "#FFFFFF", name: "White" },
        { hex: "#E11D48", name: "Crimson" },
        { hex: "#F59E0B", name: "Amber" },
        { hex: "#10B981", name: "Emerald" },
        { hex: "#2563EB", name: "Sapphire" },
    ] as const;

    const STROKE_OPTIONS = [
        { value: 4, label: "4px" },
        { value: 8, label: "8px" },
        { value: 12, label: "12px" },
    ] as const;

    const MAX_UNDO_STEPS = 50;
    const MAX_CANVAS_SIDE = 8192;

    let canvasEl: HTMLCanvasElement;
    let offscreenCanvas: HTMLCanvasElement | null = null;
    let blurScratchCanvas: HTMLCanvasElement | null = null;
    let canvasW = 0;
    let canvasH = 0;
    let redrawRafId: number | null = null;
    let imgObj = new Image();

    let activeTool = $state<Tool>("rect");
    let activeColor = $state<string>("#E11D48");
    let activeStroke = $state<number>(4);

    let showColorPicker = $derived(
        activeTool !== "blur" &&
            activeTool !== "censor" &&
            activeTool !== "select",
    );

    let showStrokePicker = $derived(
        activeTool === "arrow" ||
            activeTool === "line" ||
            activeTool === "rect" ||
            activeTool === "text" ||
            activeTool === "pen",
    );

    // Text Tool specific options
    let textUseBg = $state<boolean>(true);
    let textBgColor = $state<string>("#0F172A");
    let pendingTextPos = $state<{ x: number; y: number } | null>(null);
    let pendingTextInput = $state<string>("");
    let textInputEl = $state<HTMLInputElement | null>(null);
    let censorColor = $state<string>("#0F172A");

    // Drawing, Undo/Redo (50-step snapshot stack), Selection, & Pan/Zoom State
    type ResizeHandle = "nw" | "ne" | "sw" | "se" | "start" | "end";

    let shapes = $state<DrawShape[]>([]);
    let undoStack = $state<DrawShape[][]>([]);
    let redoStack = $state<DrawShape[][]>([]);
    let currentShape = $state<DrawShape | null>(null);
    let selectedShapeId = $state<string | null>(null);
    let drawing = $state(false);
    let draggingShape = $state(false);
    let resizingHandle = $state<ResizeHandle | null>(null);
    let dragDirty = false;
    let dragLastPt = $state<{ x: number; y: number } | null>(null);
    let flattenTimer: ReturnType<typeof setTimeout> | null = null;
    let latestBase64 = "";

    function cloneShapes(list: DrawShape[]): DrawShape[] {
        return list.map((s) => ({
            ...s,
            points: s.points ? s.points.map((p) => ({ ...p })) : undefined,
        }));
    }

    function pushUndoSnapshot() {
        const snap = cloneShapes(shapes);
        undoStack =
            undoStack.length >= MAX_UNDO_STEPS
                ? [...undoStack.slice(undoStack.length - MAX_UNDO_STEPS + 1), snap]
                : [...undoStack, snap];
        redoStack = [];
    }

    function selectTool(nextTool: Tool) {
        activeTool = nextTool;
        pendingTextPos = null;
        if (nextTool === "highlighter" && activeColor === "#E11D48") {
            activeColor = "#F59E0B";
        }
    }

    let zoom = $state<number>(1);
    let panX = $state<number>(0);
    let panY = $state<number>(0);
    let isPanning = $state<boolean>(false);
    let panStart = $state<{ x: number; y: number }>({ x: 0, y: 0 });
    let ctrlPressed = $state<boolean>(false);

    function getScaleFactor(): number {
        if (!canvasEl || canvasEl.width === 0) return 1;
        return Math.max(1, canvasEl.width / 1280);
    }

    function scheduleRedraw() {
        if (redrawRafId !== null) return;
        redrawRafId = requestAnimationFrame(() => {
            redrawRafId = null;
            redraw();
        });
    }

    function redraw() {
        if (!canvasEl || !offscreenCanvas || canvasW === 0 || canvasH === 0)
            return;
        const ctx = canvasEl.getContext("2d");
        if (!ctx) return;

        if (canvasEl.width !== canvasW) {
            canvasEl.width = canvasW;
        }
        if (canvasEl.height !== canvasH) {
            canvasEl.height = canvasH;
        }
        ctx.clearRect(0, 0, canvasW, canvasH);
        ctx.drawImage(offscreenCanvas, 0, 0);

        const allShapes = currentShape ? [...shapes, currentShape] : shapes;
        for (const s of allShapes) {
            drawSingleShape(ctx, s, s.id === selectedShapeId);
        }
    }

    function renderPixelatedBlur(
        ctx: CanvasRenderingContext2D,
        rx: number,
        ry: number,
        rw: number,
        rh: number,
    ) {
        if (!offscreenCanvas || canvasW === 0 || canvasH === 0) return;
        const clampedX = Math.max(0, Math.min(canvasW, rx));
        const clampedY = Math.max(0, Math.min(canvasH, ry));
        const clampedW = Math.min(canvasW - clampedX, rx + rw - clampedX);
        const clampedH = Math.min(canvasH - clampedY, ry + rh - clampedY);
        if (clampedW < 4 || clampedH < 4) return;

        const pixelSize = Math.max(10, Math.round(getScaleFactor() * 14));
        const sw = Math.max(1, Math.floor(clampedW / pixelSize));
        const sh = Math.max(1, Math.floor(clampedH / pixelSize));

        if (!blurScratchCanvas) {
            blurScratchCanvas = document.createElement("canvas");
        }
        if (blurScratchCanvas.width !== sw) blurScratchCanvas.width = sw;
        if (blurScratchCanvas.height !== sh) blurScratchCanvas.height = sh;

        const tctx = blurScratchCanvas.getContext("2d");
        if (tctx) {
            tctx.clearRect(0, 0, sw, sh);
            tctx.imageSmoothingEnabled = false;
            tctx.drawImage(
                offscreenCanvas,
                clampedX,
                clampedY,
                clampedW,
                clampedH,
                0,
                0,
                sw,
                sh,
            );

            ctx.save();
            ctx.imageSmoothingEnabled = false;
            ctx.drawImage(
                blurScratchCanvas,
                0,
                0,
                sw,
                sh,
                clampedX,
                clampedY,
                clampedW,
                clampedH,
            );
            ctx.restore();
        }
    }

    function drawSingleShape(
        ctx: CanvasRenderingContext2D,
        s: DrawShape,
        isSelected: boolean,
    ) {
        const scale = getScaleFactor();
        const lineW = Math.max(2, s.strokeWidth * scale);

        ctx.save();
        ctx.strokeStyle = s.color;
        ctx.fillStyle = s.color;
        ctx.lineWidth = lineW;
        ctx.lineCap = "round";
        ctx.lineJoin = "round";

        if (s.tool === "rect") {
            ctx.strokeRect(s.x1, s.y1, s.x2 - s.x1, s.y2 - s.y1);
        } else if (s.tool === "censor") {
            const rx = Math.min(s.x1, s.x2);
            const ry = Math.min(s.y1, s.y2);
            const rw = Math.abs(s.x2 - s.x1);
            const rh = Math.abs(s.y2 - s.y1);
            ctx.fillStyle = s.color;
            ctx.fillRect(rx, ry, rw, rh);
        } else if (s.tool === "blur") {
            const rx = Math.min(s.x1, s.x2);
            const ry = Math.min(s.y1, s.y2);
            const rw = Math.abs(s.x2 - s.x1);
            const rh = Math.abs(s.y2 - s.y1);
            renderPixelatedBlur(ctx, rx, ry, rw, rh);
        } else if (s.tool === "highlighter") {
            ctx.globalAlpha = 0.38;
            ctx.lineWidth = lineW * 4.5;
            ctx.lineCap = "butt";
            if (s.points && s.points.length > 1) {
                ctx.beginPath();
                ctx.moveTo(s.points[0].x, s.points[0].y);
                for (let i = 1; i < s.points.length; i++) {
                    ctx.lineTo(s.points[i].x, s.points[i].y);
                }
                ctx.stroke();
            } else {
                ctx.beginPath();
                ctx.moveTo(s.x1, s.y1);
                ctx.lineTo(s.x2, s.y2);
                ctx.stroke();
            }
        } else if (s.tool === "line") {
            ctx.beginPath();
            ctx.moveTo(s.x1, s.y1);
            ctx.lineTo(s.x2, s.y2);
            ctx.stroke();
        } else if (s.tool === "arrow") {
            const headLen = lineW * 3.8 + 8 * scale;
            const angle = Math.atan2(s.y2 - s.y1, s.x2 - s.x1);
            ctx.beginPath();
            ctx.moveTo(s.x1, s.y1);
            ctx.lineTo(s.x2, s.y2);
            ctx.stroke();

            ctx.beginPath();
            ctx.moveTo(s.x2, s.y2);
            ctx.lineTo(
                s.x2 - headLen * Math.cos(angle - Math.PI / 6),
                s.y2 - headLen * Math.sin(angle - Math.PI / 6),
            );
            ctx.lineTo(
                s.x2 - headLen * Math.cos(angle + Math.PI / 6),
                s.y2 - headLen * Math.sin(angle + Math.PI / 6),
            );
            ctx.closePath();
            ctx.fill();
        } else if (s.tool === "pen" && s.points && s.points.length > 1) {
            ctx.beginPath();
            ctx.moveTo(s.points[0].x, s.points[0].y);
            for (let i = 1; i < s.points.length; i++) {
                ctx.lineTo(s.points[i].x, s.points[i].y);
            }
            ctx.stroke();
        } else if (s.tool === "text" && s.text) {
            const fontSize = Math.round((16 + s.strokeWidth * 2.5) * scale);
            ctx.font = `bold ${fontSize}px sans-serif`;
            const metrics = ctx.measureText(s.text);
            const padX = Math.round(10 * scale);
            const padY = Math.round(6 * scale);

            if (s.hasBg) {
                ctx.fillStyle = s.bgColor || "#0F172A";
                ctx.beginPath();
                ctx.roundRect(
                    s.x1 - padX,
                    s.y1 - fontSize,
                    metrics.width + padX * 2,
                    fontSize + padY * 1.5,
                    6 * scale,
                );
                ctx.fill();
            }

            ctx.fillStyle = s.color;
            ctx.fillText(s.text, s.x1, s.y1);
        }

        if (isSelected) {
            const b = getShapeBounds(s);
            ctx.save();
            ctx.strokeStyle = "#38bdf8";
            ctx.fillStyle = "#0f172a";
            ctx.lineWidth = Math.max(2, 2 * scale);
            ctx.setLineDash([6 * scale, 4 * scale]);
            ctx.strokeRect(
                b.minX - 6,
                b.minY - 6,
                b.maxX - b.minX + 12,
                b.maxY - b.minY + 12,
            );
            ctx.setLineDash([]);
            const hs = Math.max(7, 7 * scale);
            const drawHandle = (hx: number, hy: number) => {
                ctx.fillRect(hx - hs / 2, hy - hs / 2, hs, hs);
                ctx.strokeRect(hx - hs / 2, hy - hs / 2, hs, hs);
            };
            if (s.tool === "arrow" || s.tool === "line") {
                drawHandle(s.x1, s.y1);
                drawHandle(s.x2, s.y2);
            } else if (s.tool !== "text") {
                drawHandle(b.minX - 6, b.minY - 6);
                drawHandle(b.maxX + 6, b.minY - 6);
                drawHandle(b.minX - 6, b.maxY + 6);
                drawHandle(b.maxX + 6, b.maxY + 6);
            }
            ctx.restore();
        }

        ctx.restore();
    }

    function getShapeBounds(s: DrawShape) {
        if (
            (s.tool === "pen" || s.tool === "highlighter") &&
            s.points?.length
        ) {
            let minX = Infinity,
                minY = Infinity,
                maxX = -Infinity,
                maxY = -Infinity;
            for (const p of s.points) {
                if (p.x < minX) minX = p.x;
                if (p.y < minY) minY = p.y;
                if (p.x > maxX) maxX = p.x;
                if (p.y > maxY) maxY = p.y;
            }
            return { minX, minY, maxX, maxY };
        }
        if (s.tool === "text" && s.text && canvasEl) {
            const ctx = canvasEl.getContext("2d");
            const scale = getScaleFactor();
            const fontSize = Math.round((16 + s.strokeWidth * 2.5) * scale);
            if (ctx) {
                ctx.font = `bold ${fontSize}px sans-serif`;
                const w = ctx.measureText(s.text).width;
                return {
                    minX: s.x1 - 8,
                    minY: s.y1 - fontSize,
                    maxX: s.x1 + w + 8,
                    maxY: s.y1 + 8,
                };
            }
        }
        return {
            minX: Math.min(s.x1, s.x2),
            minY: Math.min(s.y1, s.y2),
            maxX: Math.max(s.x1, s.x2),
            maxY: Math.max(s.y1, s.y2),
        };
    }

    function hitTestResizeHandle(
        pt: { x: number; y: number },
        s: DrawShape,
    ): ResizeHandle | null {
        const tol = 14 * getScaleFactor();
        if (s.tool === "arrow" || s.tool === "line") {
            if (Math.hypot(pt.x - s.x1, pt.y - s.y1) <= tol) return "start";
            if (Math.hypot(pt.x - s.x2, pt.y - s.y2) <= tol) return "end";
            return null;
        }
        if (s.tool === "text") return null;
        const b = getShapeBounds(s);
        const corners: [ResizeHandle, number, number][] = [
            ["nw", b.minX - 6, b.minY - 6],
            ["ne", b.maxX + 6, b.minY - 6],
            ["sw", b.minX - 6, b.maxY + 6],
            ["se", b.maxX + 6, b.maxY + 6],
        ];
        for (const [h, cx, cy] of corners) {
            if (Math.abs(pt.x - cx) <= tol && Math.abs(pt.y - cy) <= tol) {
                return h;
            }
        }
        return null;
    }

    function hitTestShape(pt: { x: number; y: number }): DrawShape | null {
        const pad = 14 * getScaleFactor();
        for (let i = shapes.length - 1; i >= 0; i--) {
            const b = getShapeBounds(shapes[i]);
            if (
                pt.x >= b.minX - pad &&
                pt.x <= b.maxX + pad &&
                pt.y >= b.minY - pad &&
                pt.y <= b.maxY + pad
            ) {
                return shapes[i];
            }
        }
        return null;
    }

    function getCanvasCoords(e: PointerEvent) {
        const rect = canvasEl.getBoundingClientRect();
        const scaleX = canvasEl.width / rect.width;
        const scaleY = canvasEl.height / rect.height;
        return {
            x: (e.clientX - rect.left) * scaleX,
            y: (e.clientY - rect.top) * scaleY,
        };
    }

    function handlePointerDown(e: PointerEvent) {
        if (e.button !== 0 && e.button !== 1) return;
        try {
            canvasEl?.setPointerCapture?.(e.pointerId);
        } catch {
            // Ignore pointer capture error on synthetic events
        }

        // Ctrl + Drag or Middle Mouse Click -> Pan canvas
        if (e.button === 1 || e.ctrlKey || ctrlPressed) {
            isPanning = true;
            panStart = { x: e.clientX - panX, y: e.clientY - panY };
            return;
        }

        const pt = getCanvasCoords(e);

        if (activeTool === "select") {
            if (selectedShapeId) {
                const curSel = shapes.find((s) => s.id === selectedShapeId);
                if (curSel) {
                    const hitHandle = hitTestResizeHandle(pt, curSel);
                    if (hitHandle) {
                        resizingHandle = hitHandle;
                        dragDirty = false;
                        dragLastPt = pt;
                        return;
                    }
                }
            }
            const hit = hitTestShape(pt);
            if (hit) {
                selectedShapeId = hit.id;
                draggingShape = true;
                dragDirty = false;
                dragLastPt = pt;
                redraw();
            } else {
                selectedShapeId = null;
                isPanning = true;
                panStart = { x: e.clientX - panX, y: e.clientY - panY };
                redraw();
            }
            return;
        }

        selectedShapeId = null;

        if (activeTool === "text") {
            pendingTextPos = pt;
            pendingTextInput = "";
            setTimeout(() => textInputEl?.focus(), 20);
            return;
        }

        drawing = true;
        currentShape = {
            id: `sh-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            tool: activeTool,
            color: activeTool === "censor" ? censorColor : activeColor,
            strokeWidth: activeStroke,
            x1: pt.x,
            y1: pt.y,
            x2: pt.x,
            y2: pt.y,
            points:
                activeTool === "pen" || activeTool === "highlighter"
                    ? [pt]
                    : undefined,
        };
    }

    function handlePointerMove(e: PointerEvent) {
        if (isPanning) {
            panX = e.clientX - panStart.x;
            panY = e.clientY - panStart.y;
            return;
        }

        if (resizingHandle && selectedShapeId) {
            const pt = getCanvasCoords(e);
            if (!dragDirty) {
                pushUndoSnapshot();
                dragDirty = true;
            }
            shapes = shapes.map((s) => {
                if (s.id !== selectedShapeId) return s;
                if (resizingHandle === "start") {
                    return { ...s, x1: pt.x, y1: pt.y };
                }
                if (resizingHandle === "end") {
                    return { ...s, x2: pt.x, y2: pt.y };
                }
                const b = getShapeBounds(s);
                const oldW = Math.max(4, b.maxX - b.minX);
                const oldH = Math.max(4, b.maxY - b.minY);
                const anchorX =
                    resizingHandle === "nw" || resizingHandle === "sw"
                        ? b.maxX
                        : b.minX;
                const anchorY =
                    resizingHandle === "nw" || resizingHandle === "ne"
                        ? b.maxY
                        : b.minY;
                const newMinX = Math.min(anchorX, pt.x);
                const newMaxX = Math.max(anchorX, pt.x);
                const newMinY = Math.min(anchorY, pt.y);
                const newMaxY = Math.max(anchorY, pt.y);
                const sx = Math.max(6, newMaxX - newMinX) / oldW;
                const sy = Math.max(6, newMaxY - newMinY) / oldH;

                if (s.points?.length) {
                    return {
                        ...s,
                        points: s.points.map((p) => ({
                            x: newMinX + (p.x - b.minX) * sx,
                            y: newMinY + (p.y - b.minY) * sy,
                        })),
                    };
                }
                return {
                    ...s,
                    x1: newMinX + (s.x1 - b.minX) * sx,
                    y1: newMinY + (s.y1 - b.minY) * sy,
                    x2: newMinX + (s.x2 - b.minX) * sx,
                    y2: newMinY + (s.y2 - b.minY) * sy,
                };
            });
            scheduleRedraw();
            return;
        }

        if (draggingShape && selectedShapeId && dragLastPt) {
            const pt = getCanvasCoords(e);
            const dx = pt.x - dragLastPt.x;
            const dy = pt.y - dragLastPt.y;
            if (!dragDirty && (Math.abs(dx) > 0.5 || Math.abs(dy) > 0.5)) {
                pushUndoSnapshot();
                dragDirty = true;
            }
            dragLastPt = pt;

            shapes = shapes.map((s) => {
                if (s.id !== selectedShapeId) return s;
                return {
                    ...s,
                    x1: s.x1 + dx,
                    y1: s.y1 + dy,
                    x2: s.x2 + dx,
                    y2: s.y2 + dy,
                    points: s.points?.map((p) => ({
                        x: p.x + dx,
                        y: p.y + dy,
                    })),
                };
            });
            scheduleRedraw();
            return;
        }

        if (!drawing || !currentShape) return;
        const pt = getCanvasCoords(e);
        if (
            (currentShape.tool === "pen" ||
                currentShape.tool === "highlighter") &&
            currentShape.points
        ) {
            currentShape.points = [...currentShape.points, pt];
        } else {
            currentShape.x2 = pt.x;
            currentShape.y2 = pt.y;
        }
        scheduleRedraw();
    }

    function handlePointerUp() {
        if (isPanning) {
            isPanning = false;
            return;
        }
        if (resizingHandle) {
            resizingHandle = null;
            dragDirty = false;
            dragLastPt = null;
            scheduleFlatten();
            return;
        }
        if (draggingShape) {
            draggingShape = false;
            dragDirty = false;
            dragLastPt = null;
            scheduleFlatten();
            return;
        }
        if (!drawing || !currentShape) return;
        drawing = false;
        const shapeToCommit = currentShape;
        currentShape = null;
        const isTiny =
            shapeToCommit.tool !== "pen" &&
            shapeToCommit.tool !== "highlighter" &&
            Math.hypot(
                shapeToCommit.x2 - shapeToCommit.x1,
                shapeToCommit.y2 - shapeToCommit.y1,
            ) < 3;
        if (isTiny) {
            redraw();
            return;
        }
        pushUndoSnapshot();
        shapes = [...shapes, shapeToCommit];
        redraw();
        scheduleFlatten();
    }

    function commitPendingText() {
        if (pendingTextPos && pendingTextInput.trim()) {
            pushUndoSnapshot();
            shapes = [
                ...shapes,
                {
                    id: `txt-${Date.now()}`,
                    tool: "text",
                    color: activeColor,
                    strokeWidth: activeStroke,
                    x1: pendingTextPos.x,
                    y1: pendingTextPos.y,
                    x2: pendingTextPos.x,
                    y2: pendingTextPos.y,
                    text: pendingTextInput.trim(),
                    hasBg: textUseBg,
                    bgColor: textBgColor,
                },
            ];
            redraw();
            scheduleFlatten();
        }
        pendingTextPos = null;
        pendingTextInput = "";
    }

    function scheduleFlatten() {
        if (flattenTimer) clearTimeout(flattenTimer);
        flattenTimer = setTimeout(() => {
            flattenTimer = null;
            emitFlattened();
        }, 160);
    }

    function emitFlattened(): string {
        if (!canvasEl) return latestBase64;
        const prevSel = selectedShapeId;
        if (prevSel) {
            selectedShapeId = null;
            redraw();
        }
        const dataURL = canvasEl.toDataURL("image/png");
        const rawBase64 = dataURL.replace(/^data:image\/png;base64,/, "");
        latestBase64 = rawBase64;
        onExport(rawBase64);
        if (prevSel) {
            selectedShapeId = prevSel;
            redraw();
        }
        return rawBase64;
    }

    export function flushPNG(): string {
        if (flattenTimer) {
            clearTimeout(flattenTimer);
            flattenTimer = null;
        }
        return emitFlattened();
    }

    function handleUndo() {
        if (undoStack.length === 0) return;
        const prev = undoStack[undoStack.length - 1];
        undoStack = undoStack.slice(0, -1);
        redoStack = [...redoStack, cloneShapes(shapes)].slice(-MAX_UNDO_STEPS);
        shapes = prev;
        selectedShapeId = null;
        redraw();
        scheduleFlatten();
    }

    function handleRedo() {
        if (redoStack.length === 0) return;
        const next = redoStack[redoStack.length - 1];
        redoStack = redoStack.slice(0, -1);
        undoStack = [...undoStack, cloneShapes(shapes)].slice(-MAX_UNDO_STEPS);
        shapes = next;
        selectedShapeId = null;
        redraw();
        scheduleFlatten();
    }

    function handleClear() {
        if (shapes.length > 0) {
            pushUndoSnapshot();
        }
        shapes = [];
        selectedShapeId = null;
        zoom = 1;
        panX = 0;
        panY = 0;
        redraw();
        scheduleFlatten();
    }

    function setActual100Zoom() {
        if (!canvasEl || canvasW === 0) return;
        const baseRectWidth = canvasEl.getBoundingClientRect().width / zoom;
        if (baseRectWidth > 0) {
            zoom = Math.min(
                4,
                Math.max(0.5, Number((canvasW / baseRectWidth).toFixed(2))),
            );
            panX = 0;
            panY = 0;
        }
    }

    function handleWheel(e: WheelEvent) {
        e.preventDefault();
        if (e.ctrlKey || e.metaKey) {
            const delta = e.deltaY < 0 ? 0.15 : -0.15;
            zoom = Math.min(
                4,
                Math.max(0.5, Number((zoom + delta).toFixed(2))),
            );
        } else {
            panX -= e.deltaX;
            panY -= e.deltaY;
        }
    }

    function handleKeyDown(e: KeyboardEvent) {
        if (e.key === "Control" || e.metaKey) {
            ctrlPressed = true;
        }

        const tag = (e.target as HTMLElement)?.tagName;
        if (tag === "INPUT" || tag === "TEXTAREA") return;

        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "z") {
            e.preventDefault();
            if (e.shiftKey) {
                handleRedo();
            } else {
                handleUndo();
            }
            return;
        }

        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "y") {
            e.preventDefault();
            handleRedo();
            return;
        }

        if ((e.key === "Delete" || e.key === "Backspace") && selectedShapeId) {
            e.preventDefault();
            pushUndoSnapshot();
            shapes = shapes.filter((s) => s.id !== selectedShapeId);
            selectedShapeId = null;
            redraw();
            scheduleFlatten();
            return;
        }

        if (e.ctrlKey || e.metaKey || e.altKey) return;

        switch (e.key.toLowerCase()) {
            case "v":
                selectTool("select");
                break;
            case "r":
                selectTool("rect");
                break;
            case "a":
                selectTool("arrow");
                break;
            case "l":
                selectTool("line");
                break;
            case "h":
                selectTool("highlighter");
                break;
            case "p":
                selectTool("pen");
                break;
            case "t":
                selectTool("text");
                break;
            case "b":
                selectTool("blur");
                break;
            case "s":
                selectTool("censor");
                break;
        }
    }

    function handleKeyUp(e: KeyboardEvent) {
        if (e.key === "Control" || !e.ctrlKey) {
            ctrlPressed = false;
        }
    }

    function handleWindowBlur() {
        ctrlPressed = false;
        isPanning = false;
        draggingShape = false;
        resizingHandle = null;
        drawing = false;
        currentShape = null;
    }

    $effect(() => {
        const b64 = imageBase64;
        if (!b64) return;
        latestBase64 = b64;
        shapes = [];
        undoStack = [];
        redoStack = [];
        currentShape = null;
        selectedShapeId = null;
        pendingTextPos = null;
        pendingTextInput = "";
        zoom = 1;
        panX = 0;
        panY = 0;

        imgObj.onload = () => {
            const maxDim = Math.max(
                imgObj.naturalWidth,
                imgObj.naturalHeight,
                1,
            );
            const clampScale = Math.min(1, MAX_CANVAS_SIDE / maxDim);
            canvasW = Math.max(1, Math.round(imgObj.naturalWidth * clampScale));
            canvasH = Math.max(
                1,
                Math.round(imgObj.naturalHeight * clampScale),
            );
            offscreenCanvas = document.createElement("canvas");
            offscreenCanvas.width = canvasW;
            offscreenCanvas.height = canvasH;
            offscreenCanvas
                .getContext("2d")
                ?.drawImage(imgObj, 0, 0, canvasW, canvasH);
            redraw();
        };
        imgObj.src = `data:image/png;base64,${b64}`;
    });

    onMount(() => {
        window.addEventListener("keydown", handleKeyDown, true);
        window.addEventListener("keyup", handleKeyUp, true);
        window.addEventListener("blur", handleWindowBlur);

        return () => {
            if (redrawRafId !== null) cancelAnimationFrame(redrawRafId);
            if (flattenTimer) clearTimeout(flattenTimer);
            window.removeEventListener("keydown", handleKeyDown, true);
            window.removeEventListener("keyup", handleKeyUp, true);
            window.removeEventListener("blur", handleWindowBlur);
        };
    });
</script>

<div class="flex flex-col gap-2 w-full h-full min-h-0 items-center text-left">
    <!-- Row 1 Toolbar: Tools on Left + Undo / Redo / Reset Inline on Right -->
    <div
        class="flex items-center justify-between gap-1.5 w-full shrink-0 bg-slate-900 border border-slate-800 rounded-lg px-2 py-1.5 text-[11px]"
    >
        <div class="flex items-center gap-1 min-w-0">
            {#each [{ id: "select", label: "Select (V)" }, { id: "rect", label: "Rect (R)" }, { id: "arrow", label: "Arrow (A)" }, { id: "line", label: "Line (L)" }, { id: "highlighter", label: "Highlight (H)" }, { id: "pen", label: "Pen (P)" }, { id: "text", label: "Text (T)" }, { id: "blur", label: "Blur (B)" }, { id: "censor", label: "Censor (S)" }] as t (t.id)}
                <button
                    onclick={() => selectTool(t.id as Tool)}
                    title={t.label}
                    aria-label={t.label}
                    class="inline-flex items-center justify-center gap-1 px-2 py-1 rounded font-medium transition cursor-pointer whitespace-nowrap {activeTool ===
                    t.id
                        ? 'bg-sky-500 text-slate-950 font-semibold'
                        : 'bg-slate-800 hover:bg-slate-700 text-slate-300'}"
                >
                    {#if t.id === "select"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4l7 16 2.5-6.5L20 11 4 4z"/></svg>
                    {:else if t.id === "rect"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="5" width="16" height="14" rx="2"/></svg>
                    {:else if t.id === "arrow"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 19L19 5"/><path d="M10 5h9v9"/></svg>
                    {:else if t.id === "line"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M4 19L20 5"/></svg>
                    {:else if t.id === "highlighter"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 11l-6 6v3h9l3-3"/><path d="M22 12l-4.6 4.6a2 2 0 0 1-2.8 0l-5.2-5.2a2 2 0 0 1 0-2.8L14 4"/></svg>
                    {:else if t.id === "pen"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>
                    {:else if t.id === "text"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 6h14"/><path d="M12 6v13"/><path d="M9 19h6"/></svg>
                    {:else if t.id === "blur"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="currentColor"><rect x="4" y="4" width="4" height="4" rx="0.5"/><rect x="10" y="4" width="4" height="4" rx="0.5" opacity="0.55"/><rect x="16" y="4" width="4" height="4" rx="0.5"/><rect x="4" y="10" width="4" height="4" rx="0.5" opacity="0.55"/><rect x="10" y="10" width="4" height="4" rx="0.5"/><rect x="16" y="10" width="4" height="4" rx="0.5" opacity="0.55"/><rect x="4" y="16" width="4" height="4" rx="0.5"/><rect x="10" y="16" width="4" height="4" rx="0.5" opacity="0.55"/><rect x="16" y="16" width="4" height="4" rx="0.5"/></svg>
                    {:else if t.id === "censor"}
                        <svg class="w-3.5 h-3.5 shrink-0 xl:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="8" width="18" height="8" rx="1.5" fill="currentColor" fill-opacity="0.35"/><path d="M4 4l16 16"/></svg>
                    {/if}
                    <span class="hidden xl:inline">{t.label}</span>
                </button>
            {/each}
        </div>

        <!-- Undo / Redo / Reset at right end of top row -->
        <div class="flex items-center gap-1 shrink-0">
            <button
                onclick={handleUndo}
                disabled={undoStack.length === 0}
                title="Undo (Ctrl+Z)"
                aria-label="Undo (Ctrl+Z)"
                class="inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 disabled:opacity-40 text-slate-200 font-medium cursor-pointer"
            >
                <svg class="w-3.5 h-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 14L4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5v0a5.5 5.5 0 0 1-5.5 5.5H11"/></svg>
                <span class="hidden sm:inline">Undo</span>
            </button>
            <button
                onclick={handleRedo}
                disabled={redoStack.length === 0}
                title="Redo (Ctrl+Y / Ctrl+Shift+Z)"
                aria-label="Redo (Ctrl+Y / Ctrl+Shift+Z)"
                class="inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 disabled:opacity-40 text-slate-200 font-medium cursor-pointer"
            >
                <svg class="w-3.5 h-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 14l5-5-5-5"/><path d="M20 9H9.5A5.5 5.5 0 0 0 4 14.5v0A5.5 5.5 0 0 0 9.5 20H13"/></svg>
                <span class="hidden sm:inline">Redo</span>
            </button>
            <button
                onclick={handleClear}
                disabled={shapes.length === 0 &&
                    undoStack.length === 0 &&
                    redoStack.length === 0 &&
                    zoom === 1 &&
                    panX === 0 &&
                    panY === 0}
                title="Reset annotations & zoom"
                aria-label="Reset annotations & zoom"
                class="inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 disabled:opacity-40 text-slate-200 font-medium cursor-pointer"
            >
                <svg class="w-3.5 h-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/></svg>
                <span class="hidden sm:inline">Reset</span>
            </button>
        </div>
    </div>

    <!-- Row 2 (Contextual Sub-Toolbar: Color, Stroke, Text Options, or Censor Color) -->
    {#if showColorPicker || showStrokePicker || activeTool === "text" || activeTool === "censor"}
        <div
            class="flex flex-wrap items-center justify-between gap-2 w-full shrink-0 bg-slate-900/90 border border-slate-800 rounded-lg px-3 py-1 text-xs"
        >
            <div class="flex flex-wrap items-center gap-2.5">
                {#if showColorPicker}
                    <div
                        class="flex items-center gap-1.5 bg-slate-950 px-2 py-1 rounded border border-slate-800"
                    >
                        {#each PALETTE as col}
                            <button
                                onclick={() => (activeColor = col.hex)}
                                title={col.name}
                                aria-label={col.name}
                                class="w-3.5 h-3.5 rounded-full border transition cursor-pointer {activeColor ===
                                col.hex
                                    ? 'scale-125 ring-2 ring-white border-white'
                                    : 'border-slate-500'}"
                                style="background-color: {col.hex};"
                            ></button>
                        {/each}
                    </div>
                {/if}

                {#if showStrokePicker}
                    <div
                        class="flex items-center gap-1 bg-slate-950 p-0.5 rounded border border-slate-800"
                    >
                        <span class="text-slate-400">Stroke :</span>
                        {#each STROKE_OPTIONS as st}
                            <button
                                onclick={() => (activeStroke = st.value)}
                                class="px-2 py-0.5 rounded text-[11px] transition cursor-pointer {activeStroke ===
                                st.value
                                    ? 'bg-slate-700 text-white font-semibold'
                                    : 'text-slate-400 hover:text-slate-200'}"
                            >
                                {st.label}
                            </button>
                        {/each}
                    </div>
                {/if}

                {#if activeTool === "text"}
                    <div
                        class="flex items-center gap-2 border-l border-slate-800 pl-2.5"
                    >
                        <label
                            class="flex items-center gap-1.5 text-slate-200 cursor-pointer shrink-0"
                        >
                            <input
                                type="checkbox"
                                bind:checked={textUseBg}
                                class="accent-sky-500"
                            />
                            <span>Background</span>
                        </label>

                        {#if textUseBg}
                            <div class="flex items-center gap-1">
                                {#each TEXT_BG_PALETTE as bg}
                                    <button
                                        onclick={() => (textBgColor = bg.hex)}
                                        title={bg.name}
                                        aria-label={bg.name}
                                        class="w-3.5 h-3.5 rounded-full border transition cursor-pointer {textBgColor ===
                                        bg.hex
                                            ? 'scale-125 ring-2 ring-sky-400 border-white'
                                            : 'border-slate-500'}"
                                        style="background-color: {bg.hex};"
                                    ></button>
                                {/each}
                            </div>
                        {/if}
                    </div>
                {/if}

                {#if activeTool === "censor"}
                    <div class="flex items-center gap-2">
                        <span class="text-slate-300 font-medium">
                            Censor Color:
                        </span>
                        <div class="flex items-center gap-1.5">
                            {#each TEXT_BG_PALETTE as col}
                                <button
                                    onclick={() => (censorColor = col.hex)}
                                    title={col.name}
                                    aria-label={col.name}
                                    class="w-3.5 h-3.5 rounded-full border transition cursor-pointer {censorColor ===
                                    col.hex
                                        ? 'scale-125 ring-2 ring-sky-400 border-white'
                                        : 'border-slate-500'}"
                                    style="background-color: {col.hex};"
                                ></button>
                            {/each}
                        </div>
                    </div>
                {/if}
            </div>

            {#if activeTool === "text"}
                <span class="text-[11px] text-slate-400 truncate">
                    Click image to type • Enter to place
                </span>
            {:else if activeTool === "censor"}
                <span class="text-[11px] text-slate-400 truncate">
                    Drag area to solidly cover sensitive elements
                </span>
            {/if}
        </div>
    {/if}

    <!-- Inline Text Input when User Clicks Canvas with Text Tool (T) -->
    {#if pendingTextPos}
        <div
            class="flex items-center gap-2 w-full shrink-0 bg-slate-900 border border-sky-500/60 rounded-lg px-3 py-1.5 text-xs"
        >
            <span class="text-sky-400 font-semibold shrink-0">Text Label:</span>
            <input
                bind:this={textInputEl}
                type="text"
                bind:value={pendingTextInput}
                placeholder="Type bug note then press Enter..."
                onkeydown={(e) => {
                    if (e.key === "Enter") {
                        e.preventDefault();
                        commitPendingText();
                    } else if (e.key === "Escape") {
                        pendingTextPos = null;
                    }
                }}
                class="flex-1 bg-slate-950 border border-slate-700 rounded px-2.5 py-1 text-xs text-slate-100 focus:outline-none focus:border-sky-500"
            />
            <button
                onclick={commitPendingText}
                class="px-3 py-1 rounded bg-emerald-600 hover:bg-emerald-500 text-white font-medium cursor-pointer"
            >
                Place Text
            </button>
            <button
                onclick={() => (pendingTextPos = null)}
                class="px-2 py-1 rounded bg-slate-800 text-slate-300 cursor-pointer"
            >
                Cancel
            </button>
        </div>
    {/if}

    <!-- Canvas Viewport with Zoom at Bottom Left & Guide at Bottom Right -->
    <div
        onwheel={handleWheel}
        class="w-full flex-1 min-h-[220px] overflow-hidden rounded-lg border border-slate-700 bg-slate-950 relative select-none"
    >
        <div
            style="transform: translate({panX}px, {panY}px) scale({zoom}); transform-origin: center center;"
            class="absolute inset-0 p-2 flex items-center justify-center transition-transform duration-75"
        >
            <canvas
                bind:this={canvasEl}
                onpointerdown={handlePointerDown}
                onpointermove={handlePointerMove}
                onpointerup={handlePointerUp}
                onpointercancel={handlePointerUp}
                class="max-w-full max-h-full w-auto h-auto object-contain touch-none {activeTool ===
                    'select' || ctrlPressed
                    ? isPanning || draggingShape
                        ? 'cursor-grabbing'
                        : 'cursor-grab'
                    : 'cursor-crosshair'}"
            ></canvas>
        </div>

        <!-- Zoom Controls at Bottom Left -->
        <div
            class="absolute bottom-2 left-2 flex items-center gap-1 px-1.5 py-1 rounded-md bg-slate-900/90 border border-slate-800 text-xs shadow-lg"
        >
            <button
                onclick={() =>
                    (zoom = Math.max(0.5, Number((zoom - 0.15).toFixed(2))))}
                title="Zoom Out"
                class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 cursor-pointer"
            >
                -
            </button>
            <button
                onclick={() => {
                    zoom = 1;
                    panX = 0;
                    panY = 0;
                }}
                title="Fit image inside viewport"
                class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px] cursor-pointer"
            >
                Fit
            </button>
            <button
                onclick={setActual100Zoom}
                title="Zoom to 1:1 native pixel resolution"
                class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 font-mono text-[11px] cursor-pointer"
            >
                {Math.round(zoom * 100)}%
            </button>
            <button
                onclick={() =>
                    (zoom = Math.min(4, Number((zoom + 0.15).toFixed(2))))}
                title="Zoom In"
                class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 cursor-pointer"
            >
                +
            </button>
        </div>

        <!-- Shortcut Guide at Bottom Right -->
        <div
            class="absolute bottom-2 right-2 max-w-[58%] truncate px-2.5 py-1 rounded-md bg-slate-900/85 border border-slate-800 text-[10px] text-slate-400 pointer-events-none"
        >
            Wheel: Pan • Ctrl+Wheel: Zoom • V / Ctrl+Drag
        </div>
    </div>
</div>
