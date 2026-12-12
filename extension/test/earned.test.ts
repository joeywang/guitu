import { describe, expect, it } from "vitest";
import { durationLabel, earnedReasonLabel } from "../src/earned";

describe("durationLabel", () => {
  it("gives whole days as days", () => {
    expect(durationLabel(7 * 24 * 3600)).toBe("7 天");
  });

  it("gives minutes as minutes", () => {
    expect(durationLabel(30 * 60)).toBe("30 分钟");
  });

  it("leaves out the parts that are zero", () => {
    expect(durationLabel(7 * 24 * 3600 + 40 * 60)).toBe("7 天 40 分钟");
    expect(durationLabel(3600)).toBe("1 小时");
  });

  it("gives days, hours and minutes together", () => {
    expect(durationLabel(24 * 3600 + 2 * 3600 + 10 * 60)).toBe("1 天 2 小时 10 分钟");
  });

  it("says under a minute for less than one", () => {
    expect(durationLabel(40)).toBe("不到 1 分钟");
  });
});

describe("earnedReasonLabel", () => {
  it("names each way of earning", () => {
    expect(earnedReasonLabel("referral_inviter")).toBe("邀请的朋友用上了");
    expect(earnedReasonLabel("referral_friend")).toBe("用朋友的邀请码注册");
    expect(earnedReasonLabel("report")).toBe("提交检测结果");
    expect(earnedReasonLabel("ad")).toBe("看完一个广告");
  });

  it("has a plain name for a reason it does not know", () => {
    expect(earnedReasonLabel("something_new")).toBe("其他");
  });
});
