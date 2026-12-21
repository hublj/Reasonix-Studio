// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import "./testkit";
import { Compaction } from "./Compaction";
import { MockPort } from "../port/mock";
import type { AgentPort, CompactionSettings } from "../port/port";

afterEach(cleanup);

const port = (over: Partial<CompactionSettings> = {}) => {
  const p = new MockPort() as unknown as AgentPort;
  let kept = 0;
  let cap = 0;
  const read = (): CompactionSettings => ({
    ratio: 0.85, context_window: 1_000_000, trigger: 850000, recent_keep: kept, recent_keep_tokens: cap, path: "~/.reasonix/config.toml",
    ...over,
  });
  p.compaction = async () => read();
  p.saveRecentKeep = async (n) => {
    kept = n;
    return read();
  };
  p.saveRecentKeepTokens = async (n) => {
    cap = n;
    return read();
  };
  return p;
};

describe("context maintenance follows the window share and nothing else", () => {
  it("shows where the session folds and the share it comes from", async () => {
    render(<Compaction port={port()} />);
    await screen.findByText("下次整理");
    expect(screen.getAllByText("850k").length).toBeGreaterThan(0);
    expect(screen.getByText(/本会话预计在 850k tokens 左右自动整理上下文/)).toBeTruthy();
    expect(screen.getByText(/模型窗口的 85% 自动整理/)).toBeTruthy();
  });

  it("offers no threshold of its own to set", async () => {
    render(<Compaction port={port()} />);
    await screen.findByText("下次整理");
    expect(screen.queryByRole("button", { name: "自定义" })).toBeNull();
    expect(screen.queryByText("整理策略")).toBeNull();
  });

  it("says nothing folds when no window was declared", async () => {
    render(<Compaction port={port({ context_window: 0, trigger: 0 })} />);
    await screen.findByText(/未声明上下文窗口/);
  });

  it("reports an unreadable configuration", async () => {
    const p = port();
    p.compaction = async () => {
      throw new Error("down");
    };
    render(<Compaction port={p} />);
    await screen.findByText("无法读取压缩配置。");
  });
});

describe("how many turns a fold keeps verbatim", () => {
  it("offers the stored count and saves the one picked", async () => {
    const p = port();
    const save = vi.spyOn(p, "saveRecentKeep");
    render(<Compaction port={p} />);
    await screen.findByText("下次整理");
    expect((await screen.findByRole("radio", { name: "不保留" })).getAttribute("aria-checked")).toBe("true");
    await userEvent.click(await screen.findByRole("radio", { name: "2 轮" }));
    expect(save).toHaveBeenCalledWith(2);
    await waitFor(() => expect(screen.getByRole("radio", { name: "2 轮" }).getAttribute("aria-checked")).toBe("true"));
  });

  it("keeps the previous count when the save is refused", async () => {
    const p = port();
    p.saveRecentKeep = async () => {
      throw new Error("disk full");
    };
    render(<Compaction port={p} />);
    await screen.findByText("下次整理");
    await userEvent.click(await screen.findByRole("radio", { name: "3 轮" }));
    await screen.findByText(/disk full/);
    expect(screen.getByRole("radio", { name: "不保留" }).getAttribute("aria-checked")).toBe("true");
  });

  it("greys the tail cap out until turns are kept", async () => {
    render(<Compaction port={port()} />);
    await screen.findByText("下次整理");
    const cap = await screen.findByRole("radio", { name: "20k" });
    expect((cap as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("radio", { name: "不限" }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.click(screen.getByRole("radio", { name: "1 轮" }));
    await waitFor(() => expect((screen.getByRole("radio", { name: "20k" }) as HTMLButtonElement).disabled).toBe(false));
    await userEvent.click(screen.getByRole("radio", { name: "不保留" }));
    await waitFor(() => expect((screen.getByRole("radio", { name: "20k" }) as HTMLButtonElement).disabled).toBe(true));
  });

  it("offers the stored tail cap and saves the one picked", async () => {
    const p = port({ recent_keep: 1 });
    const save = vi.spyOn(p, "saveRecentKeepTokens");
    render(<Compaction port={p} />);
    await screen.findByText("下次整理");
    expect((await screen.findByRole("radio", { name: "不限" })).getAttribute("aria-checked")).toBe("true");
    await userEvent.click(await screen.findByRole("radio", { name: "20k" }));
    expect(save).toHaveBeenCalledWith(20000);
    await waitFor(() => expect(screen.getByRole("radio", { name: "20k" }).getAttribute("aria-checked")).toBe("true"));
  });

  it("keeps the previous tail cap when the save is refused", async () => {
    const p = port({ recent_keep: 1, recent_keep_tokens: 30000 });
    p.saveRecentKeepTokens = async () => {
      throw new Error("disk full");
    };
    render(<Compaction port={p} />);
    await screen.findByText("下次整理");
    expect((await screen.findByRole("radio", { name: "30k" })).getAttribute("aria-checked")).toBe("true");
    await userEvent.click(await screen.findByRole("radio", { name: "10k" }));
    await screen.findByText(/disk full/);
    expect(screen.getByRole("radio", { name: "30k" }).getAttribute("aria-checked")).toBe("true");
  });
});
