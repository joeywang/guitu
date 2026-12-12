import { describe, expect, it } from "vitest";
import { shareCard } from "../src/sharecard";
import type { Referral, TestResult } from "../src/types";

const at = Date.UTC(2027, 0, 10, 12, 0, 0) / 1000;
const results: TestResult[] = [
  { id: "bilibili", name: "B站", status: "unlocked", millis: 420 },
  { id: "netease", name: "网易云音乐", status: "blocked", millis: 310 },
  { id: "qq-music", name: "QQ音乐", status: "untested" },
];
const referral: Referral = {
  code: "1-9C676F",
  invited: 0,
  rewarded: 0,
  reward_days: 7,
  earned_seconds: 0,
  link: "http://127.0.0.1:8787/i/1-9C676F",
};

describe("shareCard", () => {
  it("says the results came through our line when they did, with the date", () => {
    const card = shareCard({ at, viaNode: true, results }, referral);

    expect(card.title).toBe("通过归途线路的实测结果");
    expect(card.date).toBe("2027-01-10");
  });

  it("says the results are from the direct connection when they are", () => {
    expect(shareCard({ at, viaNode: false, results }, referral).title).toBe("我这里直连的实测结果");
  });

  it("shows a service that failed as failed, next to the ones that worked", () => {
    const card = shareCard({ at, viaNode: true, results }, referral);

    expect(card.rows).toEqual([
      { name: "B站", label: "已解锁 · 420 ms", tone: "good" },
      { name: "网易云音乐", label: "仍被识别为海外 · 310 ms", tone: "bad" },
      { name: "QQ音乐", label: "暂无检测方法", tone: "muted" },
    ]);
  });

  it("uses the wording for a direct connection when the test did not go through the line", () => {
    const card = shareCard({ at, viaNode: false, results }, referral);

    expect(card.rows[0]).toEqual({ name: "B站", label: "不用我们也能用 · 420 ms", tone: "good" });
    expect(card.rows[1]).toEqual({ name: "网易云音乐", label: "在你这里被限制 · 310 ms", tone: "bad" });
  });

  it("ends with the invite code, what both sides get, and the link", () => {
    const card = shareCard({ at, viaNode: true, results }, referral);

    expect(card.footer).toEqual(["邀请码 1-9C676F：注册并真正用上后，各得 7 天会员", "http://127.0.0.1:8787/i/1-9C676F"]);
  });

  it("leaves the link line out when the API gave none", () => {
    const card = shareCard({ at, viaNode: true, results }, { ...referral, link: undefined });

    expect(card.footer).toEqual(["邀请码 1-9C676F：注册并真正用上后，各得 7 天会员"]);
  });

  it("carries no invite when no service worked, so a bad result is not an advertisement", () => {
    const failed: TestResult[] = [
      { id: "bilibili", name: "B站", status: "blocked", millis: 420 },
      { id: "netease", name: "网易云音乐", status: "error" },
      { id: "qq-music", name: "QQ音乐", status: "untested" },
    ];

    expect(shareCard({ at, viaNode: true, results: failed }, referral).footer).toEqual(["归途 Guitu：先检测，再决定用不用"]);
  });

  it("carries no invite when the user is signed out", () => {
    expect(shareCard({ at, viaNode: false, results }, undefined).footer).toEqual(["归途 Guitu：先检测，再决定用不用"]);
  });
});
