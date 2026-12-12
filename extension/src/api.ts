import { ApiError, type Account, type AdOffer, type Credential, type Earned, type Receipts, type Referral, type ReportedResult, type ReportOffer, type Rules } from "./types";

// Local guitu-api. Replaced by the real API origin at release.
export const API_ORIGIN = "http://127.0.0.1:8787";
export const API_BASE = `${API_ORIGIN}/v1`;
const API_TIMEOUT_MILLIS = 15_000;

async function request<T>(method: "GET" | "POST", path: string, options: { session?: string; body?: unknown } = {}): Promise<T> {
  const headers: Record<string, string> = {};
  if (options.session) headers.Authorization = `Bearer ${options.session}`;
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  const response = await fetch(`${API_BASE}${path}`, {
    method,
    headers,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    // Operations run one at a time, so a call that never answers would hold up switching off and signing out.
    signal: AbortSignal.timeout(API_TIMEOUT_MILLIS),
  });
  if (!response.ok) {
    const payload = (await response.json().catch(() => ({}))) as { error?: string };
    throw new ApiError(response.status, payload.error ?? `http_${response.status}`);
  }
  return (response.status === 204 ? undefined : await response.json()) as T;
}

export const api = {
  fetchRules: () => request<Rules>("GET", "/rules"),
  fetchCredential: (session: string) => request<Credential>("POST", "/credentials", { session }),
  fetchAccount: (session: string) => request<Account>("GET", "/me", { session }),
  createCheckout: async (session: string, plan: string) =>
    (await request<{ url: string }>("POST", "/checkout", { session, body: { plan } })).url,
  requestCode: (email: string) => request<void>("POST", "/auth/code", { body: { email } }),
  verifyCode: async (email: string, code: string, invite: string) =>
    (await request<{ session: string }>("POST", "/auth/verify", { body: { email, code, invite } })).session,
  fetchReferral: (session: string) => request<Referral>("GET", "/referral", { session }),
  fetchReportOffer: (session: string) => request<ReportOffer>("GET", "/reports", { session }),
  sendReport: async (session: string, viaNode: boolean, results: ReportedResult[]) => {
    await request<unknown>("POST", "/reports", { session, body: { via_node: viaNode, results } });
  },
  fetchAds: (session: string) => request<AdOffer>("GET", "/ads", { session }),
  fetchEarned: (session: string) => request<Earned>("GET", "/earned", { session }),
  fetchPayments: (session: string) => request<Receipts>("GET", "/payments", { session }),
  refundPayment: async (session: string, ref: string) => {
    await request<unknown>("POST", "/payments/refund", { session, body: { ref } });
  },
  startAd: async (session: string) => (await request<{ url: string }>("POST", "/ads/start", { session })).url,
  signOut: (session: string) => request<void>("POST", "/auth/signout", { session }),
};
