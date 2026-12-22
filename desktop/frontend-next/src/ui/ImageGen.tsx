import { useEffect, useState } from "react";
import { t } from "../i18n";
import { reason } from "../i18n/kernel";
import type { AgentPort, ImageGenEndpoint, ImageGenPreset, ImageGenSettings, ImageGenTarget } from "../port/port";

const targetValue = (target: ImageGenTarget) => (target.endpointId && target.model ? JSON.stringify([target.endpointId, target.model]) : "");

function parseTarget(value: string): ImageGenTarget {
  try {
    const parsed = JSON.parse(value) as unknown;
    if (Array.isArray(parsed) && typeof parsed[0] === "string" && typeof parsed[1] === "string") {
      return { endpointId: parsed[0], model: parsed[1] };
    }
  } catch {
    // An empty or malformed value means image generation is off.
  }
  return { endpointId: "", model: "" };
}

const protocolName = (protocol: string) =>
  protocol === "gemini" ? t("settings.image_gen_protocol_gemini") : t("settings.image_gen_protocol_openai");

const presetName = (preset: ImageGenPreset) =>
  preset.label || t(preset.protocol === "gemini" ? "settings.image_gen_custom_gemini" : "settings.image_gen_custom_openai");

function CommitInput({
  value,
  label,
  placeholder,
  onCommit,
  disabled,
}: {
  value: string;
  label: string;
  placeholder?: string;
  onCommit: (next: string) => void;
  disabled?: boolean;
}) {
  const [draft, setDraft] = useState(value);
  useEffect(() => setDraft(value), [value]);
  const commit = () => {
    if (draft.trim() === value.trim()) {
      setDraft(value);
      return;
    }
    onCommit(draft);
  };
  return (
    <input
      className="peerfield"
      data-action-change="provider.save"
      data-action-keydown="provider.save"
      aria-label={label}
      placeholder={placeholder}
      value={draft}
      spellCheck={false}
      disabled={disabled}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === "Enter") {
          e.preventDefault();
          e.currentTarget.blur();
        }
      }}
    />
  );
}

export function ImageGen({ port }: { port: AgentPort }) {
  const [view, setView] = useState<ImageGenSettings | null>(null);
  const [loadError, setLoadError] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [keyDrafts, setKeyDrafts] = useState<Record<string, string>>({});
  const [keyBusy, setKeyBusy] = useState("");
  const [testing, setTesting] = useState("");
  const [testResults, setTestResults] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [modelDrafts, setModelDrafts] = useState<Record<string, string>>({});
  const [fetchedModels, setFetchedModels] = useState<Record<string, string[]>>({});
  const [pickedModels, setPickedModels] = useState<Record<string, string>>({});
  const [fetching, setFetching] = useState("");
  const [addedId, setAddedId] = useState("");

  useEffect(() => {
    let live = true;
    port
      .imageGen()
      .then((next) => {
        if (live) setView(next);
      })
      .catch((e) => {
        if (live) setLoadError(reason(e));
      });
    return () => {
      live = false;
    };
  }, [port]);

  if (!view) return <div className="empty">{loadError || "…"}</div>;

  const save = async (patch: { endpoints?: ImageGenEndpoint[]; image?: ImageGenTarget }): Promise<ImageGenSettings | null> => {
    if (saving) return null;
    setSaving(true);
    setError("");
    try {
      const next = await port.saveImageGen({
        endpoints: patch.endpoints ?? view.endpoints,
        image: patch.image ?? view.image,
      });
      setView(next);
      return next;
    } catch (e) {
      setError(reason(e));
      return null;
    } finally {
      setSaving(false);
    }
  };

  const patchEndpoint = (id: string, patch: Partial<ImageGenEndpoint>) =>
    save({ endpoints: view.endpoints.map((e) => (e.id === id ? { ...e, ...patch } : e)) });

  const addPreset = async (preset: ImageGenPreset) => {
    let id = preset.id;
    for (let n = 2; view.endpoints.some((e) => e.id === id); n++) id = `${preset.id}-${n}`;
    const endpoint: ImageGenEndpoint = {
      id,
      label: presetName(preset),
      protocol: preset.protocol,
      baseUrl: preset.baseUrl,
      models: [...(preset.models ?? [])],
      keyConfigured: false,
    };
    // Put a freshly added provider first so it appears right under the preset row
    // instead of at the bottom of a long list, where it looks like nothing happened.
    const next = await save({ endpoints: [endpoint, ...view.endpoints] });
    if (!next) return;
    setAddedId(id);
    const reveal = () => {
      const el = document.querySelector(`[data-endpoint="${id}"]`);
      el?.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
      const input = el?.querySelector?.("input, select") as HTMLElement | null;
      input?.focus?.();
    };
    if (typeof window.requestAnimationFrame === "function") window.requestAnimationFrame(reveal);
    else reveal();
  };

  const removeEndpoint = (endpoint: ImageGenEndpoint) => {
    const endpoints = view.endpoints.filter((e) => e.id !== endpoint.id);
    const image = view.image.endpointId === endpoint.id ? { endpointId: "", model: "" } : view.image;
    void save({ endpoints, image });
  };

  const saveKey = async (endpoint: ImageGenEndpoint, key: string) => {
    setKeyBusy(endpoint.id);
    setError("");
    try {
      const next = await port.setImageGenKey(endpoint.id, key);
      setView(next);
      setKeyDrafts((drafts) => ({ ...drafts, [endpoint.id]: "" }));
    } catch (e) {
      setError(reason(e));
    } finally {
      setKeyBusy("");
    }
  };

  const addModel = (endpoint: ImageGenEndpoint, raw: string) => {
    const model = raw.trim();
    if (!model) return;
    setModelDrafts((drafts) => ({ ...drafts, [endpoint.id]: "" }));
    if (endpoint.models.includes(model)) return;
    void patchEndpoint(endpoint.id, { models: [...endpoint.models, model] });
  };

  const removeModel = (endpoint: ImageGenEndpoint, model: string) => {
    void patchEndpoint(endpoint.id, { models: endpoint.models.filter((m) => m !== model) });
  };

  const fetchModels = async (endpoint: ImageGenEndpoint) => {
    setError("");
    const draftKey = (keyDrafts[endpoint.id] ?? "").trim();
    if (!endpoint.baseUrl.trim()) {
      setError(t("settings.image_gen_fetch_need_url"));
      return;
    }
    if (!endpoint.keyConfigured && !draftKey) {
      setError(t("settings.image_gen_fetch_need_key"));
      return;
    }
    setFetching(endpoint.id);
    try {
      if (draftKey) {
        const next = await port.setImageGenKey(endpoint.id, draftKey);
        setView(next);
        setKeyDrafts((drafts) => ({ ...drafts, [endpoint.id]: "" }));
      }
      const models = await port.fetchImageGenModels(endpoint.id);
      setFetchedModels((prev) => ({ ...prev, [endpoint.id]: models }));
      const fresh = models.filter((m) => !endpoint.models.includes(m));
      setPickedModels((prev) => ({ ...prev, [endpoint.id]: fresh[0] ?? "" }));
    } catch (e) {
      setError(reason(e));
    } finally {
      setFetching("");
    }
  };

  const testEndpoint = async (endpoint: ImageGenEndpoint) => {
    setTesting(endpoint.id);
    setTestResults((prev) => {
      const next = { ...prev };
      delete next[endpoint.id];
      return next;
    });
    try {
      const model = view.image.endpointId === endpoint.id ? view.image.model : undefined;
      const result = await port.testImageGen(endpoint.id, model);
      setTestResults((prev) => ({
        ...prev,
        [endpoint.id]: {
          ok: true,
          text: t("settings.image_gen_test_ok", { model: result.model, bytes: String(result.bytes), ms: String(result.elapsedMs) }),
        },
      }));
    } catch (e) {
      setTestResults((prev) => ({ ...prev, [endpoint.id]: { ok: false, text: reason(e) } }));
    } finally {
      setTesting("");
    }
  };

  const routed = view.endpoints.filter((e) => e.models.length > 0);
  const busy = saving || keyBusy !== "" || testing !== "" || fetching !== "";

  return (
    <>
      {error && (
        <div className="why" role="alert">
          {error}
        </div>
      )}
      <div className="srow">
        <div className="srow-meta">
          <span className="srow-name">{t("settings.image_gen_model")}</span>
          <span className="srow-desc">{t("settings.image_gen_model_desc")}</span>
        </div>
        <div className="srow-ctl">
          <select
            className="peerfield"
            data-action-change="provider.save"
            aria-label={t("settings.image_gen_model")}
            value={targetValue(view.image)}
            disabled={saving}
            onChange={(e) => void save({ image: parseTarget(e.target.value) })}
          >
            <option value="">{t("settings.image_gen_off")}</option>
            {routed.map((endpoint) => (
              <optgroup key={endpoint.id} label={endpoint.label}>
                {endpoint.models.map((model) => (
                  <option key={model} value={JSON.stringify([endpoint.id, model])}>
                    {endpoint.label} / {model}
                  </option>
                ))}
              </optgroup>
            ))}
          </select>
          {routed.length === 0 && <span className="why">{t("settings.image_gen_no_models")}</span>}
        </div>
      </div>

      <div className="wa-sec" role="group" aria-label={t("settings.image_gen_endpoints")}>
        <div className="peernote">
          <b>{t("settings.image_gen_endpoints")}</b> {t("settings.image_gen_endpoints_desc")}
        </div>
        <div style={{ display: "flex", flexWrap: "wrap", gap: 6, margin: "6px 0 10px" }}>
          <span className="ds">{t("settings.image_gen_add_preset")}</span>
          {view.presets.map((preset) => (
            <button
              key={preset.id}
              type="button"
              className="spill"
              data-action="provider.add"
              data-value={preset.id}
              disabled={saving}
              title={preset.docsUrl}
              onClick={() => void addPreset(preset)}
            >
              {presetName(preset)}
            </button>
          ))}
        </div>

        {view.endpoints.map((endpoint) => {
          const draftModel = modelDrafts[endpoint.id] ?? "";
          const fetched = fetchedModels[endpoint.id] ?? [];
          const freshFetched = fetched.filter((m) => !endpoint.models.includes(m));
          const picked = pickedModels[endpoint.id] ?? freshFetched[0] ?? "";
          return (
            <div
              key={endpoint.id}
              className="wa-sec"
              role="group"
              aria-label={`${endpoint.label} ${t("settings.image_gen_endpoints")}`}
              data-endpoint={endpoint.id}
              style={{
                marginTop: 12,
                outline: addedId === endpoint.id ? "1px solid var(--accent, #4c9aff)" : undefined,
                outlineOffset: 4,
              }}
            >
              <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8, flexWrap: "wrap" }}>
                <span className="lb">{endpoint.label}</span>
                <span className="acts">
                  <button
                    type="button"
                    className="act"
                    data-action="provider.probe"
                    data-target={endpoint.id}
                    disabled={busy}
                    onClick={() => void testEndpoint(endpoint)}
                  >
                    {testing === endpoint.id ? t("settings.image_gen_testing") : t("settings.image_gen_test")}
                  </button>
                  <button
                    type="button"
                    className="act"
                    data-action="provider.remove"
                    data-target={endpoint.id}
                    disabled={saving}
                    onClick={() => removeEndpoint(endpoint)}
                  >
                    {t("settings.image_gen_remove")}
                  </button>
                </span>
              </div>

              <div style={{ display: "grid", gap: 6, marginTop: 8 }}>
                <label className="peernote">
                  {t("settings.image_gen_name")}
                  <CommitInput
                    value={endpoint.label}
                    label={`${endpoint.label} ${t("settings.image_gen_name")}`}
                    disabled={saving}
                    onCommit={(next) => void patchEndpoint(endpoint.id, { label: next })}
                  />
                </label>
                <label className="peernote">
                  {t("settings.image_gen_protocol")}
                  <select
                    className="peerfield"
                    data-action-change="provider.save"
                    aria-label={`${endpoint.label} ${t("settings.image_gen_protocol")}`}
                    value={endpoint.protocol}
                    disabled={saving}
                    onChange={(e) => void patchEndpoint(endpoint.id, { protocol: e.target.value })}
                  >
                    <option value="openai-images">{protocolName("openai-images")}</option>
                    <option value="gemini">{protocolName("gemini")}</option>
                  </select>
                </label>
                <label className="peernote">
                  {t("settings.image_gen_base_url")}
                  <CommitInput
                    value={endpoint.baseUrl}
                    label={`${endpoint.label} ${t("settings.image_gen_base_url")}`}
                    placeholder="https://..."
                    disabled={saving}
                    onCommit={(next) => void patchEndpoint(endpoint.id, { baseUrl: next.trim() })}
                  />
                </label>

                <div className="peernote">
                  <span>{t("settings.image_gen_models")}</span>
                  <div className="ds">{t("settings.image_gen_models_desc")}</div>
                </div>
                <div style={{ display: "flex", flexWrap: "wrap", gap: 6, alignItems: "center" }}>
                  {endpoint.models.map((model) => (
                    <span
                      key={model}
                      className="spill"
                      style={{ display: "inline-flex", alignItems: "center", gap: 4, cursor: "default" }}
                    >
                      <span>{model}</span>
                      <button
                        type="button"
                        className="act"
                        data-action="provider.remove"
                        data-target={endpoint.id}
                        aria-label={t("settings.image_gen_remove_model", { name: model })}
                        disabled={saving}
                        style={{ padding: "0 4px" }}
                        onClick={() => removeModel(endpoint, model)}
                      >
                        ×
                      </button>
                    </span>
                  ))}
                  {endpoint.models.length === 0 && <span className="ds">{t("settings.image_gen_no_models_yet")}</span>}
                </div>
                <div style={{ display: "flex", flexWrap: "wrap", gap: 6, alignItems: "center" }}>
                  <input
                    className="peerfield"
                    data-action-change="provider.save"
                    data-action-keydown="provider.save"
                    aria-label={`${endpoint.label} ${t("settings.image_gen_model_placeholder")}`}
                    placeholder={t("settings.image_gen_model_placeholder")}
                    value={draftModel}
                    spellCheck={false}
                    disabled={saving}
                    onChange={(e) => setModelDrafts((drafts) => ({ ...drafts, [endpoint.id]: e.target.value }))}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        addModel(endpoint, draftModel);
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="act"
                    data-action="provider.save"
                    data-target={endpoint.id}
                    disabled={saving || !draftModel.trim()}
                    onClick={() => addModel(endpoint, draftModel)}
                  >
                    {t("settings.image_gen_add_model")}
                  </button>
                  <button
                    type="button"
                    className="act"
                    data-action="provider.probe"
                    data-target={endpoint.id}
                    disabled={busy}
                    onClick={() => void fetchModels(endpoint)}
                  >
                    {fetching === endpoint.id ? t("settings.image_gen_fetching") : t("settings.image_gen_fetch_models")}
                  </button>
                </div>
                {fetched.length > 0 && (
                  <div style={{ display: "flex", flexWrap: "wrap", gap: 6, alignItems: "center" }}>
                    <span className="ds">
                      {freshFetched.length === 0
                        ? t("settings.image_gen_fetched_none_new", { n: String(fetched.length) })
                        : t("settings.image_gen_fetched_n", { n: String(fetched.length) })}
                    </span>
                    {freshFetched.length > 0 && (
                      <>
                        <select
                          className="peerfield"
                          data-action-change="provider.save"
                          aria-label={`${endpoint.label} ${t("settings.image_gen_fetch_pick")}`}
                          value={picked}
                          disabled={saving}
                          onChange={(e) => setPickedModels((prev) => ({ ...prev, [endpoint.id]: e.target.value }))}
                        >
                          {freshFetched.map((model) => (
                            <option key={model} value={model}>
                              {model}
                            </option>
                          ))}
                        </select>
                        <button
                          type="button"
                          className="act"
                          data-action="provider.save"
                          data-target={endpoint.id}
                          disabled={saving || !picked}
                          onClick={() => addModel(endpoint, picked)}
                        >
                          {t("settings.image_gen_fetch_add")}
                        </button>
                        <button
                          type="button"
                          className="act"
                          data-action="provider.save"
                          data-target={endpoint.id}
                          disabled={saving}
                          onClick={() => {
                            void patchEndpoint(endpoint.id, { models: [...endpoint.models, ...freshFetched] });
                            setFetchedModels((prev) => ({ ...prev, [endpoint.id]: [] }));
                          }}
                        >
                          {t("settings.image_gen_fetch_add_all")}
                        </button>
                      </>
                    )}
                  </div>
                )}
              </div>

              <div style={{ display: "flex", flexWrap: "wrap", gap: 6, alignItems: "center", marginTop: 8 }}>
                <input
                  className="peerfield"
                  type="password"
                  data-action-change="provider.save"
                  autoComplete="off"
                  aria-label={`${endpoint.label} ${t("settings.image_gen_key")}`}
                  placeholder={endpoint.keyConfigured ? t("settings.image_gen_key_saved") : t("settings.image_gen_key_placeholder")}
                  value={keyDrafts[endpoint.id] ?? ""}
                  disabled={keyBusy === endpoint.id}
                  onChange={(e) => setKeyDrafts((drafts) => ({ ...drafts, [endpoint.id]: e.target.value }))}
                />
                <button
                  type="button"
                  className="act"
                  data-action="provider.save"
                  data-target={endpoint.id}
                  disabled={busy || !(keyDrafts[endpoint.id] ?? "").trim()}
                  onClick={() => void saveKey(endpoint, keyDrafts[endpoint.id] ?? "")}
                >
                  {t("settings.image_gen_save_key")}
                </button>
                <button
                  type="button"
                  className="act"
                  data-action="provider.discard-edits"
                  data-target={endpoint.id}
                  disabled={busy || !endpoint.keyConfigured}
                  onClick={() => void saveKey(endpoint, "")}
                >
                  {t("settings.image_gen_remove_key")}
                </button>
                <span className="ds">
                  {endpoint.keyConfigured ? t("settings.image_gen_key_saved") : t("settings.image_gen_key_missing")}
                </span>
              </div>
              <div className="ds" style={{ marginTop: 4 }}>
                {t("settings.image_gen_key_saved_note")}
              </div>
              {testResults[endpoint.id] && (
                <div className={testResults[endpoint.id].ok ? "ds" : "why"} role={testResults[endpoint.id].ok ? "status" : "alert"}>
                  {testResults[endpoint.id].text}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </>
  );
}