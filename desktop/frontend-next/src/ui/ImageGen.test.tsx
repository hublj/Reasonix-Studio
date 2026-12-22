// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import "./testkit";
import { ImageGen } from "./ImageGen";
import { MockPort } from "../port/mock";
import type { AgentPort } from "../port/port";

afterEach(cleanup);

const makePort = () => new MockPort() as unknown as AgentPort;

describe("image generation settings reuse the picker and keep keys host-side", () => {
  it("lets the user pick the one endpoint and model the agent may call", async () => {
    const p = makePort();
    render(<ImageGen port={p} />);
    const picker = await screen.findByRole("combobox", { name: "给智能体使用的模型" });
    expect(screen.getByRole("option", { name: "关闭（不提供生图）" })).toBeTruthy();
    await userEvent.selectOptions(picker, JSON.stringify(["sensenova", "sensenova-u1.5-lite"]));
    await waitFor(async () => {
      expect((await p.imageGen()).image).toEqual({ endpointId: "sensenova", model: "sensenova-u1.5-lite" });
    });
  });

  it("adds a custom preset even when the host sends its models as null", async () => {
    const p = makePort();
    const original = p.imageGen.bind(p);
    p.imageGen = async () => {
      const view = await original();
      return {
        ...view,
        presets: view.presets.map((preset) => ((preset as { models: unknown }).models === null ? { ...preset, models: null as unknown as [] } : preset)),
      };
    };
    render(<ImageGen port={p} />);
    await screen.findByRole("combobox", { name: "给智能体使用的模型" });
    await userEvent.click(screen.getByRole("button", { name: "自定义（Gemini）" }));
    await waitFor(async () => {
      expect((await p.imageGen()).endpoints.some((e) => e.id === "custom-gemini")).toBe(true);
    });
    expect(document.querySelector('[data-endpoint="custom-gemini"]')).toBeTruthy();
  });

  it("adds a custom preset and removes an endpoint", async () => {
    const p = makePort();
    render(<ImageGen port={p} />);
    await screen.findByRole("combobox", { name: "给智能体使用的模型" });
    await userEvent.click(screen.getByRole("button", { name: "自定义（OpenAI 兼容）" }));
    await waitFor(async () => {
      expect((await p.imageGen()).endpoints.some((e) => e.id === "custom-openai")).toBe(true);
    });
    expect(document.querySelectorAll("[data-endpoint]")[0]?.getAttribute("data-endpoint")).toBe("custom-openai");
    const group = screen.getByRole("group", { name: "自定义（OpenAI 兼容） 生图供应商" });
    await userEvent.click(within(group).getByRole("button", { name: "移除" }));
    await waitFor(async () => {
      expect((await p.imageGen()).endpoints.some((e) => e.id === "custom-openai")).toBe(false);
    });
  });

  it("saves and removes a key without ever showing the stored value", async () => {
    const p = makePort();
    render(<ImageGen port={p} />);
    const group = await screen.findByRole("group", { name: "日日新 SenseNova 生图供应商" });
    expect((await p.imageGen()).endpoints.find((e) => e.id === "sensenova")?.keyConfigured).toBe(false);
    const key = within(group).getByLabelText("日日新 SenseNova API 密钥");
    await userEvent.type(key, "sk-secret");
    await userEvent.click(within(group).getByRole("button", { name: "保存密钥" }));
    await waitFor(() => expect((within(group).getByLabelText("日日新 SenseNova API 密钥") as HTMLInputElement).value).toBe(""));
    expect((await p.imageGen()).endpoints.find((e) => e.id === "sensenova")?.keyConfigured).toBe(true);
    expect(group.textContent).not.toContain("sk-secret");
    await userEvent.click(within(group).getByRole("button", { name: "移除密钥" }));
    await waitFor(async () => {
      expect((await p.imageGen()).endpoints.find((e) => e.id === "sensenova")?.keyConfigured).toBe(false);
    });
  });

  it("adds and removes a model by hand", async () => {
    const p = makePort();
    render(<ImageGen port={p} />);
    const group = await screen.findByRole("group", { name: "日日新 SenseNova 生图供应商" });
    const input = within(group).getByLabelText("日日新 SenseNova 输入模型 ID");
    await userEvent.type(input, "sensenova-u1.6-pro{Enter}");
    await waitFor(async () => {
      expect((await p.imageGen()).endpoints.find((e) => e.id === "sensenova")?.models).toContain("sensenova-u1.6-pro");
    });
    await userEvent.click(within(group).getByRole("button", { name: "移除 sensenova-u1.6-pro" }));
    await waitFor(async () => {
      expect((await p.imageGen()).endpoints.find((e) => e.id === "sensenova")?.models).not.toContain("sensenova-u1.6-pro");
    });
  });

  it("fetches models from the provider and lets the user add one", async () => {
    const p = makePort();
    await p.setImageGenKey("ark", "sk-test");
    render(<ImageGen port={p} />);
    const group = await screen.findByRole("group", { name: "火山方舟 Seedream 生图供应商" });
    await userEvent.click(within(group).getByRole("button", { name: "拉取模型" }));
    expect(await within(group).findByText("拉取到 2 个模型")).toBeTruthy();
    expect(within(group).getByRole("combobox", { name: "火山方舟 Seedream 选择拉取到的模型" })).toBeTruthy();
    await userEvent.click(within(group).getByRole("button", { name: "加入所选" }));
    await waitFor(async () => {
      expect((await p.imageGen()).endpoints.find((e) => e.id === "ark")?.models).toContain("doubao-seedream-4-5");
    });
  });

  it("tests the stored endpoint and reports the real result", async () => {
    const p = makePort();
    await p.setImageGenKey("ark", "sk-test");
    render(<ImageGen port={p} />);
    const group = await screen.findByRole("group", { name: "火山方舟 Seedream 生图供应商" });
    await userEvent.click(within(group).getByRole("button", { name: "测试" }));
    expect(await within(group).findByText("连通：doubao-seedream-4-0-250828，1024 字节，12 ms")).toBeTruthy();
  });
});