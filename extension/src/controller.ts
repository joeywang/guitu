import { refundableRef } from "./receipts";
import { buildPac } from "./pac";
import { isFresh, runSelfTest } from "./selftest";
import { orderNodes } from "./nodes";
import { PROXY_TAKEN } from "./proxysetting";
import {
  ApiError,
  routedDomains,
  type Account,
  type AdOffer,
  type Credential,
  type Earned,
  type Node,
  type Receipts,
  type Referral,
  type ReportedResult,
  type ReportOffer,
  type Rules,
  type TestResult,
} from "./types";

export const RENEW_MARGIN_SECONDS = 120;
const REMEMBERED_REQUESTS = 200;
export const ROTATE_PAUSE_SECONDS = 10;
const TUNNEL_REFUSED = "net::ERR_TUNNEL_CONNECTION_FAILED";

function isRouted(host: string, domains: string[]): boolean {
  const name = host.toLowerCase();
  return domains.some((domain) => name === domain || name.endsWith(`.${domain}`));
}

export interface State {
  enabled: boolean;
  domains: string[];
  services: { id: string; name: string; kind: string }[];
  credential?: Credential;
  session?: string;
  account?: Account;
  loading?: Section[];
  unavailable?: Partial<Record<Section, boolean>>;
  pendingEmail?: string;
  /** A friend's invite code typed at sign in; the server uses it only when the account is new. */
  pendingInvite?: string;
  referral?: Referral;
  ads?: AdOffer;
  reports?: ReportOffer;
  earned?: Earned;
  payments?: Receipts;
  /** The line went off through a failure that may pass, and is switched back on at the next check. */
  wanted?: boolean;
  /** The last self test. `viaNode` says whether it ran through the node or on the direct connection. */
  test?: { retry?: "pending" | "failed"; at: number; viaNode: boolean; results: TestResult[] };
  /** An API error code such as `daily_cap_reached`, or a plain failure message. */
  error?: string;
}

export interface ControllerDeps {
  api: {
    fetchRules(): Promise<Rules>;
    fetchCredential(session: string): Promise<Credential>;
    fetchAccount(session: string): Promise<Account>;
    /** Resolves with the address of the page where the user pays. */
    createCheckout(session: string, plan: string): Promise<string>;
    requestCode(email: string): Promise<void>;
    verifyCode(email: string, code: string, invite: string): Promise<string>;
    fetchReferral(session: string): Promise<Referral>;
    fetchReportOffer(session: string): Promise<ReportOffer>;
    sendReport(session: string, viaNode: boolean, results: ReportedResult[]): Promise<void>;
    fetchAds(session: string): Promise<AdOffer>;
    fetchEarned(session: string): Promise<Earned>;
    fetchPayments(session: string): Promise<Receipts>;
    refundPayment(session: string, ref: string): Promise<void>;
    /** Resolves with the address of the page where the user watches the ad. */
    startAd(session: string): Promise<string>;
    signOut(session: string): Promise<void>;
  };
  proxy: {
    set(pac: string): Promise<void>;
    clear(): Promise<void>;
    /** Resolves with whether this extension controls the browser's proxy setting right now. */
    owned(): Promise<boolean>;
  };
  store: {
    load(): Promise<State | null>;
    save(state: State): Promise<void>;
  };
  now(): number;
  fetchText(url: string): Promise<string>;
  nowMillis(): number;
  /** Resolves with the milliseconds a node took to answer; rejects when it did not. */
  pingNode(node: Node): Promise<number>;
  openTab(url: string): Promise<void>;
}

const OFF: State = { enabled: false, domains: [], services: [] };

const WAYS_TO_EARN = ["referral", "ads", "reports", "earned", "payments"] as const;
export const SECTIONS = ["account", ...WAYS_TO_EARN] as const;
export type Section = (typeof SECTIONS)[number];
type WaysToEarn = Pick<State, (typeof WAYS_TO_EARN)[number]>;

function nothingToEarn(): WaysToEarn {
  return Object.fromEntries(WAYS_TO_EARN.map((key) => [key, undefined])) as WaysToEarn;
}

function errorCode(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function sessionRejected(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

function allowanceUsedUp(error: unknown): boolean {
  return error instanceof ApiError && error.code === "daily_cap_reached";
}

function proxyTaken(error: unknown): boolean {
  return error instanceof Error && error.message === PROXY_TAKEN;
}

/** A network failure or a server error may be gone a minute later; a refusal will not be. */
function mayPass(error: unknown): boolean {
  if (proxyTaken(error)) return false;
  return !(error instanceof ApiError) || error.status >= 500;
}

export function createController(deps: ControllerDeps) {
  const answeredRequests = new Set<string>();
  let lastOperation: Promise<unknown> = Promise.resolve();

  /**
   * Every operation reads the one stored state, waits on the network and writes the state back, so two at once
   * would overwrite each other. Each one therefore starts only when the one before it has finished.
   */
  function oneAtATime<T>(operation: () => Promise<T>): Promise<T> {
    const result = lastOperation.then(operation, operation);
    lastOperation = result.catch(() => undefined);
    return result;
  }

  function inTurn<Arguments extends unknown[], T>(operation: (...args: Arguments) => Promise<T>) {
    return (...args: Arguments) => oneAtATime(() => operation(...args));
  }

  async function current(): Promise<State> {
    return (await deps.store.load()) ?? OFF;
  }

  // Serialize revision changes with state writes, but never hold the queue during a probe.
  let routeRevision = 0;
  let credentialRevision = 0;
  async function saveRoute(state: State): Promise<State> {
    routeRevision++;
    return save({ ...state, test: undefined });
  }

  async function save(state: State): Promise<State> {
    await deps.store.save(state);
    return state;
  }

  async function renewRoute(state: State, credential: Credential): Promise<State> {
    const pac = buildPac(state.domains, credential.nodes);
    const unchanged = state.credential && pac === buildPac(state.domains, state.credential.nodes);
    await deps.proxy.set(pac);
    credentialRevision++;
    const next = { ...state, credential };
    return unchanged ? save(next) : saveRoute(next);
  }

  async function fetchCredential(session: string): Promise<Credential> {
    const credential = await deps.api.fetchCredential(session);
    return { ...credential, nodes: await orderNodes(credential.nodes, deps.pingNode) };
  }

  async function switchOff(error?: unknown, wanted = false, refreshed?: State): Promise<State> {
    await deps.proxy.clear();
    const previous = refreshed ?? await current();
    const state: State = { ...previous, enabled: false, wanted, domains: [], credential: undefined, test: undefined };
    state.error = error === undefined ? undefined : errorCode(error);
    if (sessionRejected(error)) Object.assign(state, { session: undefined, account: undefined, loading: undefined, unavailable: undefined, ...nothingToEarn() });
    return saveRoute(state);
  }

  function askToSignIn(state: State): Promise<State> {
    return save({ ...state, error: "sign_in_required" });
  }

  /** A rejected session signs out; any other failure is shown and changes nothing else. */
  function showFailure(state: State, error: unknown): Promise<State> {
    return sessionRejected(error) ? switchOff(error) : save({ ...state, error: errorCode(error) });
  }

  async function requestCode(rawEmail: string, rawInvite = ""): Promise<State> {
    const email = rawEmail.trim().toLowerCase();
    const state = await current();
    try {
      await deps.api.requestCode(email);
      return save({ ...state, pendingEmail: email, pendingInvite: rawInvite.trim() || undefined, error: undefined });
    } catch (error) {
      return save({ ...state, error: errorCode(error) });
    }
  }

  /** The ways to earn time are a side panel; failing to load them must not fail what the user asked for. */
  let generation = 0;

  async function fetchWaysToEarn(session: string): Promise<WaysToEarn> {
    const [referral, ads, reports, earned, payments] = await Promise.all([
      deps.api.fetchReferral(session).catch(() => undefined),
      deps.api.fetchAds(session).catch(() => undefined),
      deps.api.fetchReportOffer(session).catch(() => undefined),
      deps.api.fetchEarned(session).catch(() => undefined),
      deps.api.fetchPayments(session).catch(() => undefined),
    ]);
    return { referral, ads, reports, earned, payments };
  }

  async function changeEmail(): Promise<State> {
    const state = await current();
    if (state.session || !state.pendingEmail) return state;
    return save({ ...state, pendingEmail: undefined, error: undefined });
  }

  async function verifyCode(code: string): Promise<State> {
    const state = await current();
    if (!state.pendingEmail) return askToSignIn(state);
    try {
      const session = await deps.api.verifyCode(state.pendingEmail, code.trim(), state.pendingInvite ?? "");
      const account = await deps.api.fetchAccount(session);
      generation++;
      const earn = await fetchWaysToEarn(session);
      const unavailable = { account: false, ...Object.fromEntries(WAYS_TO_EARN.map((key) => [key, !earn[key]])) };
      return saveRoute({ ...state, session, account, ...earn, unavailable, loading: [], pendingEmail: undefined, pendingInvite: undefined, error: undefined });
    } catch (error) {
      return save({ ...state, error: errorCode(error) });
    }
  }

  async function signOut(): Promise<State> {
    const { session } = await current();
    generation++;
    await deps.proxy.clear();
    if (session) await deps.api.signOut(session).catch(() => undefined);
    return saveRoute({ ...OFF });
  }

  // Only snapshots and commits hold the queue. Never write back a pre-request route or session.
  async function refreshAccount(): Promise<State> {
    const { session, revision } = await oneAtATime(async () => {
      const state = await current();
      if (state.session) await save({ ...state, loading: [...SECTIONS] });
      return { session: state.session, revision: ++generation };
    });
    if (!session) return current();
    const reads = {
      account: deps.api.fetchAccount, referral: deps.api.fetchReferral, ads: deps.api.fetchAds,
      reports: deps.api.fetchReportOffer, earned: deps.api.fetchEarned, payments: deps.api.fetchPayments,
    };
    await Promise.all(SECTIONS.map(async (key) => {
      let failure: unknown;
      const value = await reads[key](session).catch((error) => { failure = error; return undefined; });
      // A plan transition may require a new credential. Re-read the route after that request,
      // so switching off during the request cannot reinstall the proxy.
      const commit = async (renewal?: { startedAt: number; credential?: Credential; error?: unknown }) => {
        const state = await current();
        if (revision !== generation || state.session !== session) return;
        if (sessionRejected(failure)) return switchOff(failure);
        const next = {
          ...state,
          loading: state.loading?.filter((section) => section !== key),
          unavailable: { ...state.unavailable, [key]: !value },
        };
        if (!value) return save(next);
        if (key !== "account") return save({ ...next, [key]: value });
        const account = value as Account;
        const refreshed = { ...next, account };
        const hasAllowance = account.daily_cap_bytes === null || account.used_today_bytes < account.daily_cap_bytes;
        if (hasAllowance && refreshed.error === "daily_cap_reached") refreshed.error = undefined;
        if (!state.enabled || !state.account || state.account.plan === account.plan) return save(refreshed);
        if (!renewal) return credentialRevision;
        if (renewal.startedAt !== credentialRevision) return save(refreshed);
        if (renewal.credential) {
          try {
            return await renewRoute(refreshed, renewal.credential);
          } catch (error) {
            return showFailure({ ...next, unavailable: { ...next.unavailable, account: true } }, error);
          }
        }
        if (allowanceUsedUp(renewal.error)) return switchOff(renewal.error, false, refreshed);
        if (sessionRejected(renewal.error)) return switchOff(renewal.error);
        return save({ ...next, unavailable: { ...next.unavailable, account: true } });
      };
      const startedAt = await oneAtATime(() => commit());
      if (typeof startedAt === "number") {
        const renewal = await fetchCredential(session).then((credential) => ({ credential }), (error) => ({ error }));
        await oneAtATime(() => commit({ ...renewal, startedAt }));
      }
    }));
    return current();
  }

  // Release the mutation queue before reading the updated account and optional panels.
  function withRefresh<Args extends unknown[]>(operation: (...args: Args) => Promise<State | undefined>) {
    return async (...args: Args) => (await oneAtATime(() => operation(...args))) ?? refreshAccount();
  }

  async function upgrade(plan: string): Promise<State> {
    const state = await current();
    if (!state.session) return askToSignIn(state);
    try {
      await deps.openTab(await deps.api.createCheckout(state.session, plan));
      return save({ ...state, error: undefined });
    } catch (error) {
      return showFailure(state, error);
    }
  }

  async function refund(ref: string): Promise<State | undefined> {
    const state = await current();
    if (!state.session) return askToSignIn(state);
    if (state.loading?.includes("payments") || state.unavailable?.payments !== false) {
      return save({ ...state, error: "payments_unavailable" });
    }
    if (refundableRef(state.payments, deps.now()) !== ref) return save({ ...state, error: "not_refundable" });
    try {
      await deps.api.refundPayment(state.session, ref);
      await save({ ...state, error: undefined, unavailable: { ...state.unavailable, payments: true } });
      generation++;
      return undefined;
    } catch (error) {
      return showFailure(state, error);
    }
  }

  /** Adds the last self test to the public totals. Only called when the user asks; nothing is sent otherwise. */
  async function contributeResult(): Promise<State | undefined> {
    const state = await current();
    if (!state.session) return askToSignIn(state);
    if (!state.test || !isFresh(state.test, deps.now())) return save({ ...state, error: "test_expired" });
    const results = state.test.results
      .filter((result) => result.status !== "untested")
      .map(({ id, status, millis }) => ({ id, status, millis }));
    try {
      await deps.api.sendReport(state.session, state.test.viaNode, results);
      await save({ ...state, error: undefined });
      generation++;
      return undefined;
    } catch (error) {
      return showFailure(state, error);
    }
  }

  /** Keeps a code seen on an invite page for the sign in form. A signed in account can no longer be invited. */
  async function rememberInvite(code: string): Promise<void> {
    const state = await current();
    if (!state.session) await save({ ...state, pendingInvite: code });
  }

  async function watchAd(): Promise<State> {
    const state = await current();
    if (!state.session) return askToSignIn(state);
    try {
      await deps.openTab(await deps.api.startAd(state.session));
      return save({ ...state, error: undefined });
    } catch (error) {
      return showFailure(state, error);
    }
  }

  async function enable(): Promise<State> {
    const { session } = await current();
    if (!session) return switchOff(new ApiError(401, "sign_in_required"));
    try {
      const [rules, credential] = await Promise.all([deps.api.fetchRules(), fetchCredential(session)]);
      const domains = routedDomains(rules);
      await deps.proxy.set(buildPac(domains, credential.nodes));
      credentialRevision++;
      return saveRoute({
        ...(await current()),
        enabled: true,
        wanted: false,
        domains,
        services: rules.services.map(({ id, name, kind }) => ({ id, name, kind })),
        credential,
        error: undefined,
        test: undefined,
      });
    } catch (error) {
      return switchOff(error, mayPass(error));
    }
  }

  /** The probes take seconds, so only writing the result waits its turn; the line can be switched meanwhile. */
  async function selfTest(): Promise<State> {
    const revision = await oneAtATime(async () => {
      const state = await current();
      if (state.test) await save({ ...state, test: { ...state.test, retry: "pending" } });
      return ++routeRevision;
    });
    try {
      const rules = await deps.api.fetchRules();
      const results = await runSelfTest(rules.services, deps.fetchText, deps.nowMillis);
      return await oneAtATime(async () => {
        const latest = await current();
        if (revision !== routeRevision) return latest;
        return save({ ...latest, test: { at: deps.now(), viaNode: latest.enabled, results }, error: undefined });
      });
    } catch (error) {
      return oneAtATime(async () => {
        const latest = await current();
        if (revision !== routeRevision) return latest;
        const test = latest.test && { ...latest.test, retry: "failed" as const };
        return save({ ...latest, test, error: errorCode(error) });
      });
    }
  }

  async function disable(): Promise<State> {
    return switchOff();
  }

  /**
   * Called when the browser's proxy setting changed. The change may be this extension's own, or older than
   * an operation that ran since, so the browser is asked who controls the setting now.
   */
  async function proxyLost(): Promise<State> {
    const state = await current();
    if (!state.enabled || (await deps.proxy.owned())) return state;
    return switchOff(new Error(PROXY_TAKEN));
  }

  async function tick(): Promise<void> {
    const state = await current();
    if (!state.enabled && state.wanted && state.session) {
      await enable();
      return;
    }
    if (!state.enabled || !state.credential || !state.session) return;
    const secondsLeft = state.credential.expires_at - deps.now();
    if (secondsLeft > RENEW_MARGIN_SECONDS) return;
    try {
      const credential = await fetchCredential(state.session);
      await renewRoute(state, credential);
    } catch (error) {
      const refused = sessionRejected(error) || allowanceUsedUp(error) || proxyTaken(error);
      if (refused || secondsLeft <= 0) await switchOff(error, mayPass(error));
    }
  }

  let rotating = false;
  let rotatedAt = Number.NEGATIVE_INFINITY;

  /**
   * The browser never tries the next node once one has accepted the connection and refused the tunnel
   * (full, over the user's limit, or unable to reach the site), so the chain is turned here instead.
   */
  async function routeFailed(host: string, error: string): Promise<void> {
    if (error !== TUNNEL_REFUSED || rotating || deps.now() - rotatedAt < ROTATE_PAUSE_SECONDS) return;
    rotating = true;
    try {
      const state = await current();
      const nodes = state.credential?.nodes ?? [];
      if (!state.enabled || !state.credential || nodes.length < 2 || !isRouted(host, state.domains)) return;
      const turned = [...nodes.slice(1), nodes[0]];
      await deps.proxy.set(buildPac(state.domains, turned));
      await saveRoute({ ...state, credential: { ...state.credential, nodes: turned } });
      rotatedAt = deps.now();
    } finally {
      rotating = false;
    }
  }

  async function authFor(
    challenger: { host: string; port: number },
    requestId: string,
  ): Promise<{ username: string; password: string } | null> {
    const state = await current();
    if (!state.enabled || !state.credential) return null;
    const isOurNode = state.credential.nodes.some(
      (node) => node.host === challenger.host && node.port === challenger.port,
    );
    if (!isOurNode || answeredRequests.has(requestId)) return null;
    if (answeredRequests.size >= REMEMBERED_REQUESTS) answeredRequests.clear();
    answeredRequests.add(requestId);
    return { username: state.credential.username, password: state.credential.password };
  }

  return {
    authFor,
    current,
    selfTest,
    enable: inTurn(enable),
    disable: inTurn(disable),
    proxyLost: inTurn(proxyLost),
    tick: inTurn(tick),
    requestCode: inTurn(requestCode),
    changeEmail: inTurn(changeEmail),
    verifyCode: inTurn(verifyCode),
    signOut: inTurn(signOut),
    refreshAccount,
    routeFailed: inTurn(routeFailed),
    upgrade: inTurn(upgrade),
    refund: withRefresh(refund),
    watchAd: inTurn(watchAd),
    rememberInvite: inTurn(rememberInvite),
    contributeResult: withRefresh(contributeResult),
  };
}