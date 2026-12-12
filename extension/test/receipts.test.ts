import { describe, expect, it } from "vitest";
import { receiptLabel, receiptStatusLabel } from "../src/receipts";
import type { Receipt } from "../src/types";

const paid: Receipt = {
  ref: "r1",
  plan: "monthly",
  amount_cents: 399,
  days: 30,
  status: "paid",
  paid_at: 1_800_000_000,
  refundable: true,
};

describe("receiptLabel", () => {
  it("names the plan and the price", () => {
    expect(receiptLabel(paid)).toBe("月度会员 $3.99");
    expect(receiptLabel({ ...paid, plan: "yearly", amount_cents: 3499 })).toBe("年度会员 $34.99");
  });

  it("keeps two digits for the cents", () => {
    expect(receiptLabel({ ...paid, amount_cents: 405 })).toBe("月度会员 $4.05");
  });

  it("falls back to the length for a plan it does not know", () => {
    expect(receiptLabel({ ...paid, plan: "weekly", amount_cents: 100, days: 7 })).toBe("7 天会员 $1.00");
  });
});

describe("receiptStatusLabel", () => {
  it("says how long a refund is possible while it is", () => {
    expect(receiptStatusLabel(paid, 7)).toBe("付款后 7 天内可退款");
  });

  it("says a refunded payment was refunded", () => {
    expect(receiptStatusLabel({ ...paid, status: "refunded", refundable: false }, 7)).toBe("已退款");
  });

  it("says a refund is under way while the provider has not confirmed it", () => {
    expect(receiptStatusLabel({ ...paid, status: "refunding", refundable: false }, 7)).toBe("退款处理中");
  });

  it("says nothing once the refund is no longer possible", () => {
    expect(receiptStatusLabel({ ...paid, refundable: false }, 7)).toBe("");
  });
});
