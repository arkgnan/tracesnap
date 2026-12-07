export namespace adb {
	
	export class BrowserTab {
	    id: string;
	    title: string;
	    url: string;
	    browser: string;
	    engine: string;
	    isBeta: boolean;
	    webSocketUrl: string;
	    socketName: string;
	
	    static createFrom(source: any = {}) {
	        return new BrowserTab(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.url = source["url"];
	        this.browser = source["browser"];
	        this.engine = source["engine"];
	        this.isBeta = source["isBeta"];
	        this.webSocketUrl = source["webSocketUrl"];
	        this.socketName = source["socketName"];
	    }
	}
	export class MobileDevice {
	    serial: string;
	    state: string;
	    model: string;
	    androidVersion: string;
	    tabs: BrowserTab[];
	
	    static createFrom(source: any = {}) {
	        return new MobileDevice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serial = source["serial"];
	        this.state = source["state"];
	        this.model = source["model"];
	        this.androidVersion = source["androidVersion"];
	        this.tabs = this.convertValues(source["tabs"], BrowserTab);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PairingSession {
	    serviceName: string;
	    passcode: string;
	    qrBase64: string;
	
	    static createFrom(source: any = {}) {
	        return new PairingSession(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serviceName = source["serviceName"];
	        this.passcode = source["passcode"];
	        this.qrBase64 = source["qrBase64"];
	    }
	}
	export class TunnelInfo {
	    id: string;
	    serial: string;
	    targetUrl: string;
	    mobileUrl: string;
	    localPort: number;
	    tunnelType: string;
	
	    static createFrom(source: any = {}) {
	        return new TunnelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.serial = source["serial"];
	        this.targetUrl = source["targetUrl"];
	        this.mobileUrl = source["mobileUrl"];
	        this.localPort = source["localPort"];
	        this.tunnelType = source["tunnelType"];
	    }
	}

}

export namespace community {
	
	export class RoadmapItem {
	    id: string;
	    versionGroup: string;
	    title: string;
	    desc: string;
	    status: string;
	    baseVotes: number;
	    githubIssueNumber: number;
	    githubUrl: string;
	    fromGithub: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RoadmapItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.versionGroup = source["versionGroup"];
	        this.title = source["title"];
	        this.desc = source["desc"];
	        this.status = source["status"];
	        this.baseVotes = source["baseVotes"];
	        this.githubIssueNumber = source["githubIssueNumber"];
	        this.githubUrl = source["githubUrl"];
	        this.fromGithub = source["fromGithub"];
	    }
	}

}

export namespace config {
	
	export class CustomBrowserEntry {
	    id: string;
	    name: string;
	    path: string;
	    engine: string;
	
	    static createFrom(source: any = {}) {
	        return new CustomBrowserEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.engine = source["engine"];
	    }
	}
	export class AppConfig {
	    customBrowsers: CustomBrowserEntry[];
	    defaultSaveDir: string;
	    defaultRecordingDir: string;
	    defaultScreenshotDir: string;
	    defaultLogDir: string;
	    defaultPreset: string;
	    showcaseAlwaysOnTop: boolean;
	    lastSeenVersion: string;
	    votedFeatureIds: string[];
	    managedMobileProxies?: Record<string, number>;
	
	    static createFrom(source: any = {}) {
	        return new AppConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.customBrowsers = this.convertValues(source["customBrowsers"], CustomBrowserEntry);
	        this.defaultSaveDir = source["defaultSaveDir"];
	        this.defaultRecordingDir = source["defaultRecordingDir"];
	        this.defaultScreenshotDir = source["defaultScreenshotDir"];
	        this.defaultLogDir = source["defaultLogDir"];
	        this.defaultPreset = source["defaultPreset"];
	        this.showcaseAlwaysOnTop = source["showcaseAlwaysOnTop"];
	        this.lastSeenVersion = source["lastSeenVersion"];
	        this.votedFeatureIds = source["votedFeatureIds"];
	        this.managedMobileProxies = source["managedMobileProxies"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class StoreInfo {
	    configPath: string;
	    dataDir: string;
	    isPortable: boolean;
	    appVersion: string;
	    showWhatsNew: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StoreInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.configPath = source["configPath"];
	        this.dataDir = source["dataDir"];
	        this.isPortable = source["isPortable"];
	        this.appVersion = source["appVersion"];
	        this.showWhatsNew = source["showWhatsNew"];
	    }
	}

}

export namespace desktop {
	
	export class BrowserInfo {
	    id: string;
	    name: string;
	    engine: string;
	    path: string;
	    isBeta: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BrowserInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.engine = source["engine"];
	        this.path = source["path"];
	        this.isBeta = source["isBeta"];
	    }
	}

}

export namespace media {
	
	export class BugReportBundle {
	    title: string;
	    steps: string;
	    sessionLabel: string;
	    sessionUrl: string;
	    deviceOs: string;
	    browserInfo: string;
	    viewport: string;
	    networkProfile: string;
	    includeMetadata: boolean;
	    includeNetwork: boolean;
	    includeConsole: boolean;
	    includeDOMDiff: boolean;
	    screenshotBase64: string;
	    recordingPath: string;
	    networkTraceJson: string;
	    consoleLogsJson: string;
	    domPatchText: string;
	    replaySummary: string;
	    appVersion: string;
	
	    static createFrom(source: any = {}) {
	        return new BugReportBundle(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.steps = source["steps"];
	        this.sessionLabel = source["sessionLabel"];
	        this.sessionUrl = source["sessionUrl"];
	        this.deviceOs = source["deviceOs"];
	        this.browserInfo = source["browserInfo"];
	        this.viewport = source["viewport"];
	        this.networkProfile = source["networkProfile"];
	        this.includeMetadata = source["includeMetadata"];
	        this.includeNetwork = source["includeNetwork"];
	        this.includeConsole = source["includeConsole"];
	        this.includeDOMDiff = source["includeDOMDiff"];
	        this.screenshotBase64 = source["screenshotBase64"];
	        this.recordingPath = source["recordingPath"];
	        this.networkTraceJson = source["networkTraceJson"];
	        this.consoleLogsJson = source["consoleLogsJson"];
	        this.domPatchText = source["domPatchText"];
	        this.replaySummary = source["replaySummary"];
	        this.appVersion = source["appVersion"];
	    }
	}
	export class TextOverlay {
	    id: string;
	    start: number;
	    end: number;
	    x: number;
	    y: number;
	    pngBase64: string;
	
	    static createFrom(source: any = {}) {
	        return new TextOverlay(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.start = source["start"];
	        this.end = source["end"];
	        this.x = source["x"];
	        this.y = source["y"];
	        this.pngBase64 = source["pngBase64"];
	    }
	}
	export class EditSegment {
	    id: string;
	    srcStart: number;
	    srcEnd: number;
	    speed: number;
	
	    static createFrom(source: any = {}) {
	        return new EditSegment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.srcStart = source["srcStart"];
	        this.srcEnd = source["srcEnd"];
	        this.speed = source["speed"];
	    }
	}
	export class EditDecisionList {
	    segments: EditSegment[];
	    overlays: TextOverlay[];
	
	    static createFrom(source: any = {}) {
	        return new EditDecisionList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.segments = this.convertValues(source["segments"], EditSegment);
	        this.overlays = this.convertValues(source["overlays"], TextOverlay);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class EncoderInfo {
	    codec: string;
	    label: string;
	    isHardware: boolean;
	    vaapiDevice?: string;
	
	    static createFrom(source: any = {}) {
	        return new EncoderInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.codec = source["codec"];
	        this.label = source["label"];
	        this.isHardware = source["isHardware"];
	        this.vaapiDevice = source["vaapiDevice"];
	    }
	}
	export class RecordingStatus {
	    active: boolean;
	    mode: string;
	    preset: string;
	    encoderLabel: string;
	    outputPath: string;
	    startedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new RecordingStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.active = source["active"];
	        this.mode = source["mode"];
	        this.preset = source["preset"];
	        this.encoderLabel = source["encoderLabel"];
	        this.outputPath = source["outputPath"];
	        this.startedAt = source["startedAt"];
	    }
	}
	export class ShowcaseOptions {
	    serial: string;
	    deviceModel: string;
	    alwaysOnTop: boolean;
	    maxSize: number;
	    bitRate: string;
	    stayAwake: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ShowcaseOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serial = source["serial"];
	        this.deviceModel = source["deviceModel"];
	        this.alwaysOnTop = source["alwaysOnTop"];
	        this.maxSize = source["maxSize"];
	        this.bitRate = source["bitRate"];
	        this.stayAwake = source["stayAwake"];
	    }
	}
	
	export class VideoProbe {
	    durationSec: number;
	    width: number;
	    height: number;
	    fps: number;
	    bitrateKbps: number;
	    keyframes: number[];
	
	    static createFrom(source: any = {}) {
	        return new VideoProbe(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.durationSec = source["durationSec"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.fps = source["fps"];
	        this.bitrateKbps = source["bitrateKbps"];
	        this.keyframes = source["keyframes"];
	    }
	}
	export class VideoPreviewInfo {
	    durationSec: number;
	    streamURL: string;
	    videoURL: string;
	    preferMJPEG: boolean;
	    probe: VideoProbe;
	
	    static createFrom(source: any = {}) {
	        return new VideoPreviewInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.durationSec = source["durationSec"];
	        this.streamURL = source["streamURL"];
	        this.videoURL = source["videoURL"];
	        this.preferMJPEG = source["preferMJPEG"];
	        this.probe = this.convertValues(source["probe"], VideoProbe);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace protocol {
	
	export class DOMElementState {
	    tagName: string;
	    innerText: string;
	    outerHtml: string;
	    attributes: Record<string, string>;
	    initialInnerText: string;
	    initialOuterHtml: string;
	    initialAttributes: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new DOMElementState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tagName = source["tagName"];
	        this.innerText = source["innerText"];
	        this.outerHtml = source["outerHtml"];
	        this.attributes = source["attributes"];
	        this.initialInnerText = source["initialInnerText"];
	        this.initialOuterHtml = source["initialOuterHtml"];
	        this.initialAttributes = source["initialAttributes"];
	    }
	}
	export class DOMPatch {
	    hasChanges: boolean;
	    targetTag: string;
	    diffText: string;
	
	    static createFrom(source: any = {}) {
	        return new DOMPatch(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hasChanges = source["hasChanges"];
	        this.targetTag = source["targetTag"];
	        this.diffText = source["diffText"];
	    }
	}
	export class ReplayRequest {
	    method: string;
	    url: string;
	    queryParams: Record<string, string>;
	    headers: Record<string, string>;
	    body: string;
	    mode: string;
	    includeCredentials?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ReplayRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.method = source["method"];
	        this.url = source["url"];
	        this.queryParams = source["queryParams"];
	        this.headers = source["headers"];
	        this.body = source["body"];
	        this.mode = source["mode"];
	        this.includeCredentials = source["includeCredentials"];
	    }
	}
	export class ReplayResponse {
	    status: number;
	    statusText: string;
	    durationMs: number;
	    headers: Record<string, string>;
	    body: string;
	    modeUsed: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new ReplayResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.statusText = source["statusText"];
	        this.durationMs = source["durationMs"];
	        this.headers = source["headers"];
	        this.body = source["body"];
	        this.modeUsed = source["modeUsed"];
	        this.error = source["error"];
	    }
	}
	export class TargetInfo {
	    id: string;
	    title: string;
	    url: string;
	    browser: string;
	    engine: string;
	    isBeta: boolean;
	    webSocketUrl: string;
	    tcpAddr: string;
	
	    static createFrom(source: any = {}) {
	        return new TargetInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.url = source["url"];
	        this.browser = source["browser"];
	        this.engine = source["engine"];
	        this.isBeta = source["isBeta"];
	        this.webSocketUrl = source["webSocketUrl"];
	        this.tcpAddr = source["tcpAddr"];
	    }
	}
	export class ViewportMetrics {
	    width: number;
	    height: number;
	    devicePixelRatio: number;
	    userAgent: string;
	    origin: string;
	
	    static createFrom(source: any = {}) {
	        return new ViewportMetrics(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.width = source["width"];
	        this.height = source["height"];
	        this.devicePixelRatio = source["devicePixelRatio"];
	        this.userAgent = source["userAgent"];
	        this.origin = source["origin"];
	    }
	}

}

export namespace sysbin {
	
	export class BinaryStatus {
	    name: string;
	    path: string;
	    available: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BinaryStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.available = source["available"];
	    }
	}
	export class EnvironmentStatus {
	    os: string;
	    arch: string;
	    adb: BinaryStatus;
	    scrcpy: BinaryStatus;
	    ffmpeg: BinaryStatus;
	
	    static createFrom(source: any = {}) {
	        return new EnvironmentStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.os = source["os"];
	        this.arch = source["arch"];
	        this.adb = this.convertValues(source["adb"], BinaryStatus);
	        this.scrcpy = this.convertValues(source["scrcpy"], BinaryStatus);
	        this.ffmpeg = this.convertValues(source["ffmpeg"], BinaryStatus);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

