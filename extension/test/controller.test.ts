import { beforeEach, describe, expect, it } from "vitest";
import { createController, type ControllerDeps, type State } from "../src/controller";
import { ApiError, type Account, type AdOffer, type Credential, type Earned, type Receipts, type Referral, type ReportedResult, type ReportOffer, type Rules } from "../src/types";

const rules: Rules = {
  version: 1,
  services: [
    { id: "bilibili", name: "B站", kind: "video", gate: ["bilibili.com"], media: ["bilivideo.com"], route_media: true },
    { id: "netease", name: "网易云音乐", kind: "audio", gate: ["music.163.com"], media: ["music.126.net"], route_media: false },
  ],
};

const account: Account = {
  user_id: "u1",
  email: "ada@example.com",
  plan: "free",
  used_today_bytes: 0,
  daily_cap_bytes: 1000,
};

const reportOffer: ReportOffer = { available: true, reward_minutes: 10 };
const receipts: Receipts = {
  refund_days: 7,
  payments: [{ ref: "pay-1", plan: "monthly", amount_cents: 399, days: 30, status: "paid", paid_at: 900, refundable: true }],
};
const earned: Earned = { total_seconds: 1800, entries: [{ reason: "ad", seconds: 1800, at: 900 }] };
const adOffer: AdOffer ={ available: true, left_today: 4, reward_minutes: 30 };
const referral: Referral = { code: "1-ABC123", invited: 1, rewarded: 0, reward_days: 7, earned_seconds: 0 };

function credential(expiresAt: number, password = "secret"): Credential {
  return {
    username: `u1.free.${expiresAt}`,
    password,
    expires_at: expiresAt,
    nodes: [{ scheme: "http", host: "127.0.0.1", port: 8080 }],
  };
}

const twoNodes = [
  { scheme: "https", host: "sh1.example.net", port: 443 },
  { scheme: "https", host: "gz1.example.net", port: 443 },
];

interface Fakes extends ControllerDeps {
  /** While set, the API call waits for it, so a test can run another operation in the middle of this one. */
  credentialGate?: Promise<void>;
  accountGate?: Promise<void>;
  nextAccount: Account;
  nextReferral: Referral | Error;
  nextAds: AdOffer | Error;
  nextReports: ReportOffer | Error;
  nextEarned: Earned | Error;
  nextPayments: Receipts | Error;
  nextRefundError?: Error;
  refunds: { session: string; ref: string }[];
  nextReportError?: Error;
  reportsSent: { session: string; viaNode: boolean; results: ReportedResult[] }[];
  nextAdUrl: string | Error;
  adStarts: string[];
  verifications: { email: string; code: string; invite: string }[];
  nextCheckout: string | Error;
  checkouts: { session: string; plan: string }[];
  openedTabs: string[];
  pingMillis: Record<string, number>;
  pac: string | null;
  /** What the browser answers when asked whether this extension controls the proxy setting. */
  proxyOwned: boolean;
  state: State | null;
  clock: number;
  nextCredential: Credential | Error;
  nextSession: string | Error;
  credentialSessions: string[];
  codesRequestedFor: string[];
  signedOut: string[];
}

function fakes(): Fakes {
  const f: Fakes = {
    pac: null,
    proxyOwned: true,
    state: null,
    clock: 1000,
    nextCredential: credential(1900),
    nextSession: "session-1",
    credentialSessions: [],
    codesRequestedFor: [],
    signedOut: [],
    api: {
      fetchRules: async () => rules,
      fetchCredential: async (session) => {
        f.credentialSessions.push(session);
        await f.credentialGate;
        if (f.nextCredential instanceof Error) throw f.nextCredential;
        return f.nextCredential;
      },
      fetchAccount: async () => {
        await f.accountGate;
        return f.nextAccount;
      },
      createCheckout: async (session, plan) => {
        if (f.nextCheckout instanceof Error) throw f.nextCheckout;
        f.checkouts.push({ session, plan });
        return f.nextCheckout;
      },
      requestCode: async (email) => {
        f.codesRequestedFor.push(email);
      },
      verifyCode: async (email, code, invite) => {
        f.verifications.push({ email, code, invite });
        if (f.nextSession instanceof Error) throw f.nextSession;
        return f.nextSession;
      },
      fetchReferral: async () => {
        if (f.nextReferral instanceof Error) throw f.nextReferral;
        return f.nextReferral;
      },
      fetchReportOffer: async () => {
        if (f.nextReports instanceof Error) throw f.nextReports;
        return f.nextReports;
      },
      sendReport: async (session, viaNode, results) => {
        if (f.nextReportError) throw f.nextReportError;
        f.reportsSent.push({ session, viaNode, results });
      },
      fetchAds: async () => {
        if (f.nextAds instanceof Error) throw f.nextAds;
        return f.nextAds;
      },
      fetchEarned: async () => {
        if (f.nextEarned instanceof Error) throw f.nextEarned;
        return f.nextEarned;
      },
      fetchPayments: async () => {
        if (f.nextPayments instanceof Error) throw f.nextPayments;
        return f.nextPayments;
      },
      refundPayment: async (session, ref) => {
        if (f.nextRefundError) throw f.nextRefundError;
        f.refunds.push({ session, ref });
      },
      startAd: async (session) => {
        if (f.nextAdUrl instanceof Error) throw f.nextAdUrl;
        f.adStarts.push(session);
        return f.nextAdUrl;
      },
      signOut: async (session) => {
        f.signedOut.push(session);
      },
    },
    proxy: {
      set: async (pac) => {
        f.pac = pac;
      },
      clear: async () => {
        f.pac = null;
      },
      owned: async () => f.proxyOwned,
    },
    store: {
      load: async () => f.state,
      save: async (state) => {
        f.state = state;
      },
    },
    now: () => f.clock,
    fetchText: async () => '{"country_code":44}',
    nowMillis: () => 5000,
    nextAccount: account,
    nextReferral: referral,
    verifications: [],
    nextAds: adOffer,
    nextReports: reportOffer,
    nextEarned: earned,
    nextPayments: receipts,
    refunds: [],
    reportsSent: [],
    nextAdUrl: "http://api.test/fake-ad?view=v1",
    adStarts: [],
    nextCheckout: "http://api.test/fake-pay?ref=abc",
    checkouts: [],
    openedTabs: [],
    openTab: async (url) => {
      f.openedTabs.push(url);
    },
    pingMillis: {},
    pingNode: async (node) => f.pingMillis[node.host] ?? 10,
  };
  return f;
}

const probedRules: Rules = {
  version: 2,
  services: [
    {
      ...rules.services[0],
      probe: { url: "https://api.bilibili.com/zone", unlocked: '"country_code":86\\b', blocked: '"country_code":\\d+' },
    },
    rules.services[1],
  ],
};

async function signedIn(f: Fakes) {
  const controller = createController(f);
  await controller.requestCode("ada@example.com");
  await controller.verifyCode("123456");
  return controller;
}

describe("controller", () => {
  let f: Fakes;
  beforeEach(() => {
    f = fakes();
  });

  describe("sign in", () => {
    it("asks the API to send a code and remembers the email", async () => {
      const state = await createController(f).requestCode("  Ada@Example.com ");

      expect(f.codesRequestedFor).toEqual(["ada@example.com"]);
      expect(state.pendingEmail).toBe("ada@example.com");
      expect(state.session).toBeUndefined();
    });

    it("stores the session and the account once the code is right", async () => {
      const controller = createController(f);
      await controller.requestCode("ada@example.com");

      const state = await controller.verifyCode("123456");

      expect(state.session).toBe("session-1");
      expect(state.account).toEqual(account);
      expect(state.pendingEmail).toBeUndefined();
      expect(state.error).toBeUndefined();
    });

    it("stays signed out and reports a wrong code", async () => {
      const controller = createController(f);
      await controller.requestCode("ada@example.com");
      f.nextSession = new ApiError(401, "wrong_code");

      const state = await controller.verifyCode("000000");

      expect(state.session).toBeUndefined();
      expect(state.error).toBe("wrong_code");
      expect(state.pendingEmail).toBe("ada@example.com");
    });

    it("signing out switches off, clears the proxy and ends the session on the server", async () => {
      const controller = await signedIn(f);
      await controller.enable();

      const state = await controller.signOut();

      expect(state.session).toBeUndefined();
      expect(state.account).toBeUndefined();
      expect(state.enabled).toBe(false);
      expect(f.pac).toBeNull();
      expect(f.signedOut).toEqual(["session-1"]);
    });
  });

  describe("selfTest", () => {
    beforeEach(() => {
      f.api.fetchRules = async () => probedRules;
    });

    it.each(["enable", "off-on", "sign-out"])("discards a probe spanning %s", async (change) => {
      const controller = await signedIn(f);
      if (change !== "enable") await controller.enable();
      let started!: () => void, release!: () => void;
      const seen = new Promise<void>((resolve) => { started = resolve; });
      const waiting = new Promise<void>((resolve) => { release = resolve; });
      f.fetchText = async () => { started(); await waiting; return '{}'; };
      const probe = controller.selfTest();
      await seen;
      if (change === "off-on") await controller.disable();
      if (change === "sign-out") await controller.signOut();
      else await controller.enable();
      release();
      expect((await probe).test).toBeUndefined();
      await controller.contributeResult();
      expect(f.reportsSent).toHaveLength(0);
    });

    it("keeps a valid result on a plan refresh with the same route", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      const before = await controller.selfTest();
      expect(before.test).toBeDefined();
      f.nextAccount = { ...account, plan: "member", daily_cap_bytes: null };
      const after = await controller.refreshAccount();
      expect(after.account?.plan).toBe("member");
      expect(after.test).toEqual(before.test);
    });

    it("ignores stale rule errors after switching off", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      let reject!: (err: Error) => void;
      const started = new Promise<void>((resolve) => {
        f.api.fetchRules = () => new Promise((_, fail) => { reject = fail; resolve(); });
      });
      const probe = controller.selfTest();
      await started;
      await controller.disable();
      reject(new Error("old failure"));
      expect((await probe).error).toBeUndefined();
    });

    it("runs without an account and says the result is for the direct connection", async () => {
      const state = await createController(f).selfTest();

      expect(state.test?.viaNode).toBe(false);
      expect(state.test?.at).toBe(1000);
      expect(state.test?.results).toEqual([
        { id: "bilibili", name: "B站", status: "blocked", millis: 0 },
        { id: "netease", name: "网易云音乐", status: "untested" },
      ]);
      expect(f.credentialSessions).toEqual([]);
    });

    it("says the result is through the node when switched on", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.fetchText = async () => '{"country_code":86}';

      const state = await controller.selfTest();

      expect(state.test?.viaNode).toBe(true);
      expect(state.test?.results[0].status).toBe("unlocked");
      expect(state.enabled).toBe(true);
    });

    it("reports a failure to load the rule list and keeps the old result", async () => {
      const controller = createController(f);
      await controller.selfTest();
      f.api.fetchRules = async () => {
        throw new Error("api down");
      };

      const state = await controller.selfTest();

      expect(state.error).toBe("api down");
      expect(state.test?.results).toHaveLength(2);
    });

    it("forgets the result when the route changes, so an old result is never shown for a new state", async () => {
      const controller = await signedIn(f);
      await controller.selfTest();

      const state = await controller.enable();

      expect(state.test).toBeUndefined();
    });
  });

  describe("enable", () => {
    it("refuses without a session and never asks for a credential", async () => {
      const state = await createController(f).enable();

      expect(state.enabled).toBe(false);
      expect(state.error).toBe("sign_in_required");
      expect(f.credentialSessions).toEqual([]);
      expect(f.pac).toBeNull();
    });

    it("installs a PAC for the routed domains using the user's session", async () => {
      const state = await (await signedIn(f)).enable();

      expect(state.enabled).toBe(true);
      expect(state.error).toBeUndefined();
      expect(state.domains).toEqual(["bilibili.com", "bilivideo.com", "music.163.com"]);
      expect(state.services.map((s) => s.name)).toEqual(["B站", "网易云音乐"]);
      expect(f.credentialSessions).toEqual(["session-1"]);
      expect(f.pac).toContain("PROXY 127.0.0.1:8080");
    });

    it("lists the fastest node first, with the others behind it for failover", async () => {
      f.nextCredential = { ...credential(1900), nodes: twoNodes };
      f.pingMillis = { "sh1.example.net": 300, "gz1.example.net": 80 };

      const state = await (await signedIn(f)).enable();

      expect(f.pac).toContain("HTTPS gz1.example.net:443; HTTPS sh1.example.net:443");
      expect(state.credential?.nodes.map((node) => node.host)).toEqual(["gz1.example.net", "sh1.example.net"]);
    });

    it("stays off and keeps the session when the daily allowance is used up", async () => {
      const controller = await signedIn(f);
      f.nextCredential = new ApiError(429, "daily_cap_reached");

      const state = await controller.enable();

      expect(state.enabled).toBe(false);
      expect(state.error).toBe("daily_cap_reached");
      expect(state.session).toBe("session-1");
      expect(f.pac).toBeNull();
    });

    it("signs the user out when the server no longer accepts the session", async () => {
      const controller = await signedIn(f);
      f.nextCredential = new ApiError(401, "sign_in_required");

      const state = await controller.enable();

      expect(state.enabled).toBe(false);
      expect(state.session).toBeUndefined();
      expect(state.error).toBe("sign_in_required");
    });

    it("reports a plain network failure without signing out", async () => {
      const controller = await signedIn(f);
      f.nextCredential = new Error("network down");

      const state = await controller.enable();

      expect(state.enabled).toBe(false);
      expect(state.error).toBe("network down");
      expect(state.session).toBe("session-1");
    });
  });

  describe("another extension holding the proxy setting", () => {
    it("stays off and says why when the routing script cannot be installed", async () => {
      const controller = await signedIn(f);
      f.proxy.set = async () => {
        throw new Error("proxy_taken");
      };

      const state = await controller.enable();

      expect(state.enabled).toBe(false);
      expect(state.error).toBe("proxy_taken");
      expect(state.session).toBe("session-1");
    });

    it("stays on when a change to the setting turns out to leave it with this extension", async () => {
      const controller = await signedIn(f);
      await controller.enable();

      const state = await controller.proxyLost();

      expect(state.enabled).toBe(true);
      expect(state.error).toBeUndefined();
      expect(f.pac).not.toBeNull();
    });

    it("switches off and says why when the setting is taken while the line is on", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.proxyOwned = false;

      const state = await controller.proxyLost();

      expect(state.enabled).toBe(false);
      expect(state.error).toBe("proxy_taken");
      expect(state.credential).toBeUndefined();
      expect(state.session).toBe("session-1");
    });

    it("labels a self test run after the setting was taken as direct, not through the line", async () => {
      f.api.fetchRules = async () => probedRules;
      const controller = await signedIn(f);
      await controller.enable();
      f.proxyOwned = false;
      await controller.proxyLost();

      const state = await controller.selfTest();

      expect(state.test?.viaNode).toBe(false);
    });

    it("switches off when a renewed routing script cannot be installed, though the credential still has time", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1800;
      f.proxy.set = async () => {
        throw new Error("proxy_taken");
      };

      await controller.tick();

      expect(f.state?.enabled).toBe(false);
      expect(f.state?.error).toBe("proxy_taken");
    });

    it("changes nothing when the setting changes while the line is off", async () => {
      const controller = await signedIn(f);

      const state = await controller.proxyLost();

      expect(state.enabled).toBe(false);
      expect(state.error).toBeUndefined();
    });
  });

  describe("disable", () => {
    it("clears the proxy, forgets the credential and stays signed in", async () => {
      const controller = await signedIn(f);
      await controller.enable();

      const state = await controller.disable();

      expect(state.enabled).toBe(false);
      expect(state.credential).toBeUndefined();
      expect(state.session).toBe("session-1");
      expect(f.pac).toBeNull();
    });
  });

  describe("tick", () => {
    it("does nothing while switched off", async () => {
      await (await signedIn(f)).tick();

      expect(f.credentialSessions).toEqual([]);
    });

    it("keeps a credential that is not close to expiry", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1900 - 121;

      await controller.tick();

      expect(f.credentialSessions).toHaveLength(1);
    });

    it("renews a credential inside the renewal margin", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1900 - 119;
      f.nextCredential = credential(2800, "fresh");

      await controller.tick();

      expect(f.state?.credential?.password).toBe("fresh");
    });

    it("measures the nodes again at renewal, so a node that slowed down moves back", async () => {
      f.nextCredential = { ...credential(1900), nodes: twoNodes };
      f.pingMillis = { "sh1.example.net": 80, "gz1.example.net": 300 };
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1900 - 119;
      f.nextCredential = { ...credential(2800, "fresh"), nodes: twoNodes };
      f.pingMillis = { "sh1.example.net": 900, "gz1.example.net": 300 };

      await controller.tick();

      expect(f.pac).toContain("HTTPS gz1.example.net:443; HTTPS sh1.example.net:443");
      expect(f.state?.credential?.nodes[0].host).toBe("gz1.example.net");
    });

    it("keeps running on the old credential when renewal fails before expiry", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1900 - 60;
      f.nextCredential = new Error("api down");

      await controller.tick();

      expect(f.state?.enabled).toBe(true);
      expect(f.pac).not.toBeNull();
    });

    it("switches off and clears the proxy when renewal fails after expiry", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1901;
      f.nextCredential = new Error("api down");

      await controller.tick();

      expect(f.state?.enabled).toBe(false);
      expect(f.state?.error).toBe("api down");
      expect(f.pac).toBeNull();
    });

    it("switches off at once when renewal says the daily allowance is used up", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1900 - 60;
      f.nextCredential = new ApiError(429, "daily_cap_reached");

      await controller.tick();

      expect(f.state?.enabled).toBe(false);
      expect(f.state?.error).toBe("daily_cap_reached");
      expect(f.pac).toBeNull();
    });
  });

  describe("coming back on after a failure that passes", () => {
    async function switchedOffByAFailedRenewal(failure: Error) {
      const controller = await signedIn(f);
      await controller.enable();
      f.clock = 1901;
      f.nextCredential = failure;
      await controller.tick();
      return controller;
    }

    it("switches the line back on at the next check once the API answers again", async () => {
      const controller = await switchedOffByAFailedRenewal(new Error("api down"));
      f.clock = 1960;
      f.nextCredential = credential(2860, "fresh");

      await controller.tick();

      expect(f.state?.enabled).toBe(true);
      expect(f.state?.error).toBeUndefined();
      expect(f.state?.credential?.password).toBe("fresh");
      expect(f.pac).not.toBeNull();
    });

    it("keeps trying while the API stays unreachable", async () => {
      const controller = await switchedOffByAFailedRenewal(new Error("api down"));
      await controller.tick();
      f.nextCredential = credential(2860, "fresh");

      await controller.tick();

      expect(f.state?.enabled).toBe(true);
    });

    it("comes back after a server error too", async () => {
      const controller = await switchedOffByAFailedRenewal(new ApiError(503, "http_503"));
      f.nextCredential = credential(2860, "fresh");

      await controller.tick();

      expect(f.state?.enabled).toBe(true);
    });

    it("comes back when switching on failed because the network was down", async () => {
      const controller = await signedIn(f);
      f.nextCredential = new Error("network down");
      await controller.enable();
      f.nextCredential = credential(1900);

      await controller.tick();

      expect(f.state?.enabled).toBe(true);
    });

    it("stays off when the user switched off after the failure", async () => {
      const controller = await switchedOffByAFailedRenewal(new Error("api down"));
      await controller.disable();
      f.nextCredential = credential(2860, "fresh");

      await controller.tick();

      expect(f.state?.enabled).toBe(false);
    });

    it("does not try again after the daily allowance ran out", async () => {
      const controller = await switchedOffByAFailedRenewal(new ApiError(429, "daily_cap_reached"));
      const asked = f.credentialSessions.length;

      await controller.tick();

      expect(f.credentialSessions).toHaveLength(asked);
      expect(f.state?.enabled).toBe(false);
    });

    it("does not try again after another extension took the proxy setting", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.proxyOwned = false;
      await controller.proxyLost();
      const asked = f.credentialSessions.length;

      await controller.tick();

      expect(f.credentialSessions).toHaveLength(asked);
    });

    it("does not come back for an account that signed out", async () => {
      const controller = await switchedOffByAFailedRenewal(new Error("api down"));
      await controller.signOut();
      f.nextCredential = credential(2860, "fresh");

      await controller.tick();

      expect(f.state?.enabled).toBe(false);
    });
  });

  describe("daily cap notice", () => {
    it.each([
      [999, 1000, undefined],
      [1000, 1000, "daily_cap_reached"],
      [1001, 1000, "daily_cap_reached"],
      [1000, null, undefined],
    ] as const)("after refresh with %s used and cap %s", async (used, cap, expected) => {
      const controller = await signedIn(f);
      f.nextCredential = new ApiError(429, "daily_cap_reached");
      await controller.enable();
      f.nextAccount = { ...account, plan: cap === null ? "member" : "free", daily_cap_bytes: cap, used_today_bytes: used };

      const state = await controller.refreshAccount();
      expect(state.error).toBe(expected);
      expect((await controller.current()).error).toBe(expected);
      expect(state.enabled).toBe(false);
      await controller.tick();
      expect((await controller.current()).enabled).toBe(false);
      expect(f.credentialSessions).toHaveLength(1);
    });

    it("keeps the notice if the account cannot be refreshed", async () => {
      const controller = await signedIn(f);
      f.nextCredential = new ApiError(429, "daily_cap_reached");
      await controller.enable();
      f.api.fetchAccount = async () => { throw new Error("offline"); };
      expect((await controller.refreshAccount()).error).toBe("daily_cap_reached");
    });

    it("does not clear an unrelated error on refresh", async () => {
      const controller = await signedIn(f);
      f.nextCheckout = new ApiError(503, "payments_unavailable");
      await controller.upgrade("monthly");
      expect((await controller.refreshAccount()).error).toBe("payments_unavailable");
    });
  });

  describe("upgrade", () => {
    it("asks for a checkout with the user's session and opens the pay page in a tab", async () => {
      const controller = await signedIn(f);

      const state = await controller.upgrade("monthly");

      expect(f.checkouts).toEqual([{ session: "session-1", plan: "monthly" }]);
      expect(f.openedTabs).toEqual(["http://api.test/fake-pay?ref=abc"]);
      expect(state.error).toBeUndefined();
    });

    it("opens nothing when signed out", async () => {
      const state = await createController(f).upgrade("monthly");

      expect(f.openedTabs).toEqual([]);
      expect(state.error).toBe("sign_in_required");
    });

    it("reports a checkout that could not be created and opens nothing", async () => {
      const controller = await signedIn(f);
      f.nextCheckout = new ApiError(503, "payments_unavailable");

      const state = await controller.upgrade("monthly");

      expect(f.openedTabs).toEqual([]);
      expect(state.error).toBe("payments_unavailable");
      expect(state.session).toBe("session-1");
    });

    it("fetches a member credential as soon as the account turns member, without waiting for renewal", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.nextAccount = { ...account, plan: "member", daily_cap_bytes: null };
      f.nextCredential = { ...credential(2800, "member-password"), username: "u1.member.2800" };

      const state = await controller.refreshAccount();

      expect(state.account?.plan).toBe("member");
      expect(state.credential?.password).toBe("member-password");
      expect(f.pac).not.toBeNull();
    });

    it("leaves the credential alone when the plan has not changed", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      f.nextCredential = credential(2800, "unwanted");

      const state = await controller.refreshAccount();

      expect(state.credential?.password).toBe("secret");
    });
  });

  describe("routeFailed", () => {
    const TUNNEL_REFUSED = "net::ERR_TUNNEL_CONNECTION_FAILED";

    async function switchedOnWithTwoNodes() {
      f.nextCredential = { ...credential(1900), nodes: twoNodes };
      f.pingMillis = { "sh1.example.net": 80, "gz1.example.net": 300 };
      const controller = await signedIn(f);
      await controller.enable();
      return controller;
    }

    it("moves a node that refused a listed site to the back of the chain", async () => {
      const controller = await switchedOnWithTwoNodes();

      await controller.routeFailed("www.bilibili.com", TUNNEL_REFUSED);

      expect(f.pac).toContain("HTTPS gz1.example.net:443; HTTPS sh1.example.net:443");
      expect(f.state?.credential?.nodes.map((node) => node.host)).toEqual(["gz1.example.net", "sh1.example.net"]);
    });

    it("leaves the chain alone for a site we do not route", async () => {
      const controller = await switchedOnWithTwoNodes();

      await controller.routeFailed("www.example.org", TUNNEL_REFUSED);

      expect(f.pac).toContain("HTTPS sh1.example.net:443; HTTPS gz1.example.net:443");
    });

    it("leaves the chain alone for a failure that is not the node refusing", async () => {
      const controller = await switchedOnWithTwoNodes();

      await controller.routeFailed("www.bilibili.com", "net::ERR_NAME_NOT_RESOLVED");

      expect(f.pac).toContain("HTTPS sh1.example.net:443; HTTPS gz1.example.net:443");
    });

    it("swaps once for a burst of failures, so one bad page does not spin the chain", async () => {
      const controller = await switchedOnWithTwoNodes();

      await controller.routeFailed("www.bilibili.com", TUNNEL_REFUSED);
      f.clock += 9;
      await controller.routeFailed("api.bilibili.com", TUNNEL_REFUSED);

      expect(f.state?.credential?.nodes[0].host).toBe("gz1.example.net");
    });

    it("swaps again when the next node refuses too, once the pause has passed", async () => {
      const controller = await switchedOnWithTwoNodes();

      await controller.routeFailed("www.bilibili.com", TUNNEL_REFUSED);
      f.clock += 11;
      await controller.routeFailed("www.bilibili.com", TUNNEL_REFUSED);

      expect(f.state?.credential?.nodes[0].host).toBe("sh1.example.net");
    });

    it("does nothing with a single node or when switched off", async () => {
      const single = await signedIn(f);
      await single.enable();
      const pacWithOneNode = f.pac;
      await single.routeFailed("www.bilibili.com", TUNNEL_REFUSED);
      expect(f.pac).toBe(pacWithOneNode);

      await single.disable();
      await single.routeFailed("www.bilibili.com", TUNNEL_REFUSED);
      expect(f.pac).toBeNull();
    });
  });

  describe("authFor", () => {
    it("answers a challenge from one of our nodes", async () => {
      const controller = await signedIn(f);
      await controller.enable();

      const answer = await controller.authFor({ host: "127.0.0.1", port: 8080 }, "req-1");

      expect(answer).toEqual({ username: "u1.free.1900", password: "secret" });
    });

    it("gives nothing to a proxy that is not one of our nodes", async () => {
      const controller = await signedIn(f);
      await controller.enable();

      expect(await controller.authFor({ host: "evil.example", port: 8080 }, "req-1")).toBeNull();
      expect(await controller.authFor({ host: "127.0.0.1", port: 9999 }, "req-2")).toBeNull();
    });

    it("gives nothing when switched off", async () => {
      const controller = await signedIn(f);

      expect(await controller.authFor({ host: "127.0.0.1", port: 8080 }, "req-1")).toBeNull();
    });

    it("does not answer the same request twice, so a rejected credential cannot loop", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      await controller.authFor({ host: "127.0.0.1", port: 8080 }, "req-1");

      expect(await controller.authFor({ host: "127.0.0.1", port: 8080 }, "req-1")).toBeNull();
    });
  });

  describe("invites", () => {
    it("sends the invite code typed at sign in along with the emailed code", async () => {
      const controller = createController(f);
      await controller.requestCode("ada@example.com", "  1-abc123 ");

      const state = await controller.verifyCode("123456");

      expect(f.verifications).toEqual([{ email: "ada@example.com", code: "123456", invite: "1-abc123" }]);
      expect(state.pendingInvite).toBeUndefined();
    });

    it("sends an empty invite code when none was typed", async () => {
      await signedIn(f);

      expect(f.verifications[0].invite).toBe("");
    });

    it("keeps the typed invite code when the emailed code was wrong, so a second try still carries it", async () => {
      const controller = createController(f);
      await controller.requestCode("ada@example.com", "1-ABC123");
      f.nextSession = new ApiError(401, "wrong_code");
      await controller.verifyCode("000000");
      f.nextSession = "session-1";

      await controller.verifyCode("123456");

      expect(f.verifications.map((attempt) => attempt.invite)).toEqual(["1-ABC123", "1-ABC123"]);
    });

    it("shows the account's own invite code and counts after sign in", async () => {
      const state = await (await signedIn(f)).current();

      expect(state.referral).toEqual(referral);
    });

    it("picks up new counts when the account is refreshed", async () => {
      const controller = await signedIn(f);
      f.nextReferral = { ...referral, invited: 3, rewarded: 2 };

      const state = await controller.refreshAccount();

      expect(state.referral?.invited).toBe(3);
      expect(state.referral?.rewarded).toBe(2);
    });

    it("signs in all the same when the invite code cannot be loaded", async () => {
      f.nextReferral = new Error("offline");

      const state = await (await signedIn(f)).current();

      expect(state.session).toBe("session-1");
      expect(state.referral).toBeUndefined();
      expect(state.error).toBeUndefined();
    });

    it("remembers a code seen on an invite page, ready for the sign in form", async () => {
      const controller = createController(f);

      await controller.rememberInvite("1-ABC123");

      expect((await controller.current()).pendingInvite).toBe("1-ABC123");
    });

    it("sends the remembered code at sign in when the form passes it back", async () => {
      const controller = createController(f);
      await controller.rememberInvite("1-ABC123");
      const remembered = (await controller.current()).pendingInvite ?? "";
      await controller.requestCode("ada@example.com", remembered);

      await controller.verifyCode("123456");

      expect(f.verifications[0].invite).toBe("1-ABC123");
    });

    it("ignores an invite page once signed in, since only a new account can be invited", async () => {
      const controller = await signedIn(f);

      await controller.rememberInvite("1-ABC123");

      expect((await controller.current()).pendingInvite).toBeUndefined();
    });

    it("forgets the invite code and counts on sign out", async () => {
      const controller = await signedIn(f);

      const state = await controller.signOut();

      expect(state.referral).toBeUndefined();
    });
  });

  describe("earning time by adding a test result to the public totals", () => {
    const test = {
      at: 1000,
      viaNode: true,
      results: [
        { id: "bilibili", name: "B站", status: "unlocked" as const, millis: 420 },
        { id: "netease", name: "网易云音乐", status: "blocked" as const, millis: 310 },
        { id: "qq-music", name: "QQ音乐", status: "untested" as const },
      ],
    };

    it.each([undefined, 0, 1001, 100])("rejects missing, future or expired measurements (%s)", async (at) => {
      const controller = await signedIn(f);
      f.state = { ...f.state!, test: { ...test, at: at! } };
      expect((await controller.contributeResult()).error).toBe("test_expired");
      expect(f.reportsSent).toEqual([]);
    });

    it("blocks the previous result throughout a pending and failed retry", async () => {
      const controller = await signedIn(f);
      f.state = { ...f.state!, test };
      let fail!: (error: Error) => void;
      f.api.fetchRules = () => new Promise((_, reject) => { fail = reject; });
      const retry = controller.selfTest();
      await controller.contributeResult();
      fail(new Error("offline"));
      await retry;
      await controller.contributeResult();
      expect(f.reportsSent).toEqual([]);
    });

    it("knows after sign in whether a report is on offer", async () => {
      const state = await (await signedIn(f)).current();

      expect(state.reports).toEqual(reportOffer);
    });

    it("sends the last test without the untested services, then shows the time earned and the offer used up", async () => {
      const controller = await signedIn(f);
      f.state = { ...f.state!, test };
      f.nextAccount = { ...account, plan: "member", daily_cap_bytes: null, member_until: 1600 };
      f.nextReports = { ...reportOffer, available: false };

      const state = await controller.contributeResult();

      expect(f.reportsSent).toEqual([
        {
          session: "session-1",
          viaNode: true,
          results: [
            { id: "bilibili", status: "unlocked", millis: 420 },
            { id: "netease", status: "blocked", millis: 310 },
          ],
        },
      ]);
      expect(state.account?.plan).toBe("member");
      expect(state.reports?.available).toBe(false);
      expect(state.error).toBeUndefined();
    });

    it("sends nothing when no test has been run", async () => {
      const controller = await signedIn(f);

      await controller.contributeResult();

      expect(f.reportsSent).toEqual([]);
    });

    it("asks for sign in when there is no session", async () => {
      f.state = { enabled: false, domains: [], services: [], test };

      const state = await createController(f).contributeResult();

      expect(f.reportsSent).toEqual([]);
      expect(state.error).toBe("sign_in_required");
    });

    it("says why when the API refuses the report", async () => {
      const controller = await signedIn(f);
      f.state = { ...f.state!, test };
      f.nextReportError = new ApiError(400, "invalid_report");

      const state = await controller.contributeResult();

      expect(state.error).toBe("invalid_report");
    });
  });

  describe("two operations at once", () => {
    function gate(): { held: Promise<void>; open: () => void } {
      let open = () => {};
      const held = new Promise<void>((resolve) => {
        open = resolve;
      });
      return { held, open };
    }

    const untilWaiting = () => new Promise((resolve) => setTimeout(resolve, 0));

    it.each(["fetchReferral", "fetchAds", "fetchReportOffer", "fetchEarned", "fetchPayments"] as const)(
      "disconnect completes before %s returns", async (key) => {
        const controller = await signedIn(f);
        await controller.enable();
        const { held, open } = gate();
        const read = f.api[key];
        Object.assign(f.api, { [key]: async (session: string) => { await held; return read(session); } });
        const refresh = controller.refreshAccount();
        await untilWaiting();
        const stop = controller.disable();
        await untilWaiting();
        const offBeforeRelease = f.pac === null && !f.state?.enabled;
        open();
        await Promise.all([stop, refresh]);
        expect(offBeforeRelease).toBe(true);
        expect((await controller.current()).enabled).toBe(false);
      },
    );

    it("lets disconnect win during a plan change even before the credential arrives", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      const { held, open } = gate();
      f.nextAccount = { ...account, plan: "member", member_until: 5000 };
      f.credentialGate = held;
      const refresh = controller.refreshAccount();
      await untilWaiting();
      expect(f.credentialSessions).toHaveLength(2);
      const stop = controller.disable();
      await untilWaiting();
      const off = f.pac === null;
      open();
      await Promise.all([stop, refresh]);
      expect(off).toBe(true);
      expect(f.state?.enabled).toBe(false);
      expect(f.state?.account?.plan).toBe("member");
    });

    it("keeps a newer connection when a previous plan refresh finally completes", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      const { held, open } = gate();
      f.nextAccount = { ...account, plan: "member", member_until: 5000 };
      f.api.fetchCredential = async () => { await held; return credential(2100, "earlier"); };
      const refresh = controller.refreshAccount();
      await untilWaiting();
      await controller.disable();
      f.api.fetchCredential = async () => credential(2500, "newer");
      await controller.enable();
      open();
      await refresh;
      expect(f.state?.credential?.expires_at).toBe(2500);
      expect(f.state?.account?.plan).toBe("member");
    });

    it("discards older reads across a newer refresh and sign-out", async () => {
      const controller = await signedIn(f);
      const { held, open } = gate();
      const original = f.api.fetchAccount;
      f.api.fetchAccount = async () => { await held; return account; };
      const old = controller.refreshAccount();
      await untilWaiting();
      f.api.fetchAccount = original;
      f.nextAccount = { ...account, used_today_bytes: 99 };
      const newer = controller.refreshAccount();
      await untilWaiting();
      expect(f.state?.account?.used_today_bytes).toBe(99);
      open();
      await old;
      await newer;
      expect(f.state?.account?.used_today_bytes).toBe(99);

      const late = gate();
      f.accountGate = late.held;
      const pending = controller.refreshAccount();
      await untilWaiting();
      await controller.signOut();
      late.open();
      await pending;
      expect(f.state?.account).toBeUndefined();
    });

    async function switchedOnNearExpiry() {
      const controller = await signedIn(f);
      f.nextCredential = credential(1100);
      await controller.enable();
      f.nextCredential = credential(2900, "renewed");
      return controller;
    }

    it("stays signed out when the user signs out while a renewal is waiting for the API", async () => {
      const controller = await switchedOnNearExpiry();
      const { held, open } = gate();
      f.credentialGate = held;

      const renewal = controller.tick();
      await untilWaiting();
      const signOut = controller.signOut();
      open();
      await Promise.all([renewal, signOut]);

      const state = await controller.current();
      expect(state.session).toBeUndefined();
      expect(state.enabled).toBe(false);
      expect(f.pac).toBeNull();
    });

    it("stays off when the user switches off while a renewal is waiting for the API", async () => {
      const controller = await switchedOnNearExpiry();
      const { held, open } = gate();
      f.credentialGate = held;

      const renewal = controller.tick();
      await untilWaiting();
      const off = controller.disable();
      open();
      await Promise.all([renewal, off]);

      expect((await controller.current()).enabled).toBe(false);
      expect(f.pac).toBeNull();
    });

    it("stays off when the user switches off while switching on is still waiting", async () => {
      const controller = await signedIn(f);
      const { held, open } = gate();
      f.credentialGate = held;

      const on = controller.enable();
      await untilWaiting();
      const off = controller.disable();
      open();
      await Promise.all([on, off]);

      expect((await controller.current()).enabled).toBe(false);
      expect(f.pac).toBeNull();
    });

    it("keeps the line on, with its credential, when the popup refreshes while switching on", async () => {
      const controller = await signedIn(f);
      const { held, open } = gate();
      f.accountGate = held;

      const refresh = controller.refreshAccount();
      await untilWaiting();
      f.accountGate = undefined;
      const on = controller.enable();
      await untilWaiting();
      open();
      await Promise.all([refresh, on]);

      const state = await controller.current();
      expect(state.enabled).toBe(true);
      expect(state.credential).toBeDefined();
      expect(f.pac).not.toBeNull();
    });

    it("keeps the renewed credential when the popup refreshes during a renewal", async () => {
      const controller = await switchedOnNearExpiry();
      const { held, open } = gate();
      f.accountGate = held;

      const refresh = controller.refreshAccount();
      await untilWaiting();
      const renewal = controller.tick();
      await untilWaiting();
      open();
      await Promise.all([refresh, renewal]);

      expect((await controller.current()).credential?.password).toBe("renewed");
    });

    it("carries on with the next operation after one fails", async () => {
      const controller = await signedIn(f);
      f.nextCredential = new Error("offline");

      await controller.enable();
      f.nextCredential = credential(1900);
      const state = await controller.enable();

      expect(state.enabled).toBe(true);
    });
  });

  describe("receipts and refunds", () => {
    const member: Account = { ...account, plan: "member", daily_cap_bytes: null, member_until: 5000 };
    const refunded: Receipts = { ...receipts, payments: [{ ...receipts.payments[0], status: "refunded", refundable: false }] };

    it("accepts a server-approved receipt with a clock five seconds behind", async () => {
      f.nextPayments = { ...receipts, payments: [{ ...receipts.payments[0], paid_at: f.clock + 5 }] };
      const controller = await signedIn(f);
      await controller.refund("pay-1");
      expect(f.refunds).toEqual([{ session: "session-1", ref: "pay-1" }]);
    });

    it("does not submit a cached refund after a payment lookup failure or window expiry", async () => {
      const controller = await signedIn(f);
      f.nextPayments = new Error("offline");
      await controller.refreshAccount();
      await controller.refund("pay-1");
      f.nextPayments = receipts;
      await controller.refreshAccount();
      f.clock += 9 * 86400;
      expect((await controller.refund("pay-1")).error).toBe("not_refundable");
      expect(f.refunds).toEqual([]);
    });

    it("knows the account's payments after sign in", async () => {
      const state = await (await signedIn(f)).current();

      expect(state.payments).toEqual(receipts);
    });

    it("does not stop sign in when the payments cannot be read", async () => {
      f.nextPayments = new Error("offline");

      const state = await (await signedIn(f)).current();

      expect(state.session).toBe("session-1");
      expect(state.payments).toBeUndefined();
    });

    it("asks for the refund of that payment, then shows the account and the receipt as they are now", async () => {
      f.nextAccount = member;
      const controller = await signedIn(f);
      f.nextAccount = account;
      f.nextPayments = refunded;

      const state = await controller.refund("pay-1");

      expect(f.refunds).toEqual([{ session: "session-1", ref: "pay-1" }]);
      expect(state.account?.plan).toBe("free");
      expect(state.payments).toEqual(refunded);
      expect(state.error).toBeUndefined();
    });

    it("takes a new credential when the refund ends the membership while the line is on", async () => {
      f.nextAccount = member;
      const controller = await signedIn(f);
      await controller.enable();
      f.nextAccount = account;
      f.nextPayments = refunded;
      f.nextCredential = credential(2900, "free-again");

      const state = await controller.refund("pay-1");

      expect(state.account).toEqual(account);
      expect(state.payments).toEqual(refunded);
      expect(state.enabled).toBe(true);
      expect(state.error).toBeUndefined();
      expect(state.credential?.password).toBe("free-again");
      expect(f.pac).not.toBeNull();
      expect(f.refunds).toHaveLength(1);
    });

    it("keeps the refund and switches off when the free plan is already at its cap", async () => {
      f.nextAccount = member;
      const controller = await signedIn(f);
      await controller.enable();
      const capped = { ...account, used_today_bytes: 1000 };
      f.nextAccount = capped;
      f.nextPayments = refunded;
      f.nextCredential = new ApiError(429, "daily_cap_reached");

      const state = await controller.refund("pay-1");

      expect(state.account).toEqual(capped);
      expect(state.payments).toEqual(refunded);
      expect(state.session).toBe("session-1");
      expect(state.enabled).toBe(false);
      expect(state.wanted).toBe(false);
      expect(state.credential).toBeUndefined();
      expect(state.error).toBe("daily_cap_reached");
      expect(f.pac).toBeNull();
      await controller.tick();
      expect(await controller.current()).toEqual(state);
      expect(f.refunds).toEqual([{ session: "session-1", ref: "pay-1" }]);
    });

    it("says why when the refund is refused, and changes nothing", async () => {
      f.nextAccount = member;
      const controller = await signedIn(f);
      f.nextRefundError = new ApiError(409, "not_refundable");

      const state = await controller.refund("pay-1");

      expect(state.error).toBe("not_refundable");
      expect(state.account?.plan).toBe("member");
    });

    it("asks for sign in when there is no session", async () => {
      const state = await createController(f).refund("pay-1");

      expect(f.refunds).toEqual([]);
      expect(state.error).toBe("sign_in_required");
    });
  });

  describe("the list of time earned", () => {
    it("is known after sign in", async () => {
      const state = await (await signedIn(f)).current();

      expect(state.earned).toEqual(earned);
    });

    it("does not stop sign in when it cannot be read", async () => {
      f.nextEarned = new Error("offline");

      const state = await (await signedIn(f)).current();

      expect(state.session).toBe("session-1");
      expect(state.earned).toBeUndefined();
    });

    it("shows a new entry after an ad was watched", async () => {
      const controller = await signedIn(f);
      const afterAd: Earned = { total_seconds: 3600, entries: [earned.entries[0], earned.entries[0]] };
      f.nextEarned = afterAd;

      const state = await controller.refreshAccount();

      expect(state.earned).toEqual(afterAd);
    });

    it("is forgotten on sign out", async () => {
      const controller = await signedIn(f);

      const state = await controller.signOut();

      expect(state.earned).toBeUndefined();
    });
  });

  describe("earning time by watching an ad", () => {
    it("knows after sign in whether an ad is on offer", async () => {
      const state = await (await signedIn(f)).current();

      expect(state.ads).toEqual(adOffer);
    });

    it("picks up the new count when the account is refreshed", async () => {
      const controller = await signedIn(f);
      f.nextAds = { ...adOffer, left_today: 3 };

      const state = await controller.refreshAccount();

      expect(state.ads?.left_today).toBe(3);
    });

    it("signs in all the same when the offer cannot be loaded", async () => {
      f.nextAds = new Error("offline");

      const state = await (await signedIn(f)).current();

      expect(state.session).toBe("session-1");
      expect(state.ads).toBeUndefined();
    });

    it("opens the page the API names when the user chooses to watch", async () => {
      const controller = await signedIn(f);

      const state = await controller.watchAd();

      expect(f.adStarts).toEqual(["session-1"]);
      expect(f.openedTabs).toEqual(["http://api.test/fake-ad?view=v1"]);
      expect(state.error).toBeUndefined();
    });

    it("opens nothing and says why when the day's ads are used up", async () => {
      const controller = await signedIn(f);
      f.nextAdUrl = new ApiError(429, "ad_limit_reached");

      const state = await controller.watchAd();

      expect(f.openedTabs).toEqual([]);
      expect(state.error).toBe("ad_limit_reached");
    });

    it("asks for sign in when there is no session", async () => {
      const state = await createController(f).watchAd();

      expect(f.adStarts).toEqual([]);
      expect(state.error).toBe("sign_in_required");
    });
  });

  describe("an action the server answers with a rejected session", () => {
    const rejected = () => new ApiError(401, "sign_in_required");
    const actions: [string, (f: Fakes) => void, (c: ReturnType<typeof createController>) => Promise<State>][] = [
      ["upgrade", (f) => (f.nextCheckout = rejected()), (c) => c.upgrade("monthly")],
      ["refund", (f) => (f.nextRefundError = rejected()), (c) => c.refund("pay-1")],
      ["contributeResult", (f) => (f.nextReportError = rejected()), (c) => c.contributeResult()],
      ["watchAd", (f) => (f.nextAdUrl = rejected()), (c) => c.watchAd()],
      ["refreshAccount", (f) => (f.accountGate = Promise.reject(rejected())), (c) => c.refreshAccount()],
    ];

    it.each(actions)("%s switches off and forgets the account and every way to earn", async (_name, arrange, act) => {
      const controller = await signedIn(f);
      await controller.enable();
      await controller.selfTest();
      arrange(f);

      const state = await act(controller);

      expect(f.pac).toBeNull();
      expect(state).toMatchObject({ enabled: false, wanted: false, error: "sign_in_required" });
      expect(state.credential).toBeUndefined();
      expect(state.test).toBeUndefined();
      for (const key of ["session", "account", "referral", "ads", "reports", "earned", "payments"] as const) {
        expect(state[key]).toBeUndefined();
      }
    });
  });

  describe("refreshAccount", () => {
    it("tracks account and receipt errors independently and clears them on recovery", async () => {
      const controller = await signedIn(f);
      f.api.fetchAccount = async () => { throw new Error("offline"); };
      f.nextPayments = new Error("offline");
      expect((await controller.refreshAccount()).unavailable).toMatchObject({ account: true, payments: true });
      f.api.fetchAccount = async () => account;
      expect((await controller.refreshAccount()).unavailable).toMatchObject({ account: false, payments: true });
      f.nextPayments = receipts;
      expect((await controller.refreshAccount()).unavailable?.payments).toBe(false);
    });

    it("keeps each way to earn it could not read again", async () => {
      const controller = await signedIn(f);
      const failed = new Error("offline");
      f.nextReferral = failed;
      f.nextAds = failed;
      f.nextReports = failed;
      f.nextEarned = failed;
      f.nextPayments = failed;
      f.nextAccount = { ...account, used_today_bytes: 500 };

      const state = await controller.refreshAccount();

      expect(state.account?.used_today_bytes).toBe(500);
      expect(state).toMatchObject({ referral, ads: adOffer, reports: reportOffer, earned, payments: receipts });
    });

    it("leaves the state as it was when the account cannot be read for a reason that may pass", async () => {
      const controller = await signedIn(f);
      await controller.enable();
      const before = f.state;
      f.accountGate = Promise.reject(new Error("offline"));

      const state = await controller.refreshAccount();

      expect(state).toEqual({ ...before, unavailable: { ...before?.unavailable, account: true } });
      expect(f.state).toEqual(state);
    });
  });
});
