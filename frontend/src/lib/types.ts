export interface ConsoleEntry {
  id: string;
  level: string;
  message: string;
  source: string;
  line: number;
  timestamp: number;
}

export interface NetworkError {
  id: string;
  method: string;
  url: string;
  status: number;
  statusText: string;
  resourceType?: string;
  responseSize?: number;
  durationMs: number;
  requestHeaders?: Record<string, string>;
  requestPayload: string;
  responseHeaders?: Record<string, string>;
  responseBody: string;
  timestamp: number;
}

export interface ViewportMetrics {
  width: number;
  height: number;
  devicePixelRatio: number;
  userAgent: string;
  origin: string;
}

export interface DownloadProgress {
  tool: string;
  stage: string;
  percent: number;
  message: string;
}

export interface SessionCaptureItem {
  id: string;
  kind: "screenshot" | "video";
  timestamp: number;
  label: string;
  url: string;
  imageBase64?: string;
  videoPath?: string;
  durationSec?: number;
  presetLabel?: string;
}

export function parseUserAgentSummary(ua?: string): {
  browserVersion: string;
  osSummary: string;
} {
  if (!ua) return { browserVersion: "", osSummary: "" };

  let osSummary = "";
  const androidMatch = ua.match(/Android\s+([\d.]+)(?:;\s*([^;)]+))?/i);
  if (androidMatch) {
    const model = androidMatch[2]?.replace(/\s*Build\/.*$/i, "").trim();
    osSummary = model && model !== "K"
      ? `${model} (Android ${androidMatch[1]})`
      : `Android ${androidMatch[1]}`;
  } else if (/Windows NT 10\.0/i.test(ua)) {
    osSummary = "Windows 10/11";
  } else if (/Mac OS X ([\d_]+)/i.test(ua)) {
    const m = ua.match(/Mac OS X ([\d_]+)/i);
    osSummary = `macOS ${m ? m[1].replace(/_/g, ".") : ""}`.trim();
  } else if (/Linux/i.test(ua)) {
    osSummary = "Linux";
  }

  let browserVersion = "";
  const rules: [RegExp, string][] = [
    [/EdgA?\/([\d.]+)/, "Edge"],
    [/OPR\/([\d.]+)/, "Opera"],
    [/Vivaldi\/([\d.]+)/, "Vivaldi"],
    [/SamsungBrowser\/([\d.]+)/, "Samsung Internet"],
    [/Firefox\/([\d.]+)/, "Firefox"],
    [/Chrome\/([\d.]+)/, /Mobile/i.test(ua) ? "Chrome Mobile" : "Chrome"],
  ];
  for (const [re, name] of rules) {
    const m = ua.match(re);
    if (m) {
      browserVersion = `${name} v${m[1]}`;
      break;
    }
  }

  return { browserVersion, osSummary };
}
