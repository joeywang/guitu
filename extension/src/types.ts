export interface Probe {
  url: string;
  /** Regular expressions tried in this order against the response body. */
  unlocked: string;
  blocked: string;
}

export interface Service {
  id: string;
  name: string;
  kind: "audio" | "video";
  gate: string[];
  media: string[];
  route_media: boolean;
  probe?: Probe;
}

export type TestStatus = "unlocked" | "blocked" | "unknown" | "error" | "untested";

export interface TestResult {
  id: string;
  name: string;
  status: TestStatus;
  millis?: number;
}

export interface Rules {
  version: number;
  services: Service[];
}

export interface Node {
  scheme: string;
  host: string;
  port: number;
}

export interface Credential {
  username: string;
  password: string;
  expires_at: number;
  nodes: Node[];
}

export interface Account {
  user_id: string;
  email: string;
  plan: "free" | "member";
  used_today_bytes: number;
  daily_cap_bytes: number | null;
  member_until?: number;
}

export interface AdOffer {
  available: boolean;
  left_today: number;
  reward_minutes: number;
}

export interface ReportOffer {
  available: boolean;
  reward_minutes: number;
}

/** One service's result as sent to the public totals. */
export interface ReportedResult {
  id: string;
  status: TestStatus;
  millis?: number;
}

export interface Referral {
  code: string;
  invited: number;
  rewarded: number;
  reward_days: number;
  earned_seconds: number;
  /** The address of the invite page; absent when the API does not know its own public address. */
  link?: string;
}

/** Membership time the account has earned: everything in total, and the newest entries. */
export interface Earned {
  total_seconds: number;
  entries: { reason: string; seconds: number; at: number }[];
}

/** One payment as its owner sees it. */
export interface Receipt {
  ref: string;
  plan: string;
  amount_cents: number;
  days: number;
  status: "paid" | "refunding" | "refunded";
  paid_at: number;
  refundable: boolean;
}

export interface Receipts {
  payments: Receipt[];
  /** How many days after paying a payment can be refunded. */
  refund_days: number;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
  ) {
    super(code);
  }
}

export function routedDomains(rules: Rules): string[] {
  return rules.services.flatMap((service) =>
    service.route_media ? [...service.gate, ...service.media] : service.gate,
  );
}
