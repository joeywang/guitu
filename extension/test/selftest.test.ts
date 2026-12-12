import { describe, expect, it } from "vitest";
import { classify, runSelfTest } from "../src/selftest";
import type { Service } from "../src/types";

const zone = { url: "https://api.bilibili.com/zone", unlocked: '"country_code":86\\b', blocked: '"country_code":\\d+' };

const services: Service[] = [
  { id: "bilibili", name: "B站", kind: "video", gate: ["bilibili.com"], media: [], route_media: false, probe: zone },
  {
    id: "netease",
    name: "网易云音乐",
    kind: "audio",
    gate: ["music.163.com"],
    media: [],
    route_media: false,
    probe: { url: "https://music.163.com/song", unlocked: '"url":"http', blocked: '"url":null' },
  },
  { id: "qq", name: "QQ音乐", kind: "audio", gate: ["y.qq.com"], media: [], route_media: false },
];

describe("classify", () => {
  it("tries unlocked first, then blocked, else unknown", () => {
    expect(classify('{"country_code":86}', zone)).toBe("unlocked");
    expect(classify('{"country_code":44}', zone)).toBe("blocked");
    expect(classify('{"country_code":861}', zone)).toBe("blocked");
    expect(classify("<html>maintenance</html>", zone)).toBe("unknown");
  });

  it("treats a broken pattern as unknown instead of throwing", () => {
    expect(classify("anything", { url: "x", unlocked: "(", blocked: "(" })).toBe("unknown");
  });
});

describe("runSelfTest", () => {
  it("reports each service: unlocked, blocked, or untested when it has no probe", async () => {
    const bodies: Record<string, string> = {
      "https://api.bilibili.com/zone": '{"country_code":86}',
      "https://music.163.com/song": '{"url":null}',
    };

    const results = await runSelfTest(services, async (url) => bodies[url], () => 0);

    expect(results.map(({ id, status }) => [id, status])).toEqual([
      ["bilibili", "unlocked"],
      ["netease", "blocked"],
      ["qq", "untested"],
    ]);
    expect(results[0].name).toBe("B站");
  });

  it("times each probe in milliseconds and gives no time to a service without a probe", async () => {
    let clock = 0;
    const slowFetch = async () => {
      clock += 250;
      return '{"country_code":86}';
    };

    const results = await runSelfTest([services[0], services[2]], slowFetch, () => clock);

    expect(results[0].millis).toBe(250);
    expect(results[1].millis).toBeUndefined();
  });

  it("marks a service as error when its probe cannot be fetched, and still tests the rest", async () => {
    const results = await runSelfTest(services, async (url) => {
      if (url.includes("bilibili")) throw new Error("tunnel failed");
      return '{"url":"http://m.example/a.mp3"}';
    }, () => 0);

    expect(results.map(({ status }) => status)).toEqual(["error", "unlocked", "untested"]);
  });
});
