import { describe, expect, it } from "vitest";
import { errorLabel, lineSwitch, selfTestButtonLabel } from "../src/labels";

describe("lineSwitch", () => {
  it("offers to switch on while the line is off", () => {
    expect(lineSwitch(false, false)).toEqual({ pressed: false, label: "开启", headline: "未开启" });
  });

  it("offers to switch off while the line is on", () => {
    expect(lineSwitch(true, false)).toEqual({ pressed: true, label: "关闭", headline: "线路已开启" });
  });

  it("offers to cancel while the line is waiting to come back, so pressing it switches off", () => {
    expect(lineSwitch(false, true)).toEqual({ pressed: true, label: "取消", headline: "等待网络恢复…" });
  });
});

describe("errorLabel", () => {
  it("says the line will come back by itself when it is still wanted", () => {
    expect(errorLabel("出错了：Failed to fetch", true)).toBe("出错了：Failed to fetch 网络恢复后会自动重新开启。");
  });

  it("adds nothing when the line will not come back by itself", () => {
    expect(errorLabel("今天的免费流量用完了，明天自动恢复。", false)).toBe("今天的免费流量用完了，明天自动恢复。");
  });
});

describe("selfTestButtonLabel", () => {
  it("offers a first test when there are no results", () => {
    expect(selfTestButtonLabel(false)).toBe("一键检测");
  });

  it("offers to test again when results are on screen", () => {
    expect(selfTestButtonLabel(true)).toBe("重新检测");
  });
});
