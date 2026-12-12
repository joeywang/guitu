import type { TestStatus } from "./types";

export const DIRECT_LABEL: Record<TestStatus, string> = {
  unlocked: "不用我们也能用",
  blocked: "在你这里被限制",
  unknown: "结果无法判断",
  error: "连接失败",
  untested: "暂无检测方法",
};

export const NODE_LABEL: Record<TestStatus, string> = {
  unlocked: "已解锁",
  blocked: "仍被识别为海外",
  unknown: "结果无法判断",
  error: "线路连接失败",
  untested: "暂无检测方法",
};

/** `pressed` is what the next press undoes: pressing a pressed switch asks for the line to be off. */
export function lineSwitch(enabled: boolean, comingBack: boolean): { pressed: boolean; label: string; headline: string } {
  if (enabled) return { pressed: true, label: "关闭", headline: "线路已开启" };
  if (comingBack) return { pressed: true, label: "取消", headline: "等待网络恢复…" };
  return { pressed: false, label: "开启", headline: "未开启" };
}

export function errorLabel(text: string, comingBack: boolean): string {
  return comingBack ? `${text} 网络恢复后会自动重新开启。` : text;
}

export function selfTestButtonLabel(hasResults: boolean): string {
  return hasResults ? "重新检测" : "一键检测";
}

export function resultLabel(viaNode: boolean, status: TestStatus, millis?: number): string {
  const took = millis === undefined ? "" : ` · ${millis} ms`;
  return (viaNode ? NODE_LABEL : DIRECT_LABEL)[status] + took;
}
