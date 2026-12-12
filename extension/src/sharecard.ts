import { resultLabel } from "./labels";
import type { Referral, TestResult, TestStatus } from "./types";

export type Tone = "good" | "bad" | "muted";

export interface ShareCard {
  title: string;
  date: string;
  rows: { name: string; label: string; tone: Tone }[];
  footer: string[];
}

const TONE: Record<TestStatus, Tone> = {
  unlocked: "good",
  blocked: "bad",
  error: "bad",
  unknown: "muted",
  untested: "muted",
};

/**
 * What the picture of a self test says. Every result is shown as it came out, the failed ones included;
 * the invite is only added when at least one service worked.
 */
export function shareCard(
  test: { at: number; viaNode: boolean; results: TestResult[] },
  referral: Referral | undefined,
): ShareCard {
  const somethingWorked = test.results.some((result) => result.status === "unlocked");
  const footer = referral && somethingWorked
    ? [`邀请码 ${referral.code}：注册并真正用上后，各得 ${referral.reward_days} 天会员`, ...(referral.link ? [referral.link] : [])]
    : ["归途 Guitu：先检测，再决定用不用"];
  return {
    title: test.viaNode ? "通过归途线路的实测结果" : "我这里直连的实测结果",
    date: new Date(test.at * 1000).toISOString().slice(0, 10),
    rows: test.results.map((result) => ({
      name: result.name,
      label: resultLabel(test.viaNode, result.status, result.millis),
      tone: TONE[result.status],
    })),
    footer,
  };
}
