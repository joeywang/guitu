import { describe, expect, it } from "vitest";
import { earnSummary, membershipEndsSoon, planLabel } from "../src/plan";
import type { Account } from "../src/types";

const now = 1_800_000_000;
const free: Account = { user_id: "u1", email: "ada@example.com", plan: "free", used_today_bytes: 0, daily_cap_bytes: 1000 };

function memberFor(seconds: number): Account {
  return { ...free, plan: "member", daily_cap_bytes: null, member_until: now + seconds };
}

describe("planLabel", () => {
  it("names the free plan", () => {
    expect(planLabel(free, now)).toBe("免费版");
  });

  it("says only 会员 when more than a day is left", () => {
    expect(planLabel(memberFor(30 * 24 * 3600), now)).toBe("会员");
  });

  it("counts down in minutes inside the last hour, rounding down", () => {
    expect(planLabel(memberFor(28 * 60 + 59), now)).toBe("会员 · 还剩 28 分钟");
  });

  it("counts down in hours and minutes inside the last day", () => {
    expect(planLabel(memberFor(3 * 3600 + 5 * 60), now)).toBe("会员 · 还剩 3 小时 5 分钟");
  });

  it.each([0, -3600])("does not claim paid time at or after expiry (%s)", (seconds) => {
    expect(planLabel(memberFor(seconds), now)).toBe("暂时无法确认会员状态");
  });

  it("says under a minute instead of zero minutes", () => {
    expect(planLabel(memberFor(40), now)).toBe("会员 · 还剩不到 1 分钟");
  });
});

describe("earnSummary", () => {
  it("counts the free ways on offer and says they cost nothing", () => {
    expect(earnSummary(3)).toBe("想多用一会儿？3 种办法，不用付钱");
  });

  it("drops the count when only one way is on offer", () => {
    expect(earnSummary(1)).toBe("想多用一会儿？有办法，不用付钱");
  });

  it("promises nothing free when no free way is on offer", () => {
    expect(earnSummary(0)).toBe("想多用一会儿？");
  });
});

describe("membershipEndsSoon", () => {
  it("is true for a free account", () => {
    expect(membershipEndsSoon(free, now)).toBe(true);
  });

  it("is true for a member inside the last day, such as one on earned minutes", () => {
    expect(membershipEndsSoon(memberFor(30 * 60), now)).toBe(true);
  });

  it("is false for a member with more than a day left", () => {
    expect(membershipEndsSoon(memberFor(25 * 3600), now)).toBe(false);
  });
});
