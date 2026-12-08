<script lang="ts">
  import { onMount } from "svelte";
  import {
    RestartADBServer,
    GetSystemStatus,
    EnsureSystemBinaries,
    GetMobileDevices,
    GetDesktopBrowsers,
    ScanLocalDevPorts,
    ForwardLocalPort,
    ForwardLocalDomain,
    GetActiveTunnels,
    StopTunnel,
    PushLocalCACert,
    ClearDeviceProxy,
    StartWirelessPairing,
    StopWirelessPairing,
    StartShowcaseMode,
    StopShowcaseMode,
    ConnectMobileTab,
    LaunchDesktopSession,
    DisconnectSession,
    SetNetworkCondition,
    SetDesktopViewport,
    ClearSiteData,
    CaptureScreenshot,
    SaveScreenshot,
    CopyScreenshotToClipboard,
    ReplayFailedRequest,
    StartDOMPicker,
    CancelDOMPicker,
    SelectDOMElementBySelector,
    UpdateDOMAttribute,
    RemoveDOMAttribute,
    UpdateDOMText,
    UpdateDOMHTML,
    ResetDOMElement,
    GetDOMDiff,
    GetActiveEncoder,
    StartScreenRecording,
    StopScreenRecording,
    SaveRecordingFile,
    GetVideoPreview,
    GetAppConfig,
    GetConfigStoreInfo,
    SaveAppConfig,
    EnablePortableMode,
    DisablePortableMode,
    MarkWhatsNewSeen,
    ToggleRoadmapVote,
    ChooseDirectoryDialog,
    ChooseExecutableDialog,
    ExportTelemetryLogs,
    CopyBugReportToClipboard,
    SaveBugReportBundle,
  } from "../wailsjs/go/main/App";
  import { EventsOn } from "../wailsjs/runtime/runtime";
  import { config } from "../wailsjs/go/models";
  import type { adb, desktop, media, protocol, sysbin } from "../wailsjs/go/models";
  import {
    parseUserAgentSummary,
    type ConsoleEntry,
    type DownloadProgress,
    type NetworkError,
    type SessionCaptureItem,
    type ViewportMetrics,
  } from "./lib/types";
  import DropdownSelect from "./lib/components/DropdownSelect.svelte";
  import ScreenshotAnnotator from "./lib/annotator/ScreenshotAnnotator.svelte";
  import ExportSidebar from "./lib/annotator/ExportSidebar.svelte";
  import VideoEditor from "./lib/editor/VideoEditor.svelte";
  import type { EditState } from "./lib/editor/edl";
  import RequestResendModal from "./lib/components/RequestResendModal.svelte";
  import TopControlBar from "./lib/components/TopControlBar.svelte";
  import MetadataStrip from "./lib/components/MetadataStrip.svelte";
  import TelemetryWorkspace from "./lib/components/TelemetryWorkspace.svelte";
  import BottomStatusBar from "./lib/components/BottomStatusBar.svelte";
  import SettingsModal from "./lib/components/SettingsModal.svelte";
  import CommunityDrawers from "./lib/components/CommunityDrawers.svelte";

  // System, Configuration & Devices
  let sysStatus = $state<sysbin.EnvironmentStatus | null>(null);
  let appConfig = $state<config.AppConfig>(
    new config.AppConfig({
      customBrowsers: [],
      defaultSaveDir: "",
      defaultRecordingDir: "",
      defaultScreenshotDir: "",
      defaultLogDir: "",
      defaultPreset: "standard_1080p30",
      showcaseAlwaysOnTop: true,
      lastSeenVersion: "",
      votedFeatureIds: [],
    }),
  );
  let storeInfo = $state<config.StoreInfo | null>(null);
  let devices = $state<adb.MobileDevice[]>([]);
  let browsers = $state<desktop.BrowserInfo[]>([]);
  let activeTunnels = $state<adb.TunnelInfo[]>([]);
  let detectedPorts = $state<number[]>([]);
  let loadingDevices = $state(false);

  // Desktop Viewport Presets (Spec 3, 4.1)
  let desktopViewportPreset = $state<string>("native");

  const desktopViewportPresets = [
    {
      value: "native",
      label: "Responsive (Window)",
      w: 0,
      h: 0,
      dpr: 1,
      mobile: false,
    },
    {
      value: "mobile_390",
      label: "Mobile 390×844 (DPR 3)",
      w: 390,
      h: 844,
      dpr: 3,
      mobile: true,
    },
    {
      value: "mobile_360",
      label: "Android 360×800 (DPR 2.75)",
      w: 360,
      h: 800,
      dpr: 2.75,
      mobile: true,
    },
    {
      value: "tablet_768",
      label: "Tablet 768×1024 (DPR 2)",
      w: 768,
      h: 1024,
      dpr: 2,
      mobile: true,
    },
    {
      value: "laptop_1366",
      label: "Laptop 1366×768",
      w: 1366,
      h: 768,
      dpr: 1,
      mobile: false,
    },
    {
      value: "desktop_1440",
      label: "Desktop 1440×900",
      w: 1440,
      h: 900,
      dpr: 1,
      mobile: false,
    },
  ] as const;

  // Phase 5 Modals & Drawers
  let showSettings = $state(false);
  let showRoadmap = $state(false);
  let showWhatsNew = $state(false);
  let hasUnreadWhatsNew = $state(false);

  // Active Inspection Session
  let connectedLabel = $state<string>("");
  let connectedURL = $state<string>("");
  let connectedTabId = $state<string>("");
  let connectedSessionKind = $state<"mobile" | "desktop" | "">("");
  let connectedMobileSerial = $state<string>("");
  let connectingId = $state<string>("");
  let metadata = $state<ViewportMetrics | null>(null);
  let networkProfile = $state<string>("online");

  // Tombol Rec Mobile hanya muncul saat sesi mobile sudah dibuka melalui:
  // 1) Forward Port, 2) Bridge Domain, atau 3) Connect ke Mobile Tab
  let activeMobileRecordSerial = $derived.by(() => {
    const onlineDevs = devices.filter((d) => d.state === "device");
    if (onlineDevs.length === 0) return "";

    if (connectedSessionKind === "mobile" && connectedMobileSerial) {
      const exact = onlineDevs.find((d) => d.serial === connectedMobileSerial);
      return exact ? exact.serial : onlineDevs[0].serial;
    }

    if (activeTunnels.length > 0) {
      for (const tun of activeTunnels) {
        const matched = onlineDevs.find((d) => d.serial === tun.serial);
        if (matched) return matched.serial;
      }
      return onlineDevs[0].serial;
    }

    return "";
  });

  // Showcase Mode (scrcpy) per serial
  let showcaseActive = $state<Record<string, boolean>>({});
  let showcaseAlwaysOnTop = $state<boolean>(true);

  // Local Port & Domain Forwarder
  let domainInput = $state<string>("https://customer-portal.test");
  let customPortInput = $state<string>("8000");
  let mobileOpenTarget = $state<"chrome" | "firefox" | "default" | "none">(
    "chrome",
  );
  let forwardingBusy = $state<boolean>(false);

  // Desktop Browser Launcher
  let desktopStartURL = $state<string>("http://localhost:8000");
  let launchingBrowserId = $state<string>("");

  // Wireless ADB QR Pairing Modal
  let pairingSession = $state<adb.PairingSession | null>(null);
  let pairingStatus = $state<string>("");

  // Real-Time Telemetry (Buffer up to 5000 for Virtualized Scrolling, raw unproxied arrays)
  let networkErrors = $state.raw<NetworkError[]>([]);
  let consoleLogs = $state.raw<ConsoleEntry[]>([]);
  let telemetrySeq = 0;
  let pendingConsole: ConsoleEntry[] = [];
  let pendingNetErr: NetworkError[] = [];
  let telemetryRafId: number | null = null;

  function scheduleTelemetryFlush() {
    if (telemetryRafId !== null) return;
    telemetryRafId = requestAnimationFrame(() => {
      telemetryRafId = null;
      if (pendingConsole.length > 0) {
        const batch = pendingConsole.reverse();
        pendingConsole = [];
        consoleLogs = [...batch, ...consoleLogs].slice(0, 5000);
      }
      if (pendingNetErr.length > 0) {
        const batch = pendingNetErr.reverse();
        pendingNetErr = [];
        networkErrors = [...batch, ...networkErrors].slice(0, 5000);
      }
    });
  }

  // Screenshot, Session Captures & Bug Report Export State (capped to preserve 45-75 MB RAM target)
  const MAX_SESSION_CAPTURES = 15;
  let sessionCaptures = $state.raw<SessionCaptureItem[]>([]);
  let activeCaptureId = $state<string>("");
  let annotatorRef = $state<{ flushPNG: () => string } | null>(null);
  let capturing = $state(false);
  let previewBase64 = $state<string | null>(null);
  let annotatedBase64 = $state<string | null>(null);
  let copySuccess = $state(false);
  let savedPath = $state<string>("");
  let exportingReport = $state(false);
  let copyReportSuccess = $state<string>("");
  let savedBundlePath = $state<string>("");
  let attachedReplaySummary = $state<string>("");

  // Notifications
  let statusMessage = $state<string>("");
  let errorMessage = $state<string>("");
  let caGuideMessage = $state<string>("");
  let resettingProxySerial = $state<string>("");
  let resetProxyDoneSerial = $state<string>("");
  let pushingCASerial = $state<string>("");

  // Edit & Resend Failed Request
  let selectedNetErr = $state<NetworkError | null>(null);
  let requestModalMode = $state<"detail" | "edit">("detail");
  let replayResult = $state<protocol.ReplayResponse | null>(null);
  let replaying = $state(false);

  // Live DOM & Attribute Inspector (Point-and-Click Picker)
  let isPickingElement = $state<boolean>(false);
  let pickedElement = $state<protocol.DOMElementState | null>(null);
  let editInnerText = $state<string>("");
  let editOuterHTML = $state<string>("");
  let newAttrName = $state<string>("");
  let newAttrValue = $state<string>("");
  let domDiff = $state<protocol.DOMPatch | null>(null);

  let restartingADB = $state<boolean>(false);
  let bootstrappingBins = $state<boolean>(false);
  let bootstrapMessage = $state<string>("");
  let bootstrapError = $state<string>("");

  // Screen Recording (Smooth 15 FPS HTTP MJPEG Stream Preview)
  function detectDefaultRecordingPreset():
    | "standard_1080p30"
    | "compact_720p30" {
    if (typeof window === "undefined" || !window.screen) {
      return "standard_1080p30";
    }
    const dpr = window.devicePixelRatio || 1;
    const physW = Math.round(window.screen.width * dpr);
    const physH = Math.round(window.screen.height * dpr);
    const longSide = Math.max(physW, physH);
    const shortSide = Math.min(physW, physH);
    return longSide >= 1920 && shortSide >= 1080
      ? "standard_1080p30"
      : "compact_720p30";
  }

  const defaultRecordingPreset = detectDefaultRecordingPreset();
  const recordingPresets =
    defaultRecordingPreset === "compact_720p30"
      ? ([
          { value: "compact_720p30", label: "Compact 720p 30fps (Default)" },
          { value: "compact_720p60", label: "Compact Smooth 720p 60fps" },
          { value: "standard_1080p30", label: "Standard HD 1080p 30fps" },
          { value: "fullhd_1080p60", label: "Full HD Smooth 1080p 60fps" },
        ] as const)
      : ([
          {
            value: "standard_1080p30",
            label: "Standard HD 1080p 30fps (Default)",
          },
          { value: "compact_720p30", label: "Compact 720p 30fps" },
          { value: "compact_720p60", label: "Compact Smooth 720p 60fps" },
          { value: "fullhd_1080p60", label: "Full HD Smooth 1080p 60fps" },
        ] as const);

  let previewVideoPath = $state<string | null>(null);
  let previewInfo = $state.raw<media.VideoPreviewInfo | null>(null);
  let videoDurationSec = $state<number>(0);
  let videoSavedPath = $state<string>("");
  let renderingVideo = $state<boolean>(false);
  let videoEditorRef = $state<{ ensureRendered: () => Promise<string> } | null>(null);
  // Edit per rekaman dipertahankan selama app berjalan (buka-tutup modal tidak menghapus edit).
  const recordingEditStates = new Map<string, EditState>();

  let recordingPreset = $state<string>(defaultRecordingPreset);
  let activeEncoderLabel = $state<string>("");
  let isRecording = $state<boolean>(false);
  let isStopping = $state<boolean>(false);
  let recordingSeconds = $state<number>(0);
  let recordingTimer: ReturnType<typeof setInterval> | null = null;

  const openTargetOptions = [
    { value: "chrome", label: "Chrome" },
    { value: "firefox", label: "Firefox" },
    { value: "default", label: "Default Browser" },
    { value: "none", label: "Do Not Open" },
  ] as const;

  async function handleStartRecord(mode: "desktop" | "mobile", serial = "") {
    errorMessage = "";
    try {
      const st = await StartScreenRecording(mode, recordingPreset, serial);
      isRecording = true;
      activeEncoderLabel = st.encoderLabel;
      recordingSeconds = 0;
      if (recordingTimer) clearInterval(recordingTimer);
      recordingTimer = setInterval(() => {
        recordingSeconds += 1;
      }, 1000);
    } catch (err: any) {
      errorMessage = `Failed to start recording: ${err}`;
    }
  }

  function closeVideoPreview() {
    previewInfo = null;
    previewVideoPath = null;
    videoSavedPath = "";
  }

  async function handleStopRecord() {
    if (isStopping) return;
    isStopping = true;
    if (recordingTimer) {
      clearInterval(recordingTimer);
      recordingTimer = null;
    }
    try {
      const out = await StopScreenRecording();
      isRecording = false;
      if (out) {
        videoSavedPath = "";
        copyReportSuccess = "";
        savedBundlePath = "";
        previewVideoPath = out;
        const prev = await GetVideoPreview(out);
        videoDurationSec = prev.durationSec || 1;
        previewInfo = prev;
        const presetLabel =
          recordingPresets.find((p) => p.value === recordingPreset)?.label ||
          recordingPreset;
        const capItem: SessionCaptureItem = {
          id: `vid-${Date.now()}`,
          kind: "video",
          timestamp: Date.now(),
          label: connectedLabel || activeEncoderLabel || "Screen Recording",
          url: connectedURL,
          videoPath: out,
          durationSec: videoDurationSec,
          presetLabel,
        };
        sessionCaptures = [capItem, ...sessionCaptures].slice(
        0,
        MAX_SESSION_CAPTURES,
      );
      }
    } catch (err: any) {
      isRecording = false;
      errorMessage = `Failed to stop recording: ${err}`;
    } finally {
      isStopping = false;
    }
  }

  /** Render edit (bila ada) lalu kembalikan path MP4 final; "" bila dibatalkan/gagal. */
  async function resolveRecordingForExport(): Promise<string> {
    if (!previewVideoPath) return "";
    if (!videoEditorRef) return previewVideoPath;
    renderingVideo = true;
    try {
      return await videoEditorRef.ensureRendered();
    } catch (err: any) {
      if (!String(err).includes("render cancelled")) {
        errorMessage = `Failed to export edited video: ${err}`;
      }
      return "";
    } finally {
      renderingVideo = false;
    }
  }

  async function handleSaveRecording() {
    if (!previewVideoPath) return;
    errorMessage = "";
    const path = await resolveRecordingForExport();
    if (!path) return;
    try {
      const saved = await SaveRecordingFile(path);
      if (saved) {
        videoSavedPath = saved;
      }
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  async function handleRestartADB() {
    restartingADB = true;
    errorMessage = "";
    statusMessage = "";
    try {
      const devs = await RestartADBServer();
      devices = devs ?? [];
      activeTunnels = await GetActiveTunnels();
      statusMessage =
        "ADB server restarted successfully. Check your phone screen if a USB Debugging permission dialog appears.";
    } catch (err: any) {
      errorMessage = `Failed to restart ADB: ${err}`;
    } finally {
      restartingADB = false;
    }
  }

  async function runBinaryBootstrap() {
    if (bootstrappingBins) return;
    bootstrappingBins = true;
    bootstrapError = "";
    bootstrapMessage =
      "Downloading missing runtime tools (adb / scrcpy / ffmpeg)...";
    try {
      const updatedEnv = await EnsureSystemBinaries();
      sysStatus = updatedEnv;
      const [devs, enc] = await Promise.all([
        GetMobileDevices().catch(() => []),
        GetActiveEncoder().catch(() => null),
      ]);
      devices = devs ?? [];
      if (enc?.label) {
        activeEncoderLabel = enc.label;
      }
      bootstrapMessage = "";
      statusMessage = "Runtime tools (ADB, scrcpy, FFmpeg) are ready.";
    } catch (err: any) {
      bootstrapMessage = "";
      bootstrapError = `Auto-download incomplete: ${err}`;
    } finally {
      bootstrappingBins = false;
    }
  }

  async function refreshAll(isInitial = false) {
    loadingDevices = true;
    errorMessage = "";
    try {
      const [sys, devs, brs, ports, tunnels, enc, cfg, info] =
        await Promise.all([
          GetSystemStatus(),
          GetMobileDevices().catch(() => []),
          GetDesktopBrowsers(),
          ScanLocalDevPorts().catch(() => []),
          GetActiveTunnels().catch(() => []),
          GetActiveEncoder().catch(() => null),
          GetAppConfig(),
          GetConfigStoreInfo(),
        ]);
      sysStatus = sys;
      devices = devs ?? [];
      browsers = brs ?? [];
      detectedPorts = ports ?? [];
      activeTunnels = tunnels ?? [];
      appConfig = cfg;
      storeInfo = info;

      if (isInitial) {
        recordingPreset = cfg.defaultPreset || "standard_1080p30";
        showcaseAlwaysOnTop = cfg.showcaseAlwaysOnTop ?? true;
        if (info?.showWhatsNew) {
          hasUnreadWhatsNew = true;
          showWhatsNew = true;
        }
        if (
          !sys?.adb?.available ||
          !sys?.scrcpy?.available ||
          !sys?.ffmpeg?.available
        ) {
          void runBinaryBootstrap();
        }
      }

      if (enc && enc.label) {
        activeEncoderLabel = enc.label;
      } else if (!activeEncoderLabel) {
        activeEncoderLabel = "Software (libx264 veryfast)";
      }
    } catch (err: any) {
      errorMessage = String(err);
    } finally {
      loadingDevices = false;
    }
  }

  function resetTelemetry() {
    pendingConsole = [];
    pendingNetErr = [];
    networkErrors = [];
    consoleLogs = [];
    metadata = null;
    networkProfile = "online";
    isPickingElement = false;
    pickedElement = null;
    editInnerText = "";
    editOuterHTML = "";
    newAttrName = "";
    newAttrValue = "";
    domDiff = null;
  }

  async function handleConnectMobileTab(serial: string, tab: adb.BrowserTab) {
    if (connectingId) return;
    connectingId = tab.id;
    errorMessage = "";
    statusMessage = "";
    // Bersihkan status tab sebelumnya segera saat berpindah tab agar tidak tertinggal Active ganda
    connectedTabId = "";
    connectedSessionKind = "";
    connectedMobileSerial = "";
    connectedLabel = "";
    connectedURL = "";
    resetTelemetry();
    try {
      await ConnectMobileTab(serial, tab);
      connectedTabId = tab.id;
      connectedSessionKind = "mobile";
      connectedMobileSerial = serial;
      connectedLabel = `${tab.title || "Untitled"} (${tab.browser})`;
      connectedURL = tab.url;
      statusMessage = `Connected to mobile tab: ${tab.title || tab.url}`;
    } catch (err: any) {
      errorMessage = `Failed to connect to tab: ${err}`;
    } finally {
      connectingId = "";
    }
  }

  async function handleLaunchDesktop(br: desktop.BrowserInfo) {
    if (launchingBrowserId) return;
    launchingBrowserId = br.id;
    errorMessage = "";
    statusMessage = "";
    connectedTabId = "";
    connectedSessionKind = "";
    connectedMobileSerial = "";
    connectedLabel = "";
    connectedURL = "";
    resetTelemetry();
    try {
      const target = await LaunchDesktopSession(br, desktopStartURL);
      connectedTabId = target.id;
      connectedSessionKind = "desktop";
      connectedMobileSerial = "";
      connectedLabel = `${br.name} (Isolated)`;
      connectedURL = target.url;
      statusMessage = `${br.name} launched in an isolated profile.`;
      if (desktopViewportPreset !== "native") {
        void handleViewportPresetChange(desktopViewportPreset);
      }
    } catch (err: any) {
      errorMessage = `Failed to launch ${br.name}: ${err}`;
    } finally {
      launchingBrowserId = "";
    }
  }

  async function handleDisconnect() {
    try {
      await DisconnectSession();
    } finally {
      connectedTabId = "";
      connectedSessionKind = "";
      connectedMobileSerial = "";
      connectedLabel = "";
      connectedURL = "";
      resetTelemetry();
      statusMessage = "Inspection session disconnected.";
    }
  }

  async function toggleShowcase(dev: adb.MobileDevice) {
    const isRunning = !!showcaseActive[dev.serial];
    errorMessage = "";
    try {
      if (isRunning) {
        await StopShowcaseMode(dev.serial);
        showcaseActive = { ...showcaseActive, [dev.serial]: false };
      } else {
        await StartShowcaseMode({
          serial: dev.serial,
          deviceModel: dev.model,
          alwaysOnTop: showcaseAlwaysOnTop,
          maxSize: 1024,
          bitRate: "8M",
          stayAwake: true,
        });
        showcaseActive = { ...showcaseActive, [dev.serial]: true };
      }
    } catch (err: any) {
      errorMessage = `Showcase Mode error: ${err}`;
    }
  }

  function collectTabIds(devs: adb.MobileDevice[]): Set<string> {
    const ids = new Set<string>();
    for (const d of devs) {
      for (const t of d.tabs ?? []) {
        if (t.id) ids.add(t.id);
      }
    }
    return ids;
  }

  function matchesTunnelPort(rawUrl: string, port: number): boolean {
    if (!rawUrl || port <= 0) return false;
    try {
      const u = new URL(rawUrl);
      const effectivePort = u.port
        ? Number(u.port)
        : u.protocol === "https:"
          ? 443
          : 80;
      return (
        (u.hostname === "localhost" || u.hostname === "127.0.0.1") &&
        effectivePort === port
      );
    } catch {
      const prefix = `http://localhost:${port}`;
      return (
        rawUrl === prefix ||
        rawUrl.startsWith(prefix + "/") ||
        rawUrl.startsWith(prefix + "?") ||
        rawUrl.startsWith(prefix + "#")
      );
    }
  }

  function matchesTunnelTarget(rawUrl: string, info: adb.TunnelInfo): boolean {
    if (!rawUrl) return false;
    if (info.tunnelType === "domain") {
      try {
        const tabU = new URL(rawUrl);
        const targetU = new URL(info.targetUrl);
        return (
          tabU.hostname.toLowerCase() === targetU.hostname.toLowerCase()
        );
      } catch {
        return rawUrl
          .toLowerCase()
          .includes(info.targetUrl.replace(/^https?:\/\//i, "").toLowerCase());
      }
    }
    return matchesTunnelPort(rawUrl, info.localPort);
  }

  async function autoConnectTunnelTab(
    info: adb.TunnelInfo,
    openTarget: "chrome" | "firefox" | "default" | "none",
    prevTabIds: Set<string>,
  ) {
    if (openTarget === "none") return;

    // Lepas sesi Active lama segera karena browser di HP sudah berpindah ke tab tunnel baru
    if (connectedTabId) {
      void DisconnectSession().catch(() => {});
      connectedTabId = "";
      connectedSessionKind = "";
      connectedMobileSerial = "";
      connectedLabel = "";
      connectedURL = "";
      resetTelemetry();
    }

    const delays = [650, 750, 900];
    for (const waitMs of delays) {
      await new Promise((resolve) => setTimeout(resolve, waitMs));
      const devs = (await GetMobileDevices().catch(() => [])) ?? [];
      devices = devs;

      const targetDev =
        devs.find((d) => d.serial === info.serial) ??
        devs.find((d) => d.state === "device");
      if (!targetDev?.tabs?.length) continue;

      let matchedTab: adb.BrowserTab | undefined;
      if (openTarget === "firefox") {
        matchedTab = targetDev.tabs.find((t) => t.engine === "gecko");
      } else {
        matchedTab =
          targetDev.tabs.find(
            (t) => !prevTabIds.has(t.id) && matchesTunnelTarget(t.url, info),
          ) ??
          targetDev.tabs.find((t) => matchesTunnelTarget(t.url, info));
      }

      if (matchedTab) {
        await handleConnectMobileTab(targetDev.serial, matchedTab);
        const connectedId = matchedTab.id;
        // Perbarui judul tab setelah halaman selesai memuat <title>
        setTimeout(async () => {
          const refreshed = (await GetMobileDevices().catch(() => [])) ?? [];
          devices = refreshed;
          if (connectedTabId === connectedId) {
            for (const d of refreshed) {
              const updated = d.tabs?.find((t) => t.id === connectedId);
              if (updated) {
                connectedLabel = `${updated.title || "Untitled"} (${updated.browser})`;
                connectedURL = updated.url;
                break;
              }
            }
          }
        }, 900);
        return;
      }
    }
  }

  async function handleForwardPort(serial: string, port: number) {
    if (!port || port <= 0) return;
    forwardingBusy = true;
    errorMessage = "";
    const prevTabIds = collectTabIds(devices);
    const targetOpt = mobileOpenTarget;
    try {
      const info = await ForwardLocalPort(serial, port, targetOpt);
      activeTunnels = await GetActiveTunnels();
      statusMessage = `Port localhost:${port} forwarded -> ${info.mobileUrl}`;
      if (targetOpt !== "none") {
        void autoConnectTunnelTab(info, targetOpt, prevTabIds);
      }
    } catch (err: any) {
      errorMessage = String(err);
    } finally {
      forwardingBusy = false;
    }
  }

  async function handleForwardDomain(serial: string) {
    if (!domainInput.trim()) return;
    forwardingBusy = true;
    errorMessage = "";
    const prevTabIds = collectTabIds(devices);
    const targetOpt = mobileOpenTarget;
    try {
      const info = await ForwardLocalDomain(
        serial,
        domainInput.trim(),
        targetOpt,
      );
      activeTunnels = await GetActiveTunnels();
      const isHttps = info.targetUrl.toLowerCase().startsWith("https://");
      statusMessage = isHttps
        ? `Domain Bridge active: ${info.targetUrl} (proxy :${info.localPort}) — if HTTPS shows cert warning, click "Trust HTTPS CA".`
        : `Domain Bridge active: ${info.targetUrl} (proxy :${info.localPort})`;
      if (targetOpt !== "none") {
        void autoConnectTunnelTab(info, targetOpt, prevTabIds);
      }
    } catch (err: any) {
      errorMessage = String(err);
    } finally {
      forwardingBusy = false;
    }
  }

  async function handleStopTunnel(id: string) {
    try {
      await StopTunnel(id);
      activeTunnels = await GetActiveTunnels();
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  async function handlePushCACert(serial: string) {
    const activeHttps = activeTunnels.find(
      (t) =>
        t.serial === serial &&
        t.tunnelType === "domain" &&
        t.targetUrl.toLowerCase().startsWith("https://"),
    );
    const targetUrl = (domainInput.trim() || activeHttps?.targetUrl || "").trim();
    if (!targetUrl) {
      errorMessage = "Enter an https:// local domain first to locate its CA.";
      return;
    }
    forwardingBusy = true;
    pushingCASerial = serial;
    errorMessage = "";
    caGuideMessage = "";
    try {
      const pushed = await PushLocalCACert(serial, targetUrl);
      statusMessage = `CA pushed to ${pushed}`;
      caGuideMessage = pushed;
    } catch (err: any) {
      errorMessage = String(err);
    } finally {
      pushingCASerial = "";
      forwardingBusy = false;
    }
  }

  async function handleClearDeviceProxy(serial: string) {
    forwardingBusy = true;
    resettingProxySerial = serial;
    resetProxyDoneSerial = "";
    errorMessage = "";
    try {
      await ClearDeviceProxy(serial);
      activeTunnels = await GetActiveTunnels();
      statusMessage = "Phone global proxy cleared.";
      resetProxyDoneSerial = serial;
      setTimeout(() => {
        if (resetProxyDoneSerial === serial) {
          resetProxyDoneSerial = "";
        }
      }, 2200);
    } catch (err: any) {
      errorMessage = String(err);
    } finally {
      resettingProxySerial = "";
      forwardingBusy = false;
    }
  }

  async function handleOpenWirelessQR() {
    errorMessage = "";
    pairingStatus =
      "Waiting for QR scan from Developer Options > Wireless debugging...";
    try {
      pairingSession = await StartWirelessPairing();
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  async function handleCloseWirelessQR() {
    await StopWirelessPairing();
    pairingSession = null;
    pairingStatus = "";
  }

  async function handleNetworkChange(profile: string) {
    networkProfile = profile;
    try {
      await SetNetworkCondition(profile);
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  async function handleViewportPresetChange(presetVal: string) {
    desktopViewportPreset = presetVal;
    if (connectedSessionKind !== "desktop") return;
    const found =
      desktopViewportPresets.find((p) => p.value === presetVal) ??
      desktopViewportPresets[0];
    errorMessage = "";
    try {
      metadata = await SetDesktopViewport(
        found.w,
        found.h,
        found.dpr,
        found.mobile,
      );
    } catch (err: any) {
      errorMessage = `Viewport override error: ${err}`;
    }
  }

  async function handleClearSiteData() {
    errorMessage = "";
    try {
      await ClearSiteData();
      statusMessage =
        "Cookies, LocalStorage, and Cache for the active site cleared successfully.";
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  async function handleTakeScreenshot() {
    if (!connectedLabel || capturing) return;
    capturing = true;
    errorMessage = "";
    copySuccess = false;
    savedPath = "";
    copyReportSuccess = "";
    savedBundlePath = "";
    try {
      const raw = await CaptureScreenshot();
      previewBase64 = raw;
      annotatedBase64 = raw;
      const capId = `snap-${Date.now()}`;
      activeCaptureId = capId;
      const capItem: SessionCaptureItem = {
        id: capId,
        kind: "screenshot",
        timestamp: Date.now(),
        label: connectedLabel,
        url: connectedURL,
        imageBase64: raw,
      };
      sessionCaptures = [capItem, ...sessionCaptures].slice(
        0,
        MAX_SESSION_CAPTURES,
      );
    } catch (err: any) {
      errorMessage = `Failed to capture screenshot: ${err}`;
    } finally {
      capturing = false;
    }
  }

  async function handleOpenSessionCapture(cap: SessionCaptureItem) {
    errorMessage = "";
    copyReportSuccess = "";
    savedBundlePath = "";
    if (cap.kind === "screenshot" && cap.imageBase64) {
      activeCaptureId = cap.id;
      copySuccess = false;
      savedPath = "";
      previewBase64 = cap.imageBase64;
      annotatedBase64 = cap.imageBase64;
      return;
    }
    if (cap.kind === "video" && cap.videoPath) {
      try {
        videoSavedPath = "";
        previewVideoPath = cap.videoPath;
        const prev = await GetVideoPreview(cap.videoPath);
        videoDurationSec = prev.durationSec || cap.durationSec || 1;
        previewInfo = prev;
      } catch (err: any) {
        errorMessage = `Failed to open recording preview: ${err}`;
      }
    }
  }

  let defaultBugTitle = $derived.by(() => {
    if (networkErrors.length > 0) {
      const top = networkErrors[0];
      return `${top.status || "ERR"} ${top.statusText || top.method} on ${connectedLabel || top.url}`;
    }
    return connectedLabel
      ? `Issue on ${connectedLabel}`
      : "UI / Functional Bug";
  });

  let consoleErrWarnCount = $derived(
    consoleLogs.filter((c) => c.level === "error" || c.level === "warning")
      .length,
  );

  function buildBugReportPayload(opts: {
    title: string;
    steps: string;
    includeMetadata: boolean;
    includeNetwork: boolean;
    includeConsole: boolean;
    includeDOMDiff: boolean;
    screenshotB64?: string;
    recPath?: string;
  }) {
    const ua = parseUserAgentSummary(metadata?.userAgent);
    const activeDev = devices.find((d) => d.serial === connectedMobileSerial);
    const deviceOs =
      activeDev && connectedSessionKind === "mobile"
        ? `${activeDev.model || activeDev.serial}${activeDev.androidVersion ? ` (Android ${activeDev.androidVersion})` : ""}`
        : ua.osSummary || `${sysStatus?.os ?? ""} (${sysStatus?.arch ?? ""})`;

    return {
      title: opts.title,
      steps: opts.steps,
      sessionLabel: connectedLabel,
      sessionUrl: connectedURL,
      deviceOs,
      browserInfo: ua.browserVersion || connectedLabel,
      viewport: metadata
        ? `${metadata.width}×${metadata.height}px (DPR ${metadata.devicePixelRatio})`
        : "",
      networkProfile,
      includeMetadata: opts.includeMetadata,
      includeNetwork: opts.includeNetwork,
      includeConsole: opts.includeConsole,
      includeDOMDiff: opts.includeDOMDiff,
      screenshotBase64: opts.screenshotB64 || "",
      recordingPath: opts.recPath || "",
      networkTraceJson: opts.includeNetwork
        ? JSON.stringify(networkErrors.slice(0, 100))
        : "",
      consoleLogsJson: opts.includeConsole
        ? JSON.stringify(consoleLogs.slice(0, 200))
        : "",
      domPatchText:
        opts.includeDOMDiff && domDiff?.hasChanges ? domDiff.diffText : "",
      replaySummary: attachedReplaySummary,
      appVersion: storeInfo?.appVersion ?? "0.1.6",
    };
  }

  async function handleCopyBugReport(
    opts: {
      title: string;
      steps: string;
      includeMetadata: boolean;
      includeNetwork: boolean;
      includeConsole: boolean;
      includeDOMDiff: boolean;
      includeImage: boolean;
    },
    screenshotB64 = "",
    recPath = "",
  ) {
    exportingReport = true;
    errorMessage = "";
    copyReportSuccess = "";
    try {
      const bundle = buildBugReportPayload({
        ...opts,
        screenshotB64,
        recPath,
      });
      await CopyBugReportToClipboard(bundle, opts.includeImage);
      copyReportSuccess = opts.includeImage
        ? "Copied Image + Markdown to Clipboard!"
        : "Copied Markdown Report to Clipboard!";
      setTimeout(() => (copyReportSuccess = ""), 3000);
    } catch (err: any) {
      errorMessage = `Failed to copy bug report: ${err}`;
    } finally {
      exportingReport = false;
    }
  }

  async function handleSaveBugZip(
    opts: {
      title: string;
      steps: string;
      includeMetadata: boolean;
      includeNetwork: boolean;
      includeConsole: boolean;
      includeDOMDiff: boolean;
    },
    screenshotB64 = "",
    recPath = "",
  ) {
    exportingReport = true;
    errorMessage = "";
    savedBundlePath = "";
    try {
      const bundle = buildBugReportPayload({
        ...opts,
        screenshotB64,
        recPath,
      });
      const dest = await SaveBugReportBundle(bundle);
      if (dest) {
        savedBundlePath = dest;
      }
    } catch (err: any) {
      errorMessage = `Failed to save bug report .zip: ${err}`;
    } finally {
      exportingReport = false;
    }
  }

  function getLatestAnnotatedPNG(): string {
    return annotatorRef?.flushPNG() || annotatedBase64 || previewBase64 || "";
  }

  async function handleCopyClipboard() {
    const targetImg = getLatestAnnotatedPNG();
    if (!targetImg) return;
    errorMessage = "";
    try {
      await CopyScreenshotToClipboard(targetImg);
      copySuccess = true;
      setTimeout(() => (copySuccess = false), 2500);
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  async function handleSaveFile() {
    const targetImg = getLatestAnnotatedPNG();
    if (!targetImg) return;
    errorMessage = "";
    try {
      const path = await SaveScreenshot(targetImg);
      if (path) savedPath = path;
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  function openReplayDrawer(
    err: NetworkError,
    mode: "detail" | "edit" = "detail",
  ) {
    requestModalMode = mode;
    selectedNetErr = err;
    replayResult = null;
  }

  async function handleRunReplay(req: protocol.ReplayRequest) {
    replaying = true;
    errorMessage = "";
    try {
      replayResult = await ReplayFailedRequest(req);
    } catch (err: any) {
      errorMessage = `Replay error: ${err}`;
    } finally {
      replaying = false;
    }
  }

  // Configuration & Community Handlers (Phase 5)
  async function handleSaveSettings(updated: config.AppConfig) {
    errorMessage = "";
    try {
      appConfig = await SaveAppConfig(updated);
      browsers = await GetDesktopBrowsers();
      statusMessage = "TraceSnap settings saved to config.json.";
    } catch (err: any) {
      errorMessage = `Failed to save configuration: ${err}`;
    }
  }

  async function handleEnablePortableMode() {
    errorMessage = "";
    try {
      storeInfo = await EnablePortableMode();
      appConfig = await GetAppConfig();
      statusMessage =
        "Portable Mode enabled. All data is stored in the ./data/ folder.";
    } catch (err: any) {
      errorMessage = `Failed to enable Portable Mode: ${err}`;
    }
  }

  async function handleDisablePortableMode() {
    errorMessage = "";
    try {
      storeInfo = await DisablePortableMode();
      appConfig = await GetAppConfig();
      statusMessage =
        "Portable Mode disabled. Configuration restored to the standard OS directory.";
    } catch (err: any) {
      errorMessage = `Failed to disable Portable Mode: ${err}`;
    }
  }

  async function handleCloseWhatsNew() {
    showWhatsNew = false;
    hasUnreadWhatsNew = false;
    try {
      await MarkWhatsNewSeen();
    } catch {
      // Ignore version save error
    }
  }

  async function handleToggleRoadmapVote(featureId: string) {
    try {
      const updatedVotes = await ToggleRoadmapVote(featureId);
      appConfig = config.AppConfig.createFrom({
        ...appConfig,
        votedFeatureIds: updatedVotes,
      });
    } catch (err: any) {
      errorMessage = String(err);
    }
  }

  const SENSITIVE_HEADER_KEYS = new Set([
    "authorization",
    "proxy-authorization",
    "cookie",
    "set-cookie",
    "x-api-key",
  ]);

  function redactHeaders(
    headers?: Record<string, string>,
  ): Record<string, string> | undefined {
    if (!headers) return undefined;
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(headers)) {
      out[k] = SENSITIVE_HEADER_KEYS.has(k.toLowerCase()) ? "[REDACTED]" : v;
    }
    return out;
  }

  async function handleExportLogs() {
    errorMessage = "";
    try {
      const sanitizedNetErrors = networkErrors.map((err) => ({
        ...err,
        requestHeaders: redactHeaders(err.requestHeaders),
        responseHeaders: redactHeaders(err.responseHeaders),
      }));
      const payload = JSON.stringify(
        {
          exportedAt: new Date().toISOString(),
          session: {
            label: connectedLabel,
            url: connectedURL,
            viewport: metadata,
            networkProfile,
          },
          domDiff,
          networkErrors: sanitizedNetErrors,
          consoleLogs,
        },
        null,
        2,
      );
      const saved = await ExportTelemetryLogs(payload);
      if (saved) {
        statusMessage = `Telemetry bundle exported to: ${saved}`;
      }
    } catch (err: any) {
      errorMessage = `Failed to export logs: ${err}`;
    }
  }

  function isWebTab(url: string): boolean {
    return url.startsWith("http://") || url.startsWith("https://");
  }

  onMount(() => {
    refreshAll(true);

    const offConsole = EventsOn("telemetry:console", (entry: ConsoleEntry) => {
      pendingConsole.push({
        ...entry,
        id: `${entry.id || "con"}-${++telemetrySeq}`,
      });
      scheduleTelemetryFlush();
    });

    const offNetErr = EventsOn(
      "telemetry:network_error",
      (netErr: NetworkError) => {
        pendingNetErr.push({
          ...netErr,
          id: `${netErr.id || "net"}-${++telemetrySeq}`,
        });
        scheduleTelemetryFlush();
      },
    );

    const offMeta = EventsOn("telemetry:metadata", (meta: ViewportMetrics) => {
      metadata = meta;
    });

    const offDisconnect = EventsOn(
      "telemetry:disconnected",
      (reason: string) => {
        connectedTabId = "";
        connectedSessionKind = "";
        connectedMobileSerial = "";
        connectedLabel = "";
        connectedURL = "";
        resetTelemetry();
        errorMessage = `Session disconnected: ${reason}`;
      },
    );

    const offShowcaseClosed = EventsOn("showcase:closed", (serial: string) => {
      showcaseActive = { ...showcaseActive, [serial]: false };
    });

    const offPaired = EventsOn("adb:paired", (endpoint: string) => {
      pairingSession = null;
      pairingStatus = "";
      statusMessage = `Wireless ADB connected to ${endpoint}`;
      refreshAll(false);
    });

    const offPairErr = EventsOn("adb:pairing_error", (msg: string) => {
      pairingStatus = `Pairing failed: ${msg}`;
    });

    const offDomPicked = EventsOn(
      "dom:element_picked",
      async (el: protocol.DOMElementState) => {
        isPickingElement = false;
        pickedElement = el;
        editInnerText = el.innerText;
        editOuterHTML = el.outerHtml;
        domDiff = await GetDOMDiff();
      },
    );

    const offDomPickerErr = EventsOn("dom:picker_error", (msg: string) => {
      isPickingElement = false;
      if (msg !== "cancelled") errorMessage = msg;
    });

    const offSysbinProgress = EventsOn(
      "sysbin:progress",
      (p: DownloadProgress) => {
        if (p?.message) {
          bootstrapMessage = p.message;
        }
      },
    );

    const offRecStopped = EventsOn("recording:stopped", (reason: string) => {
      if (recordingTimer) {
        clearInterval(recordingTimer);
        recordingTimer = null;
      }
      isRecording = false;
      isStopping = false;
      errorMessage = reason || "Screen recording stopped unexpectedly.";
    });

    const offDevicesChanged = EventsOn("adb:devices_changed", async () => {
      if (loadingDevices) return;
      const [devs, tunnels] = await Promise.all([
        GetMobileDevices().catch(() => []),
        GetActiveTunnels().catch(() => []),
      ]);
      devices = devs ?? [];
      activeTunnels = tunnels ?? [];
    });

    const handleGlobalShortcuts = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || !e.shiftKey) return;
      const key = e.key.toLowerCase();
      if (key === "s") {
        e.preventDefault();
        if (connectedLabel && !capturing && !previewBase64) {
          void handleTakeScreenshot();
        }
      } else if (key === "c") {
        e.preventDefault();
        if (!connectedLabel) return;
        if (isPickingElement) {
          void CancelDOMPicker()
            .catch(() => {})
            .finally(() => {
              isPickingElement = false;
            });
        } else {
          void StartDOMPicker()
            .then(() => {
              isPickingElement = true;
              statusMessage =
                "DOM Picker active — click any element on the page (Esc to cancel).";
            })
            .catch((err) => {
              errorMessage = String(err);
            });
        }
      }
    };
    window.addEventListener("keydown", handleGlobalShortcuts);

    return () => {
      window.removeEventListener("keydown", handleGlobalShortcuts);
      if (recordingTimer) clearInterval(recordingTimer);
      if (telemetryRafId !== null) cancelAnimationFrame(telemetryRafId);
      offConsole();
      offNetErr();
      offMeta();
      offDisconnect();
      offShowcaseClosed();
      offPaired();
      offPairErr();
      offDomPicked();
      offDomPickerErr();
      offSysbinProgress();
      offRecStopped();
      offDevicesChanged();
    };
  });
</script>

<main
  class="min-h-screen bg-slate-950 text-slate-100 flex flex-col select-none text-sm"
>
  <!-- ZONE A: Top Control Bar -->
  <TopControlBar
    appVersion={storeInfo?.appVersion ?? "1.0.0"}
    {isRecording}
    {isStopping}
    {recordingSeconds}
    {recordingPreset}
    {recordingPresets}
    {connectedLabel}
    canRecordDesktop={connectedSessionKind === "desktop"}
    canRecordMobile={Boolean(activeMobileRecordSerial)}
    mobileRecordSerial={activeMobileRecordSerial}
    {capturing}
    {loadingDevices}
    {hasUnreadWhatsNew}
    onPresetChange={(val) => {
      recordingPreset = val;
    }}
    onStartRecord={handleStartRecord}
    onStopRecord={handleStopRecord}
    onTakeScreenshot={handleTakeScreenshot}
    onDisconnect={handleDisconnect}
    onRefresh={() => refreshAll(false)}
    onOpenWirelessQR={handleOpenWirelessQR}
    onOpenWhatsNew={() => (showWhatsNew = true)}
  />

  <!-- ZONE B: Active Session & Metadata Strip -->
  <MetadataStrip
    {connectedLabel}
    {connectedURL}
    {metadata}
    {networkProfile}
    isDesktopSession={connectedSessionKind === "desktop"}
    viewportPreset={desktopViewportPreset}
    viewportOptions={desktopViewportPresets}
    {statusMessage}
    onNetworkChange={(val) => void handleNetworkChange(val)}
    onViewportChange={(val) => void handleViewportPresetChange(val)}
    onClearSiteData={handleClearSiteData}
  />

  {#if bootstrappingBins || bootstrapError}
    <div
      class="mx-4 mt-3 bg-sky-950/60 border border-sky-800 rounded-lg px-3.5 py-2 text-xs text-sky-200 flex items-center justify-between gap-3"
    >
      <span>{bootstrappingBins ? bootstrapMessage : bootstrapError}</span>
      <div class="flex items-center gap-2 shrink-0">
        {#if !bootstrappingBins && bootstrapError}
          <button
            onclick={() => void runBinaryBootstrap()}
            class="px-2.5 py-1 rounded bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer"
          >
            Retry Download
          </button>
          <button
            onclick={() => (bootstrapError = "")}
            class="text-sky-400 hover:text-white cursor-pointer"
          >
            ✕
          </button>
        {/if}
      </div>
    </div>
  {/if}

  {#if errorMessage}
    <div
      class="mx-4 mt-3 bg-rose-950/60 border border-rose-800 rounded-lg px-3.5 py-2 text-xs text-rose-200 flex items-center justify-between"
    >
      <span>{errorMessage}</span>
      <button
        onclick={() => (errorMessage = "")}
        class="text-rose-400 hover:text-white ml-3 cursor-pointer"
      >
        ✕
      </button>
    </div>
  {/if}

  {#if caGuideMessage}
    <div
      class="mx-4 mt-3 bg-amber-500/15 border border-amber-500/40 rounded-lg px-3.5 py-2.5 text-xs text-amber-200 flex items-start justify-between gap-3"
    >
      <div class="flex flex-col gap-1 leading-relaxed">
        <div class="font-semibold text-amber-300">
          Install HTTPS CA on Phone (One-Time Setup) — {caGuideMessage}
        </div>
        <div>
          1. Open <b>Settings</b> &rarr; <b>Security and privacy</b> &rarr; <b>More security settings</b> &rarr; <b>Install from device storage</b> (or <b>Encryption &amp; credentials &rarr; Install a certificate</b>).
        </div>
        <div>
          2. Choose <b>CA certificate</b> (NOT VPN/app or Wi-Fi certificate) &rarr; tap <b>Install anyway</b> &rarr; select the <code>.crt</code> file in <b>Download</b> (use ☰ &rarr; Internal Storage &rarr; Download if hidden in Recent).
        </div>
        <div>
          3. <b>Force Stop &amp; reopen Chrome</b> (Settings &rarr; Apps &rarr; Chrome &rarr; Force stop) so Chrome reloads the newly installed User CA.
        </div>
      </div>
      <button
        onclick={() => (caGuideMessage = "")}
        class="text-amber-300 hover:text-white ml-2 cursor-pointer shrink-0"
      >
        ✕
      </button>
    </div>
  {/if}

  <!-- Main Workspace -->
  <div class="p-4 flex-1 flex flex-col gap-4 overflow-y-auto">
    <!-- Device & Browser Grid -->
    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
      <!-- LEFT COLUMN: Mobile Devices (ADB) + Showcase + Local Tunnel -->
      <section
        class="bg-slate-900/80 border border-slate-800 rounded-xl p-4 flex flex-col gap-3"
      >
          <div class="flex items-center justify-between">
            <h2
              class="text-xs font-semibold tracking-wider uppercase text-slate-400"
            >
              Mobile Devices (ADB)
            </h2>
            <label
              class="flex items-center gap-1.5 text-[11px] text-slate-400 cursor-pointer"
            >
              <input
                type="checkbox"
                bind:checked={showcaseAlwaysOnTop}
                class="accent-sky-500"
              />
              <span>Showcase Always-on-Top</span>
            </label>
          </div>

          {#if devices.length === 0}
            <div
              class="text-xs text-slate-400 p-4 border border-dashed border-slate-800 rounded-lg flex flex-col gap-2.5"
            >
              <div class="font-semibold text-slate-200">
                No Android devices detected yet
              </div>
              <ol class="list-decimal list-inside space-y-1 text-slate-400">
                <li>
                  Open <span class="text-slate-200">
                    Settings &gt; About Phone
                  </span>
                  then tap <span class="text-slate-200">Build Number</span> 7x.
                </li>
                <li>
                  Go to <span class="text-slate-200">Developer Options</span>
                  and enable <span class="text-slate-200">USB Debugging</span>
                  (or use the
                  <span class="text-sky-400">Wireless QR</span> button above).
                </li>
                <li>
                  Connect the USB cable then tap <span class="text-slate-200">
                    Allow
                  </span> on the permission popup on your phone screen.
                </li>
              </ol>
              <div
                class="flex items-center justify-between pt-2 border-t border-slate-800/80 text-[11px] text-slate-500"
              >
                <span>
                  No phone? Desktop Browsers on the right still work.
                </span>
                <button
                  onclick={handleRestartADB}
                  disabled={restartingADB}
                  class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer shrink-0"
                >
                  {restartingADB ? "Restarting..." : "Restart ADB Server"}
                </button>
              </div>
            </div>
          {:else}
            {#each devices as dev (dev.serial)}
              <div
                class="bg-slate-950/80 border border-slate-800 rounded-lg p-3 flex flex-col gap-3"
              >
                <!-- Device Header + Showcase Toggle -->
                <div
                  class="flex items-center justify-between gap-2 pb-2 border-b border-slate-800/80"
                >
                  <div>
                    <div class="font-semibold text-sm text-slate-100">
                      {dev.model || dev.serial}
                      <span
                        class="font-normal text-xs ml-1 {dev.state === 'device'
                          ? 'text-emerald-400'
                          : 'text-amber-400'}"
                      >
                        ({dev.state})
                      </span>
                    </div>
                    <div class="text-[11px] text-slate-500">
                      {dev.androidVersion
                        ? `Android ${dev.androidVersion} • `
                        : ""}{dev.serial}
                    </div>
                  </div>

                  {#if dev.state === "device"}
                    <button
                      onclick={() => toggleShowcase(dev)}
                      class="px-3 py-1.5 rounded-lg text-xs font-medium border transition cursor-pointer {showcaseActive[
                        dev.serial
                      ]
                        ? 'bg-amber-500/20 text-amber-300 border-amber-500/50 hover:bg-amber-500/30'
                        : 'bg-slate-900 hover:bg-slate-800 text-sky-300 border-slate-700'}"
                    >
                      {showcaseActive[dev.serial]
                        ? "Stop Mirror"
                        : "Phone Mirroring"}
                    </button>
                  {/if}
                </div>

                <!-- Warning Banner If Status is Unauthorized / Offline -->
                {#if dev.state === "unauthorized"}
                  <div
                    class="bg-amber-950/40 border border-amber-700/60 rounded-lg p-3 flex flex-col gap-2 text-xs"
                  >
                    <div class="font-semibold text-amber-300">
                      USB Debugging Permission Not Granted (Unauthorized)
                    </div>
                    <p class="text-amber-200/80 leading-relaxed">
                      Unlock your phone screen and tap <strong> Allow </strong>
                      on the <em>Allow USB debugging</em> dialog. If the dialog does
                      not appear on your phone, click the button below to restart
                      the ADB daemon.
                    </p>
                    <div class="flex items-center gap-2 pt-1">
                      <button
                        onclick={handleRestartADB}
                        disabled={restartingADB}
                        class="px-3 py-1.5 rounded-lg bg-amber-500 hover:bg-amber-400 disabled:opacity-50 text-slate-950 font-semibold transition cursor-pointer"
                      >
                        {restartingADB
                          ? "Restarting ADB..."
                          : "Restart ADB & Re-request Popup"}
                      </button>
                      <button
                        onclick={() => refreshAll(false)}
                        disabled={loadingDevices}
                        class="px-3 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 text-slate-200 border border-slate-700 transition cursor-pointer"
                      >
                        Recheck Status
                      </button>
                    </div>
                  </div>
                {:else if dev.state !== "device"}
                  <div
                    class="bg-slate-900/90 border border-slate-800 rounded-lg p-2.5 flex items-center justify-between gap-2 text-xs text-slate-400"
                  >
                    <span>
                      Device status: <strong class="text-slate-200">
                        {dev.state}
                      </strong>. Try reconnecting the USB cable or restarting
                      ADB.
                    </span>
                    <button
                      onclick={handleRestartADB}
                      disabled={restartingADB}
                      class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer shrink-0"
                    >
                      Restart ADB
                    </button>
                  </div>
                {/if}

                <!-- Local Port & .test Domain Forwarder -->
                {#if dev.state === "device"}
                  <div
                    class="bg-slate-900/70 border border-slate-800/90 rounded-lg p-2.5 flex flex-col gap-2"
                  >
                    <div class="flex items-center justify-between">
                      <span
                        class="text-[11px] font-semibold uppercase tracking-wide text-slate-400"
                      >
                        Open Local Web on Phone
                      </span>
                      <div
                        class="flex items-center gap-1.5 text-[11px] text-slate-400"
                      >
                        <span>Open on phone:</span>
                        <DropdownSelect
                          value={mobileOpenTarget}
                          options={openTargetOptions}
                          onchange={(val: string) => {
                            mobileOpenTarget = val as
                              | "chrome"
                              | "firefox"
                              | "default"
                              | "none";
                          }}
                          ariaLabel="Select mobile browser target"
                        />
                      </div>
                    </div>

                    <!-- Detected Dev Ports -->
                    <div class="flex flex-wrap items-center gap-1.5">
                      {#each detectedPorts as p (p)}
                        <button
                          onclick={() => handleForwardPort(dev.serial, p)}
                          disabled={forwardingBusy}
                          class="px-2 py-0.5 rounded text-[11px] font-mono bg-sky-500/15 hover:bg-sky-500 text-sky-300 hover:text-slate-950 border border-sky-500/30 transition cursor-pointer"
                        >
                          :{p} ↗
                        </button>
                      {/each}

                      <div class="flex items-center gap-1 ml-auto">
                        <input
                          type="number"
                          bind:value={customPortInput}
                          placeholder="8000"
                          class="w-16 bg-slate-950 border border-slate-700 rounded px-2 py-0.5 text-xs font-mono text-slate-200 focus:outline-none focus:border-sky-500"
                        />
                        <button
                          onclick={() =>
                            handleForwardPort(
                              dev.serial,
                              Number(customPortInput),
                            )}
                          disabled={forwardingBusy}
                          class="px-2 py-0.5 rounded text-[11px] bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 cursor-pointer"
                        >
                          Forward Port
                        </button>
                      </div>
                    </div>

                    <!-- Virtual Host Domain Bridge (.test / Herd / Valet / DDEV / Laragon) -->
                    <div class="flex flex-col gap-1.5">
                      <div class="flex items-center gap-1.5">
                        <input
                          type="text"
                          bind:value={domainInput}
                          placeholder="https://customer-portal.test"
                          class="flex-1 bg-slate-950 border border-slate-700 rounded px-2.5 py-1 text-xs font-mono text-slate-200 focus:outline-none focus:border-sky-500"
                        />
                        <button
                          onclick={() => handleForwardDomain(dev.serial)}
                          disabled={forwardingBusy}
                          class="px-2.5 py-1 rounded text-xs font-medium bg-indigo-500/20 hover:bg-indigo-500 text-indigo-300 hover:text-white border border-indigo-500/40 active:scale-95 disabled:opacity-50 disabled:cursor-not-allowed transition cursor-pointer shrink-0"
                        >
                          Bridge Domain
                        </button>
                      </div>
                      <div class="flex items-center justify-between gap-1.5 text-[11px]">
                        <button
                          onclick={() => handlePushCACert(dev.serial)}
                          disabled={forwardingBusy}
                          class="px-2 py-0.5 rounded bg-amber-500/15 hover:bg-amber-500/30 text-amber-300 border border-amber-500/30 active:scale-95 disabled:opacity-50 disabled:cursor-not-allowed transition cursor-pointer"
                          title="Find local HTTPS Root CA (Herd/Valet/mkcert/Laragon) and push to phone Downloads"
                        >
                          {pushingCASerial === dev.serial ? "Pushing CA..." : "Trust HTTPS CA"}
                        </button>
                        <button
                          onclick={() => handleClearDeviceProxy(dev.serial)}
                          disabled={forwardingBusy}
                          class="px-2 py-0.5 rounded border active:scale-95 disabled:opacity-50 disabled:cursor-not-allowed transition cursor-pointer {resetProxyDoneSerial === dev.serial
                            ? 'bg-emerald-500/20 text-emerald-300 border-emerald-500/40'
                            : 'bg-slate-800 hover:bg-slate-700 text-slate-300 border-slate-700'}"
                          title="Reset Android global http_proxy setting"
                        >
                          {#if resettingProxySerial === dev.serial}
                            Resetting...
                          {:else if resetProxyDoneSerial === dev.serial}
                            Proxy Cleared ✓
                          {:else}
                            Reset Phone Proxy
                          {/if}
                        </button>
                      </div>
                    </div>

                    <!-- Active Tunnels List -->
                    {#if activeTunnels.filter((t) => t.serial === dev.serial).length > 0}
                      <div
                        class="flex flex-wrap gap-1.5 pt-1 border-t border-slate-800/80"
                      >
                        {#each activeTunnels.filter((t) => t.serial === dev.serial) as tun (tun.id)}
                          <span
                            class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded bg-emerald-950/60 border border-emerald-800/70 text-[11px] text-emerald-300 font-mono"
                          >
                            {tun.tunnelType === "domain"
                              ? `${tun.targetUrl} (proxy :${tun.localPort})`
                              : `${tun.targetUrl} → :${tun.localPort}`}
                            <button
                              onclick={() => handleStopTunnel(tun.id)}
                              class="text-emerald-400 hover:text-rose-300 cursor-pointer"
                              title="Stop tunnel"
                            >
                              ✕
                            </button>
                          </span>
                        {/each}
                      </div>
                    {/if}
                  </div>
                {/if}

                <!-- Open Browser Tabs List -->
                {#if !dev.tabs || dev.tabs.length === 0}
                  <p class="text-xs text-slate-500 text-center py-2">
                    Open a tab in Chrome / Firefox on your phone then click
                    Refresh.
                  </p>
                {:else}
                  <div
                    class="flex flex-col gap-1.5 max-h-56 overflow-y-auto pr-1"
                  >
                    {#each dev.tabs as tab (tab.id)}
                      {@const isConnected = connectedTabId === tab.id}
                      {@const isConnecting = connectingId === tab.id}
                      {@const canConnect =
                        isWebTab(tab.url) || tab.engine === "gecko"}
                      <div
                        class="flex items-center justify-between gap-2 px-3 py-1.5 rounded-md border text-xs transition {isConnected
                          ? 'bg-emerald-950/35 border-emerald-700/70'
                          : 'bg-slate-900/90 border-slate-800 hover:border-slate-700'}"
                      >
                        <div class="min-w-0 flex-1">
                          <div class="truncate font-medium text-slate-200">
                            {tab.title || "Untitled Tab"}
                          </div>
                          <div class="truncate text-[11px] text-slate-500">
                            {tab.url}
                          </div>
                        </div>

                        <div class="flex items-center gap-2 shrink-0">
                          <span
                            class="text-[11px] text-sky-400 hidden sm:inline"
                          >
                            {tab.browser}
                          </span>
                          {#if isConnected}
                            <span
                              class="px-2 py-0.5 rounded bg-emerald-600/20 text-emerald-300 border border-emerald-600/40 font-medium"
                            >
                              Active
                            </span>
                          {:else}
                            <button
                              onclick={() =>
                                handleConnectMobileTab(dev.serial, tab)}
                              disabled={Boolean(connectingId) || !canConnect}
                              class="px-2.5 py-0.5 rounded font-medium transition cursor-pointer {canConnect &&
                              !connectingId
                                ? 'bg-sky-500/20 hover:bg-sky-500 text-sky-300 hover:text-slate-950 border border-sky-500/40'
                                : 'bg-slate-800/50 text-slate-600 border border-slate-800 cursor-not-allowed'}"
                            >
                              {isConnecting ? "..." : "Connect"}
                            </button>
                          {/if}
                        </div>
                      </div>
                    {/each}
                  </div>
                {/if}
              </div>
            {/each}
          {/if}
      </section>

      <!-- RIGHT COLUMN: Desktop Browsers (Isolated Launcher) -->
      <section
        class="bg-slate-900/80 border border-slate-800 rounded-xl p-4 flex flex-col gap-3"
      >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2
              class="text-xs font-semibold tracking-wider uppercase text-slate-400"
            >
              Desktop Browsers (Isolated Profile)
            </h2>

            <div class="flex items-center gap-1.5 text-[11px] text-slate-400">
              <span>Viewport:</span>
              <DropdownSelect
                value={desktopViewportPreset}
                options={desktopViewportPresets}
                onchange={(val) => void handleViewportPresetChange(val)}
                sizeClass="text-[11px]"
                minWidthClass="min-w-[140px]"
                menuWidthClass="w-48"
                buttonClass="bg-slate-950 hover:bg-slate-900 text-slate-200 border-slate-700"
                ariaLabel="Desktop viewport emulation preset"
              />
            </div>
          </div>

          <div class="flex items-center gap-2">
            <input
              type="text"
              bind:value={desktopStartURL}
              placeholder="http://localhost:8000"
              class="flex-1 bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs font-mono text-slate-200 focus:outline-none focus:border-sky-500"
            />
            <span class="text-[11px] text-slate-500 shrink-0">Target URL</span>
          </div>

          <div class="flex flex-col gap-2">
            {#each browsers as br (br.id)}
              {@const isLaunching = launchingBrowserId === br.id}
              <div
                class="flex items-center justify-between gap-3 px-3.5 py-2.5 rounded-lg bg-slate-950/80 border border-slate-800 text-xs"
              >
                <div class="min-w-0">
                  <div class="flex items-center gap-2">
                    <span class="font-semibold text-sm text-slate-200">
                      {br.name}
                    </span>
                    {#if br.isBeta}
                      <span
                        class="text-[10px] font-semibold px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300 border border-amber-500/40"
                      >
                        Beta
                      </span>
                    {/if}
                  </div>
                  <div
                    class="text-[11px] text-slate-500 font-mono truncate mt-0.5"
                  >
                    {br.path}
                  </div>
                </div>

                <button
                  onclick={() => handleLaunchDesktop(br)}
                  disabled={isLaunching}
                  class="px-3 py-1.5 rounded-lg font-medium bg-sky-500/20 hover:bg-sky-500 text-sky-300 hover:text-slate-950 border border-sky-500/40 transition cursor-pointer shrink-0"
                >
                  {isLaunching ? "Launching..." : "Launch & Inspect"}
                </button>
              </div>
            {/each}
          </div>
      </section>
    </div>

    <!-- ZONE C: Real-Time Telemetry Workspace (4 Tabs + Virtualized Scrolling) -->
    <TelemetryWorkspace
      {connectedLabel}
      {connectedURL}
      {metadata}
      {networkProfile}
      {networkErrors}
      {consoleLogs}
      {sessionCaptures}
      {isPickingElement}
      {pickedElement}
      bind:editInnerText
      bind:editOuterHTML
      bind:newAttrName
      bind:newAttrValue
      {domDiff}
      onOpenReplayDrawer={openReplayDrawer}
      onStartDOMPicker={async () => {
        errorMessage = "";
        try {
          await StartDOMPicker();
          isPickingElement = true;
        } catch (err: any) {
          errorMessage = String(err);
        }
      }}
      onCancelDOMPicker={async () => {
        try {
          await CancelDOMPicker();
        } catch (err: any) {
          errorMessage = String(err);
        } finally {
          isPickingElement = false;
        }
      }}
      onSelectDOMBySelector={async (selector) => {
        errorMessage = "";
        try {
          const res = await SelectDOMElementBySelector(selector);
          pickedElement = res;
          editInnerText = res.innerText;
          editOuterHTML = res.outerHtml;
          domDiff = await GetDOMDiff();
        } catch (err: any) {
          errorMessage = String(err);
        }
      }}
      onResetDOMElement={async () => {
        errorMessage = "";
        try {
          const res = await ResetDOMElement();
          pickedElement = res;
          editInnerText = res.innerText;
          editOuterHTML = res.outerHtml;
          domDiff = await GetDOMDiff();
        } catch (err: any) {
          errorMessage = String(err);
        }
      }}
      onUpdateDOMText={async (text) => {
        errorMessage = "";
        try {
          const res = await UpdateDOMText(text);
          pickedElement = res;
          editOuterHTML = res.outerHtml;
          domDiff = await GetDOMDiff();
        } catch (err: any) {
          errorMessage = String(err);
        }
      }}
      onUpdateDOMAttribute={async (key, val) => {
        errorMessage = "";
        try {
          const res = await UpdateDOMAttribute(key, val);
          pickedElement = res;
          editOuterHTML = res.outerHtml;
          domDiff = await GetDOMDiff();
        } catch (err: any) {
          errorMessage = String(err);
        }
      }}
      onRemoveDOMAttribute={async (key) => {
        errorMessage = "";
        try {
          const res = await RemoveDOMAttribute(key);
          pickedElement = res;
          editOuterHTML = res.outerHtml;
          domDiff = await GetDOMDiff();
        } catch (err: any) {
          errorMessage = String(err);
        }
      }}
      onUpdateDOMHTML={async (html) => {
        errorMessage = "";
        try {
          const res = await UpdateDOMHTML(html);
          pickedElement = res;
          editInnerText = res.innerText;
          domDiff = await GetDOMDiff();
        } catch (err: any) {
          errorMessage = String(err);
        }
      }}
      onClearTelemetry={() => {
        pendingConsole = [];
        pendingNetErr = [];
        networkErrors = [];
        consoleLogs = [];
      }}
      onExportLogs={handleExportLogs}
      onOpenCapture={(cap) => void handleOpenSessionCapture(cap)}
      onRemoveCapture={(id) => {
        sessionCaptures = sessionCaptures.filter((c) => c.id !== id);
      }}
    />
  </div>

  <!-- ZONE D: Slim Bottom Status Bar -->
  <BottomStatusBar
    {sysStatus}
    {activeEncoderLabel}
    {storeInfo}
    onOpenRoadmap={() => (showRoadmap = true)}
    onOpenSettings={() => (showSettings = true)}
  />
</main>

<!-- Settings Modal (Custom Browser Path, Default Save Dir, Portable Mode) -->
<SettingsModal
  open={showSettings}
  cfg={appConfig}
  {storeInfo}
  onClose={() => (showSettings = false)}
  onSave={handleSaveSettings}
  onChooseDir={ChooseDirectoryDialog}
  onChooseExe={ChooseExecutableDialog}
  onEnablePortable={handleEnablePortableMode}
  onDisablePortable={handleDisablePortableMode}
/>

<!-- Community Drawers (Roadmap Voting & What's New) -->
<CommunityDrawers
  {showRoadmap}
  {showWhatsNew}
  appVersion={storeInfo?.appVersion ?? "1.0.0"}
  votedIds={appConfig.votedFeatureIds ?? []}
  onCloseRoadmap={() => (showRoadmap = false)}
  onCloseWhatsNew={handleCloseWhatsNew}
  onToggleVote={handleToggleRoadmapVote}
/>

<!-- Failed Request Inspector & Replay Modal (Spec 4.3) -->
<RequestResendModal
  netErr={selectedNetErr}
  initialMode={requestModalMode}
  {replaying}
  {replayResult}
  onClose={() => (selectedNetErr = null)}
  onSend={handleRunReplay}
  onAttachToReport={(summary) => {
    attachedReplaySummary = summary;
    statusMessage =
      "Replay result attached — will be included in your next Bug Report export.";
  }}
/>

<!-- Wireless ADB QR Pairing Modal -->
{#if pairingSession}
  <div
    class="fixed inset-0 z-50 bg-slate-950/85 backdrop-blur-sm flex items-center justify-center p-4"
  >
    <div
      class="bg-slate-900 border border-slate-700 rounded-xl max-w-sm w-full p-5 flex flex-col items-center gap-4 shadow-2xl"
    >
      <div class="w-full flex items-center justify-between">
        <h3 class="text-sm font-semibold text-slate-100">
          Wireless ADB Pairing (Android 11+)
        </h3>
        <button
          onclick={handleCloseWirelessQR}
          class="text-slate-400 hover:text-white cursor-pointer"
        >
          ✕
        </button>
      </div>

      <div class="bg-white p-3 rounded-xl">
        <img
          src="data:image/png;base64,{pairingSession.qrBase64}"
          alt="ADB Wireless QR Code"
          class="w-52 h-52"
        />
      </div>

      <p class="text-xs text-center text-slate-300 leading-relaxed">
        Open <strong>
          Settings &gt; Developer Options &gt; Wireless debugging &gt; Pair
          device with QR code
        </strong> on your Android phone then scan the code above.
      </p>

      <div class="text-[11px] text-sky-400 text-center animate-pulse">
        {pairingStatus}
      </div>
    </div>
  </div>
{/if}

<!-- Screenshot Annotator + 280px Bug Report Export Sidebar Modal (Spec 4.5, 4.7, 5.3) -->
{#if previewBase64}
  <div
    class="fixed inset-0 z-50 bg-slate-950/85 backdrop-blur-sm flex items-center justify-center p-4"
  >
    <div
      class="bg-slate-900 border border-slate-700 rounded-xl max-w-6xl w-full h-[94vh] flex flex-col shadow-2xl overflow-hidden text-left"
    >
      <div
        class="flex items-center justify-between px-4 py-2.5 border-b border-slate-800 shrink-0"
      >
        <div class="text-left min-w-0">
          <h3 class="text-sm font-semibold text-slate-100">
            Screenshot Annotator &amp; Bug Report Builder
          </h3>
          <p class="text-xs text-slate-400 truncate max-w-2xl">
            {connectedLabel} — {connectedURL}
          </p>
        </div>
        <button
          onclick={() => {
            previewBase64 = null;
            annotatedBase64 = null;
          }}
          class="text-slate-400 hover:text-slate-200 px-2 py-1 rounded hover:bg-slate-800 text-sm cursor-pointer shrink-0"
        >
          ✕
        </button>
      </div>

      <div
        class="flex-1 flex flex-col md:flex-row overflow-y-auto md:overflow-hidden bg-slate-950/90 min-h-0"
      >
        <div
          class="flex-1 p-2.5 flex flex-col min-w-0 min-h-[340px] md:min-h-0 overflow-hidden"
        >
          <ScreenshotAnnotator
            bind:this={annotatorRef}
            imageBase64={previewBase64}
            onExport={(updated) => {
              annotatedBase64 = updated;
              if (activeCaptureId) {
                sessionCaptures = sessionCaptures.map((c) =>
                  c.id === activeCaptureId ? { ...c, imageBase64: updated } : c,
                );
              }
            }}
          />
        </div>

        <ExportSidebar
          defaultTitle={defaultBugTitle}
          networkCount={networkErrors.length}
          consoleErrorCount={consoleErrWarnCount}
          hasDOMDiff={Boolean(domDiff?.hasChanges)}
          hasReplayNote={Boolean(attachedReplaySummary)}
          hasImage={true}
          {copyReportSuccess}
          {savedBundlePath}
          busy={exportingReport}
          onCopyReport={(opts) =>
            handleCopyBugReport(opts, getLatestAnnotatedPNG())}
          onSaveZip={(opts) =>
            handleSaveBugZip(opts, getLatestAnnotatedPNG())}
        />
      </div>

      {#if savedPath}
        <div
          class="px-4 py-2 bg-emerald-950/50 border-t border-emerald-800/60 text-xs text-emerald-300 truncate shrink-0"
        >
          Saved PNG to: <span class="font-mono">{savedPath}</span>
        </div>
      {/if}

      <div
        class="flex items-center justify-between px-4 py-2.5 border-t border-slate-800 bg-slate-900 shrink-0"
      >
        <button
          onclick={handleTakeScreenshot}
          disabled={capturing}
          class="px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-300 border border-slate-700 transition cursor-pointer"
        >
          {capturing ? "Retaking..." : "Retake"}
        </button>

        <div class="flex items-center gap-2">
          <button
            onclick={handleCopyClipboard}
            class="px-3.5 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-sky-300 border border-slate-700 transition cursor-pointer"
          >
            {copySuccess ? "✓ Copied Image!" : "Copy Image Only"}
          </button>

          <button
            onclick={handleSaveFile}
            class="px-3.5 py-1.5 rounded-lg text-xs font-semibold bg-emerald-600 hover:bg-emerald-500 text-white transition cursor-pointer"
          >
            Save PNG...
          </button>
        </div>
      </div>
    </div>
  </div>
{/if}

<!-- Video Recording Editor + 280px Bug Report Export Sidebar Modal -->
{#if previewVideoPath && previewInfo}
  <div
    class="fixed inset-0 z-50 bg-slate-950/85 backdrop-blur-sm flex items-center justify-center p-4"
  >
    <div
      class="bg-slate-900 border border-slate-700 rounded-xl max-w-6xl w-full h-[94vh] flex flex-col shadow-2xl overflow-hidden text-left"
    >
      <div
        class="flex items-center justify-between px-4 py-2.5 border-b border-slate-800 shrink-0"
      >
        <div class="text-left min-w-0">
          <h3 class="text-sm font-semibold text-slate-100">
            Screen Recording Editor &amp; Bug Report Builder
          </h3>
          <p class="text-xs text-slate-400 truncate max-w-2xl">
            {activeEncoderLabel} • Duration: {videoDurationSec.toFixed(1)}s •
            Preset: {recordingPresets.find((p) => p.value === recordingPreset)
              ?.label || recordingPreset}
          </p>
        </div>
        <button
          onclick={closeVideoPreview}
          class="text-slate-400 hover:text-slate-200 px-2 py-1 rounded hover:bg-slate-800 text-sm cursor-pointer shrink-0"
        >
          ✕
        </button>
      </div>

      <div
        class="flex-1 flex flex-col md:flex-row overflow-y-auto md:overflow-hidden bg-slate-950/95 min-h-0"
      >
        <div class="flex-1 p-3 flex flex-col min-w-0 min-h-[420px] md:min-h-0 overflow-hidden">
          {#key previewVideoPath}
            <VideoEditor
              bind:this={videoEditorRef}
              srcPath={previewVideoPath}
              info={previewInfo}
              initialState={recordingEditStates.get(previewVideoPath)}
              onStateChange={(s) => {
                if (previewVideoPath) recordingEditStates.set(previewVideoPath, s);
              }}
            />
          {/key}
        </div>

        <ExportSidebar
          defaultTitle={defaultBugTitle}
          networkCount={networkErrors.length}
          consoleErrorCount={consoleErrWarnCount}
          hasDOMDiff={Boolean(domDiff?.hasChanges)}
          hasReplayNote={Boolean(attachedReplaySummary)}
          hasImage={false}
          {copyReportSuccess}
          {savedBundlePath}
          busy={exportingReport || renderingVideo}
          onCopyReport={(opts) =>
            handleCopyBugReport(opts, "", previewVideoPath || "")}
          onSaveZip={async (opts) => {
            const rec = await resolveRecordingForExport();
            if (rec) await handleSaveBugZip(opts, "", rec);
          }}
        />
      </div>

      {#if videoSavedPath}
        <div
          class="px-4 py-2 bg-emerald-950/50 border-t border-emerald-800/60 text-xs text-emerald-300 truncate shrink-0"
        >
          Video saved to: <span class="font-mono">{videoSavedPath}</span>
        </div>
      {/if}

      <div
        class="flex items-center justify-between px-4 py-3 border-t border-slate-800 bg-slate-900 shrink-0"
      >
        <button
          onclick={closeVideoPreview}
          class="px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-300 border border-slate-700 transition cursor-pointer"
        >
          Close
        </button>

        <button
          onclick={handleSaveRecording}
          disabled={renderingVideo}
          class="px-4 py-1.5 rounded-lg text-xs font-semibold bg-emerald-600 hover:bg-emerald-500 text-white transition cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
        >
          Save MP4...
        </button>
      </div>
    </div>
  </div>
{/if}
