const REASON_LABEL: Record<string, string> = {
  referral_inviter: "邀请的朋友用上了",
  referral_friend: "用朋友的邀请码注册",
  report: "提交检测结果",
  ad: "看完一个广告",
};

export function durationLabel(seconds: number): string {
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  const parts = [
    days > 0 ? `${days} 天` : "",
    hours > 0 ? `${hours} 小时` : "",
    minutes > 0 ? `${minutes} 分钟` : "",
  ].filter((part) => part !== "");
  return parts.length > 0 ? parts.join(" ") : "不到 1 分钟";
}

export function earnedReasonLabel(reason: string): string {
  return REASON_LABEL[reason] ?? "其他";
}
