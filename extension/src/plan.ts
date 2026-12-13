import type { Account } from "./types";

const DAY_SECONDS = 24 * 60 * 60;

function secondsLeft(account: Account, nowSeconds: number): number {
  return account.plan === "member" ? (account.member_until ?? 0) - nowSeconds : 0;
}

/** A member is shown the time left only inside the last day, which is where earned minutes live. */
export function planLabel(account: Account, nowSeconds: number): string {
  if (account.plan !== "member") return "免费版";
  const left = secondsLeft(account, nowSeconds);
  if (!(left > 0)) return "暂时无法确认会员状态";
  if (left > DAY_SECONDS) return "会员";
  const hours = Math.floor(left / 3600);
  const minutes = Math.floor((left % 3600) / 60);
  if (hours > 0) return `会员 · 还剩 ${hours} 小时 ${minutes} 分钟`;
  return minutes > 0 ? `会员 · 还剩 ${minutes} 分钟` : "会员 · 还剩不到 1 分钟";
}

/** The one line the ways to get more time are folded behind; it only says "free" when a free way is on offer. */
export function earnSummary(freeWays: number): string {
  if (freeWays === 0) return "想多用一会儿？";
  return freeWays === 1 ? "想多用一会儿？有办法，不用付钱" : `想多用一会儿？${freeWays} 种办法，不用付钱`;
}

/** True for the accounts that are offered ways to get more time: free ones and members about to run out. */
export function membershipEndsSoon(account: Account, nowSeconds: number): boolean {
  return secondsLeft(account, nowSeconds) <= DAY_SECONDS;
}
