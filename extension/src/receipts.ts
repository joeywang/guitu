import type { Receipt, Receipts } from "./types";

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

/** The server flag is necessary, but an open popup can outlive the refund window. */
export function refundableRef(data: Receipts | undefined, now: number): string | undefined {
  const receipt = data?.payments[0];
  if (!data || !receipt?.refundable || receipt.status !== "paid") return;
  // A freshly paid order can be ahead of the device clock. Trust the server for eligibility.
  if (receipt.paid_at > 0 && now < receipt.paid_at + data.refund_days * 86400) return receipt.ref;
}
