import type { Receipt } from "./types";

const PLAN_NAME: Record<string, string> = { monthly: "月度会员", yearly: "年度会员" };

export function receiptLabel(receipt: Receipt): string {
  const name = PLAN_NAME[receipt.plan] ?? `${receipt.days} 天会员`;
  return `${name} $${(receipt.amount_cents / 100).toFixed(2)}`;
}

export function receiptStatusLabel(receipt: Receipt, refundDays: number): string {
  if (receipt.status === "refunded") return "已退款";
  if (receipt.status === "refunding") return "退款处理中";
  return receipt.refundable ? `付款后 ${refundDays} 天内可退款` : "";
}
