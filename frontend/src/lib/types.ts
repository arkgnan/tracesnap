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
