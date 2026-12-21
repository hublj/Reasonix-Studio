import { useEffect, useState } from "react";
import { t } from "../i18n";
import { reason } from "../i18n/kernel";
import type { AgentPort, CompactionSettings } from "../port/port";
import { SegChoice, SettingRow } from "./SettingRow";

const tokens = (n: number) => (n >= 1000 ? `${Math.round(n / 1000)}k` : String(n));

export function Compaction({ port }: { port: AgentPort }) {
  const [box, setBox] = useState<CompactionSettings | null>(null);
  const [used, setUsed] = useState<number | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [capSaving, setCapSaving] = useState(false);
  const [capError, setCapError] = useState("");
  useEffect(() => {
    port
      .compaction()
      .then(setBox)
      .catch(() => setBox(null));
    // The threshold is a number until it is next to the session's own usage,
    // and then it is a distance. A gauge that fails to load costs the reader
    // the distance, not the setting.
    port.context().then((c) => setUsed(c.used)).catch(() => setUsed(null));
  }, [port]);

  if (!box) return <div className="empty">{t("chat.the_compaction_settings_could_not")}</div>;

  const win = box.context_window;
  const capacity = Math.round(win * box.ratio);
  const off = win === 0;
  const pct = off || !used ? 0 : Math.min((used / box.trigger) * 100, 100);

  const keepOptions: readonly (readonly [string, string])[] = [
    ["0", t("chat.keep_nothing")],
    ["1", t("chat.n_turns", { n: "1" })],
    ["2", t("chat.n_turns", { n: "2" })],
    ["3", t("chat.n_turns", { n: "3" })],
  ];

  const capOptions: readonly (readonly [string, string])[] = [
    ["0", t("chat.no_cap")],
    [String(10_000), tokens(10_000)],
    [String(20_000), tokens(20_000)],
    [String(30_000), tokens(30_000)],
  ];

  const pick = (next: string) => {
    const keep = Number(next);
    if (keep === box.recent_keep) return;
    setSaving(true);
    setError("");
    port
      .saveRecentKeep(keep)
      .then(setBox)
      .catch((e) => setError(reason(e)))
      .finally(() => setSaving(false));
  };

  const pickCap = (next: string) => {
    const cap = Number(next);
    if (cap === box.recent_keep_tokens) return;
    setCapSaving(true);
    setCapError("");
    port
      .saveRecentKeepTokens(cap)
      .then(setBox)
      .catch((e) => setCapError(reason(e)))
      .finally(() => setCapSaving(false));
  };

  return (
    <>
      <div className="cmp">
        {off ? (
          <p className="note">{t("chat.this_source_declares_no_context")}</p>
        ) : (
          <>
            <div className="cmpg">
              <div className="r">
                <span className="k">{t("common.now")}</span>
                <b>{used === null ? "—" : tokens(used)}</b>
              </div>
              <div className="r">
                <span className="k">{t("chat.next_maintenance")}</span>
                <b>{tokens(box.trigger)}</b>
              </div>
              <div className="r">
                <span className="k">{t("chat.model_window")}</span>
                <b>{tokens(win)}</b>
              </div>
            </div>
            {used !== null && (
              <div className="cmpbar" role="presentation">
                <i style={{ width: `${pct}%` }} />
              </div>
            )}
            <p className="note">{t("chat.this_session_should_tidy_its", { n: tokens(box.trigger) })}</p>
          </>
        )}
      </div>

      <div className="lrow">
            <span className="tx">
              <span className="lb">{t("chat.capacity_guard")}</span>
              <span className="ds">
                {t("chat.compacts_at_p_of_the", { p: String(Math.round(box.ratio * 100)) })}
              </span>
            </span>
            <span className="sc">{off ? "—" : tokens(capacity)}</span>
      </div>

      <SettingRow id="recent-keep" title={t("settings.recent_keep")} desc={t("chat.a_fold_keeps_the_last_few")}>
        <SegChoice<string>
          label={t("settings.recent_keep")}
          value={String(box.recent_keep)}
          options={keepOptions}
          disabled={saving}
          action="compaction.recent-keep"
          onPick={pick}
        />
        {error && <span className="why">{error}</span>}
      </SettingRow>

      <SettingRow id="recent-keep-tokens" title={t("settings.recent_keep_tokens")} desc={t("chat.a_cap_bounds_the_kept_tail")}>
        <SegChoice<string>
          label={t("settings.recent_keep_tokens")}
          value={String(box.recent_keep_tokens)}
          options={capOptions}
          disabled={capSaving || box.recent_keep === 0}
          action="compaction.recent-keep"
          onPick={pickCap}
        />
        {capError && <span className="why">{capError}</span>}
      </SettingRow>
    </>
  );
}
