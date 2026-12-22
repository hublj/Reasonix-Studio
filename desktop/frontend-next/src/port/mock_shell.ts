import type { CompactionSettings, ContextBreakdown, ImageGenEndpoint, ImageGenPreset, ImageGenSettings, ImageGenTarget, ImageGenTestResult, ShellOption, ShellSettings } from "./port";
import { MockExtensions } from "./mock_ext";

// The interpreter half of the fixture. It stands on a Windows host because that
// is the only interesting shape: three shells installed, two of them PowerShell,
// and which one gets picked decides whether the agent may write '&&' at all.
// Chained onto MockExtensions for the reason given there — MockPort satisfies
// AgentPort in one declaration, and each face keeps its own file.
const GIT_BASH: ShellOption = {
  name: "git-bash",
  path: "C:\\Program Files\\Git\\bin\\bash.exe",
  supportsAndAnd: true,
  prefer: "bash",
};

const PWSH: ShellOption = {
  name: "pwsh",
  path: "C:\\Program Files\\PowerShell\\7\\pwsh.exe",
  version: "7+",
  supportsAndAnd: true,
  prefer: "pwsh",
};

const POWERSHELL: ShellOption = {
  name: "powershell",
  path: "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe",
  version: "5.1",
  supportsAndAnd: false,
  prefer: "powershell",
};

export class MockShell extends MockExtensions {
  private ctx: ContextBreakdown = CONTEXT;
  async context(): Promise<ContextBreakdown> {
    return { ...this.ctx };
  }

  // The gauge and the settings sheet read the same pair here, because the
  // kernel has only one: a fixture answering 128k to one and 1M to the other
  // draws a session no kernel can produce.
  private recentKeep = 0;
  private recentKeepTokens = 0;
  async compaction(): Promise<CompactionSettings> {
    return {
      ratio: RATIO,
      context_window: this.ctx.window,
      trigger: this.ctx.compact_at,
      recent_keep: this.recentKeep,
      recent_keep_tokens: this.recentKeepTokens,
      path: "~/.reasonix/config.toml",
    };
  }
  async saveRecentKeep(keep: number): Promise<CompactionSettings> {
    this.recentKeep = keep;
    return this.compaction();
  }
  async saveRecentKeepTokens(tokens: number): Promise<CompactionSettings> {
    this.recentKeepTokens = tokens;
    return this.compaction();
  }

  private imagePresets: ImageGenPreset[] = [
    { id: "sensenova", label: "日日新 SenseNova", protocol: "openai-images", baseUrl: "https://token.sensenova.cn/v1", models: ["sensenova-u1.6-lite", "sensenova-u1.5-lite"] },
    { id: "ark", label: "火山方舟 Seedream", protocol: "openai-images", baseUrl: "https://ark.cn-beijing.volces.com/api/v3", models: ["doubao-seedream-4-0-250828"] },
    { id: "custom-openai", label: "", protocol: "openai-images", baseUrl: "", models: [] },
    { id: "custom-gemini", label: "", protocol: "gemini", baseUrl: "", models: [] },
  ];
  private imageEndpoints: ImageGenEndpoint[] = this.imagePresets
    .filter((p) => p.label)
    .map((p) => ({ id: p.id, label: p.label, protocol: p.protocol, baseUrl: p.baseUrl, models: [...p.models], keyConfigured: false }));
  private imageTarget: ImageGenTarget = { endpointId: "", model: "" };
  private imageKeys = new Set<string>();

  private imageView(): ImageGenSettings {
    return {
      endpoints: this.imageEndpoints.map((e) => ({ ...e, models: [...e.models], keyConfigured: this.imageKeys.has(e.id) })),
      image: { ...this.imageTarget },
      presets: this.imagePresets.map((p) => ({ ...p, models: [...p.models] })),
    };
  }
  async imageGen(): Promise<ImageGenSettings> {
    return this.imageView();
  }
  async saveImageGen(settings: { endpoints: ImageGenEndpoint[]; image: ImageGenTarget }): Promise<ImageGenSettings> {
    this.imageEndpoints = settings.endpoints.map((e) => ({ ...e, models: [...e.models], keyConfigured: this.imageKeys.has(e.id) }));
    const valid = this.imageEndpoints.some((e) => e.id === settings.image.endpointId && e.models.includes(settings.image.model));
    this.imageTarget = valid ? { ...settings.image } : { endpointId: "", model: "" };
    return this.imageView();
  }
  async setImageGenKey(id: string, apiKey: string): Promise<ImageGenSettings> {
    if (apiKey.trim()) this.imageKeys.add(id);
    else this.imageKeys.delete(id);
    return this.imageView();
  }
  async fetchImageGenModels(id: string): Promise<string[]> {
    const endpoint = this.imageEndpoints.find((e) => e.id === id);
    if (!endpoint) throw new Error("unknown image endpoint");
    if (!this.imageKeys.has(id)) throw new Error("no API key stored for " + endpoint.label);
    if (endpoint.protocol === "gemini") return ["gemini-2.5-flash-image", "gemini-3-pro-image-preview"];
    return [...endpoint.models, endpoint.models[0] ? endpoint.models[0].replace(/4-0.*$/, "4-5") : "image-model"].filter(Boolean);
  }
  async testImageGen(id: string, model?: string): Promise<ImageGenTestResult> {
    const endpoint = this.imageEndpoints.find((e) => e.id === id);
    if (!endpoint) throw new Error("unknown image endpoint");
    if (!this.imageKeys.has(id)) throw new Error("no API key stored for " + endpoint.label);
    const chosen = model || (this.imageTarget.endpointId === id ? this.imageTarget.model : "") || endpoint.models[0] || "";
    return { endpoint: endpoint.label, model: chosen, protocol: endpoint.protocol, bytes: 1024, elapsedMs: 12 };
  }

  // The kernel rebuilds on this and answers with the fresh gauge; here the
  // window is simply the one that was declared, which is what the panel needs
  // to be developed against a source that reports none.
  async setContextWindow(window: number): Promise<ContextBreakdown> {
    this.ctx = { ...this.ctx, window, ...bounds(window) };
    return { ...this.ctx };
  }

  private sh: ShellSettings = {
    prefer: "auto",
    effective: GIT_BASH,
    auto: GIT_BASH,
    options: [GIT_BASH, PWSH, POWERSHELL],
    platform: "windows",
  };

  async shell(): Promise<ShellSettings> {
    return { ...this.sh };
  }

  // A path nobody has is the failure the pane has to render, so it is refused
  // here the way the kernel refuses it rather than quietly accepted.
  async saveShell(prefer: string, path: string, args: string[] = []): Promise<ShellSettings> {
    if (args.length > 0) {
      if (!/wsl\.exe$/i.test(path)) throw new Error(`这个 shell 用不了：${path} ${args.join(" ")}: did not run a command`);
      const argv = [path, ...args];
      this.sh = { ...this.sh, prefer, path, args, argv, effective: { ...GIT_BASH, name: "bash", path } };
      return { ...this.sh };
    }
    const found = (this.sh.options ?? []).find((o) => (path ? o.path === path : o.prefer === prefer));
    if (path && !found) throw new Error(`这个 shell 用不了：${path}: no such executable`);
    this.sh = { ...this.sh, prefer, path, args: undefined, argv: undefined, effective: prefer === "auto" ? this.sh.auto : (found ?? this.sh.auto) };
    return { ...this.sh };
  }
}

// 够把分段条和悬停面板画出来的一份构成：工具定义比对话本身还大，正是这个面板
// 要让人看见的那种情况。
const RATIO = 0.9;

function bounds(window: number) {
  const capacity = Math.round(window * RATIO);
  return { compact_at: capacity, capacity_at: capacity, boundary: "capacity" };
}

const CONTEXT: ContextBreakdown = {
  used: 24800, window: 128000, ...bounds(128000),
  system: 5200, tools: 7400, user: 1800, reply: 3100, output: 7300,
  largest: [
    { class: "output", tool: "read_file", tokens: 3900 },
    { class: "output", tool: "grep", tokens: 2100, active: true },
    { class: "output", tool: "bash", tokens: 800 },
    { class: "user", tokens: 900, active: true },
    { class: "user", tokens: 600 },
    { class: "reply", tokens: 1400 },
  ],
};
