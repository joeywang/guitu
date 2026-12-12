import { describe, expect, it } from "vitest";
import { createProxySetting, ownsProxySetting, PROXY_TAKEN, type BrowserProxySettings } from "../src/proxysetting";

function browser(levelOfControl: string, failure?: string) {
  const calls: string[] = [];
  let lastError: string | undefined;
  const settings: BrowserProxySettings = {
    set: (details, done) => {
      calls.push(`set ${details.value.pacScript.data}`);
      lastError = failure;
      done();
    },
    clear: (_details, done) => {
      calls.push("clear");
      done();
    },
    get: (_details, done) => {
      lastError = undefined;
      done({ levelOfControl });
    },
  };
  return { calls, setting: createProxySetting(settings, () => lastError) };
}

describe("proxy setting", () => {
  it("installs the routing script when this extension controls the setting", async () => {
    const { calls, setting } = browser("controlled_by_this_extension");

    await setting.set("pac-1");

    expect(calls).toEqual(["set pac-1"]);
  });

  it("fails when another extension controls the setting, since the script is then not in effect", async () => {
    const { setting } = browser("controlled_by_other_extensions");

    await expect(setting.set("pac-1")).rejects.toThrow(PROXY_TAKEN);
  });

  it("fails when the browser refuses the setting", async () => {
    const { setting } = browser("controlled_by_this_extension", "Invalid PAC script");

    await expect(setting.set("pac-1")).rejects.toThrow("Invalid PAC script");
  });

  it("clears the setting", async () => {
    const { calls, setting } = browser("controlled_by_this_extension");

    await setting.clear();

    expect(calls).toEqual(["clear"]);
  });

  it("asks the browser whether this extension controls the setting", async () => {
    expect(await browser("controlled_by_this_extension").setting.owned()).toBe(true);
    expect(await browser("controlled_by_other_extensions").setting.owned()).toBe(false);
  });

  it("counts only its own control as owning the setting", () => {
    expect(ownsProxySetting("controlled_by_this_extension")).toBe(true);
    expect(ownsProxySetting("controlled_by_other_extensions")).toBe(false);
    expect(ownsProxySetting("not_controllable")).toBe(false);
    expect(ownsProxySetting("controllable_by_this_extension")).toBe(false);
  });
});
