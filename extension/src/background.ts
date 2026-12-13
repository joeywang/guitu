import { api, API_ORIGIN } from "./api";
import { inviteCodeFromUrl } from "./invite";
import { createController, type State } from "./controller";
import { createProxySetting, ownsProxySetting } from "./proxysetting";

const STATE_KEY = "state";
const RENEW_ALARM = "renew-credential";

const controller = createController({
  api,
  proxy: createProxySetting(chrome.proxy.settings, () => chrome.runtime.lastError?.message),
  store: {
    load: async () => ((await chrome.storage.local.get(STATE_KEY))[STATE_KEY] as State | undefined) ?? null,
    save: (state) => chrome.storage.local.set({ [STATE_KEY]: state }),
  },
  now: () => Math.floor(Date.now() / 1000),
  nowMillis: () => performance.now(),
  openTab: async (url) => {
    await chrome.tabs.create({ url });
  },
  pingNode: async (node) => {
    const started = performance.now();
    // The node answers any plain request with 405; an opaque answer is enough to time it.
    await fetch(`${node.scheme}://${node.host}:${node.port}/`, {
      mode: "no-cors",
      credentials: "omit",
      cache: "no-store",
      signal: AbortSignal.timeout(3_000),
    });
    return performance.now() - started;
  },
  fetchText: async (url) => {
    const response = await fetch(url, {
      credentials: "omit",
      cache: "no-store",
      signal: AbortSignal.timeout(15_000),
    });
    return response.text();
  },
});

async function resumeIfEnabled(): Promise<void> {
  const state = await controller.current();
  if (state.enabled || state.wanted) await controller.enable();
}

function noteInvitePage(url: string | undefined): void {
  const code = url === undefined ? undefined : inviteCodeFromUrl(url, API_ORIGIN);
  if (code) void controller.rememberInvite(code);
}

/** A friend usually opens the invite link first and installs afterwards, so the page is already open by now. */
async function noteOpenInvitePages(): Promise<void> {
  for (const tab of await chrome.tabs.query({ url: `${API_ORIGIN}/i/*` })) noteInvitePage(tab.url);
}

chrome.tabs.onUpdated.addListener((_tabId, change) => noteInvitePage(change.url));

chrome.runtime.onInstalled.addListener(() => {
  chrome.alarms.create(RENEW_ALARM, { periodInMinutes: 1 });
  void resumeIfEnabled();
  void noteOpenInvitePages();
});
chrome.runtime.onStartup.addListener(() => {
  chrome.alarms.create(RENEW_ALARM, { periodInMinutes: 1 });
  void resumeIfEnabled();
});

chrome.proxy.settings.onChange.addListener((details) => {
  if (!ownsProxySetting(details.levelOfControl)) void controller.proxyLost();
});

chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === RENEW_ALARM) void controller.tick();
});

chrome.webRequest.onAuthRequired.addListener(
  (details, respond) => {
    if (!details.isProxy || !respond) {
      respond?.({});
      return;
    }
    void controller.authFor(details.challenger, details.requestId).then((credentials) => {
      respond(credentials ? { authCredentials: credentials } : { cancel: true });
    });
  },
  { urls: ["<all_urls>"] },
  ["asyncBlocking"],
);

chrome.webRequest.onErrorOccurred.addListener(
  (details) => void controller.routeFailed(new URL(details.url).hostname, details.error),
  { urls: ["<all_urls>"] },
);

export type PopupMessage =
  | { type: "local-state" }
  | { type: "get-state" }
  | { type: "set-enabled"; enabled: boolean }
  | { type: "request-code"; email: string; invite: string }
  | { type: "change-email" }
  | { type: "verify-code"; code: string }
  | { type: "sign-out" }
  | { type: "self-test" }
  | { type: "upgrade"; plan: string }
  | { type: "refund"; ref: string }
  | { type: "watch-ad" }
  | { type: "contribute-result" };

function handle(message: PopupMessage): Promise<State> {
  switch (message.type) {
    case "local-state":
      return controller.current();
    case "get-state":
      return controller.refreshAccount();
    case "set-enabled":
      return message.enabled ? controller.enable() : controller.disable();
    case "request-code":
      return controller.requestCode(message.email, message.invite);
    case "change-email":
      return controller.changeEmail();
    case "verify-code":
      return controller.verifyCode(message.code);
    case "sign-out":
      return controller.signOut();
    case "self-test":
      return controller.selfTest();
    case "upgrade":
      return controller.upgrade(message.plan);
    case "refund":
      return controller.refund(message.ref);
    case "watch-ad":
      return controller.watchAd();
    case "contribute-result":
      return controller.contributeResult();
  }
}

chrome.runtime.onMessage.addListener((message: PopupMessage, _sender, sendResponse) => {
  void handle(message).then(sendResponse);
  return true;
});
