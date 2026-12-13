/// <reference types="chrome" />
// The real unpacked extension and worker, with HTTP responses supplied by each test.
import { chromium, expect, test as base, type Page, type Route } from "@playwright/test";
import type { State } from "../src/controller";

const dist = decodeURIComponent(new URL("../dist", import.meta.url).pathname);
const email = "reader@example.com";
const invite = "1-ABC123";
const free = { user_id: "demo", email, plan: "free", used_today_bytes: 0, daily_cap_bytes: 104857600 } as const;
const signedIn = { session: "fixture", account: free };

type Popup = {
  page: Page;
  open(state?: Partial<State>): Promise<void>;
  api: Record<string, (route: Route) => Promise<void>>;
  calls: string[];
};

const test = base.extend<{ popup: Popup }>({
  popup: async ({}, use) => {
    const context = await chromium.launchPersistentContext("", {
      channel: "chromium",
      args: [`--disable-extensions-except=${dist}`, `--load-extension=${dist}`],
      viewport: { width: 352, height: 600 },
    });
    try {
      const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent("serviceworker"));
      // A serviceworker event can precede onInstalled. Wait until that listener
      // has scheduled renewal and issued its resume read before seeding a route.
      await expect.poll(() => worker.evaluate(async () =>
        Boolean(await chrome.alarms.get("renew-credential")))).toBe(true);
      const page = await context.newPage();
      const errors: string[] = [];
      page.on("pageerror", (e) => errors.push(e.message));
      const calls: string[] = [];
      const api: Popup["api"] = {
        "/me": (r) => r.fulfill({ json: free }),
        "/referral": (r) => r.fulfill({ json: { code: invite, invited: 0, rewarded: 0, reward_days: 7, earned_seconds: 0 } }),
        "/ads": (r) => r.fulfill({ json: { available: false, left_today: 0, reward_minutes: 30 } }),
        "/reports": (r) => r.fulfill({ json: { available: false, reward_minutes: 10 } }),
        "/earned": (r) => r.fulfill({ json: { total_seconds: 0, entries: [] } }),
        "/payments": (r) => r.fulfill({ json: { payments: [], refund_days: 7 } }),
        "/auth/code": (r) => r.fulfill({ status: 204 }),
        "/auth/verify": (r) => r.fulfill({ json: { session: "fixture" } }),
      };
      await context.route(/^https?:/, (route) => {
        const path = new URL(route.request().url()).pathname.replace(/^\/v1/, "");
        calls.push(path);
        if (api[path]) return api[path](route);
        errors.push(`Unexpected request: ${path}`);
        return route.abort();
      });
      async function open(state: Partial<State> = {}) {
        await worker.evaluate((state) => chrome.storage.local.set({ state }), {
          enabled: false, domains: [], services: [], ...state,
        });
        await page.goto(`chrome-extension://${new URL(worker.url()).host}/popup.html`);
        await expect(page.locator(state.session ? "#view-main" : state.pendingEmail ? "#view-code" : "#view-email")).toBeVisible();
      }
      await use({ page, open, api, calls });
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  },
});

test("late storage render keeps the toggle busy until the worker answers", async ({ popup }) => {
  const { page, api, calls } = popup;
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  api["/rules"] = async (r) => { await held; await r.fulfill({ status: 503, json: { error: "offline" } }); };
  api["/credentials"] = api["/rules"];
  try {
    await popup.open(signedIn);
    await expect(page.locator("#account-email")).toHaveText(email);
    await page.click("#toggle");
    await expect.poll(() => calls.includes("/rules")).toBe(true);
    await page.evaluate(async () => {
      const { state } = await chrome.storage.local.get("state");
      await chrome.storage.local.set({ state: { ...state, loading: ["payments"] } });
    });
    await expect(page.locator("#payment-sync")).toHaveText("正在读取订单…");
    expect(await page.locator("#toggle").isDisabled()).toBe(true);
    expect(await page.locator("#headline").textContent()).toBe("正在开启…");
  } finally {
    release();
  }
  await expect(page.locator("#toggle")).toBeEnabled();
});

for (const age of [60, 8 * 86400, undefined]) {
  test(`measurement history and manual recovery: ${age}`, async ({ popup }) => {
    const { page, api } = popup;
    let posts = 0;
    api["/reports"] = (r) => {
      if (r.request().method() === "POST") posts++;
      return r.fulfill({ json: { available: true, reward_minutes: 10 } });
    };
    api["/rules"] = (r) => r.fulfill({ status: 503, json: { error: "offline" } });
    const at = age && Math.floor(Date.now() / 1000) - age;
    await popup.open({ ...signedIn, test: { at: at!, viaNode: false, results: [
      { id: "old", name: "旧", status: "blocked", millis: 2 },
      { id: "none", name: "未知", status: "untested" },
    ] } });
    await page.click("#earn > summary");
    const summary = page.locator("#test-summary");
    await expect(summary).toContainText(/上次检测.*直连/);
    if (!age) await expect(summary).toContainText("时间未知");
    await expect(page.locator("#test-results")).toContainText("暂无检测方法");
    await expect(page.locator("#contribute")).toBeVisible({ visible: age === 60 });
    await page.click("#self-test");
    await expect(summary).toContainText("本次检测失败，以下是上次结果");
    await expect(page.locator("#share")).toBeHidden();
    await page.evaluate(() => chrome.runtime.sendMessage({ type: "contribute-result" }));
    api["/rules"] = (r) => r.fulfill({ json: { services: [
      { id: "new", name: "新", probe: { url: "https://example.com/check", unlocked: "ok", blocked: "no" } },
    ] } });
    api["/check"] = (r) => r.fulfill({ body: "ok" });
    await page.click("#self-test");
    await expect(page.locator("#test-results")).toContainText("不用我们也能用");
    await expect(summary).not.toContainText("失败");
    await expect(page.locator("#contribute")).toBeVisible();
    expect(posts).toBe(0);
  });
}

for (const path of ["/earned", "/reports", "/ads", "/referral", "/payments"]) {
  test(`stop before releasing ${path}`, async ({ popup }) => {
    const { api, page, calls } = popup;
    const respond = api[path];
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    api[path] = async (r) => { await held; await respond(r); };
    try {
      await popup.open({ ...signedIn, enabled: true });
      await expect.poll(() => calls.includes(path)).toBe(true);
      await expect(page.locator("#headline")).toHaveText("线路已开启");
      await expect(page.locator("#toggle")).toHaveText("关闭");
      await page.click("#toggle");
      await expect(page.locator("#headline")).toHaveText("未开启");
      expect(await page.evaluate(async () => (await chrome.storage.local.get("state")).state.enabled)).toBe(false);
    } finally {
      release();
    }
    await expect(page.locator("#sync-retry")).toBeHidden();
    await expect.poll(() => page.evaluate(async () => (await chrome.storage.local.get("state")).state.loading)).toEqual([]);
    await expect(page.locator("#toggle")).toHaveText("开启");
  });
}

test("refresh updates counts even when the invitation code is unchanged", async ({ popup }) => {
  const { page, api } = popup;
  const referral = { code: invite, invited: 1, rewarded: 0, reward_days: 7, earned_seconds: 0 };
  api["/referral"] = (r) => r.fulfill({ json: { ...referral, invited: 5 } });
  await popup.open({ ...signedIn, referral });
  await page.click("#earn > summary");
  await expect(page.locator("#referral-counts")).toContainText("已邀请 5 位");
});

test("reward timeout has a local retry without blocking the line", async ({ popup }) => {
  const { api, page } = popup;
  const respond = api["/earned"];
  api["/earned"] = () => new Promise(() => {});
  await popup.open(signedIn);
  await expect(page.locator("#reward-sync")).toContainText("正在读取");
  await expect(page.locator("#toggle")).toBeEnabled();
  await expect(page.locator("#reward-sync")).toContainText("暂不可用", { timeout: 22000 });
  api["/earned"] = respond;
  await page.click("#sync-retry");
  await expect(page.locator("#reward-sync")).toBeHidden();
});

test("independent membership and receipt recovery, expiry and sign-out", async ({ popup }) => {
  const { page, api, calls } = popup;
  const now = Math.floor(Date.now() / 1000);
  await page.clock.install({ time: new Date(now * 1000) });
  const member = { ...free, plan: "member", member_until: now + 45, daily_cap_bytes: null } as const;
  const receipt = { ref: "current", plan: "monthly", amount_cents: 399, days: 30,
    status: "paid", paid_at: now - 7 * 86400 + 45, refundable: true } as const;
  const failure = (r: Route) => r.fulfill({ status: 503, json: { error: "offline" } });
  api["/me"] = api["/payments"] = failure;
  api["/auth/signout"] = (r) => r.fulfill({ status: 204 });
  await popup.open({ ...signedIn, account: { ...member, member_until: now - 3600 },
    payments: { payments: [{ ...receipt, paid_at: now - 9 * 86400 }], refund_days: 7 } });
  const plan = page.locator("#account-plan");
  const retry = page.locator("#sync-retry");
  await expect(plan).toHaveText("暂时无法确认会员状态");
  await expect(page.locator("#payment-sync")).toContainText("无法确认退款资格");
  await expect(page.locator("#receipt")).toContainText("上次同步");
  await expect(page.locator("#refund")).toBeHidden();
  api["/me"] = (r) => r.fulfill({ json: member });
  await retry.click();
  await expect(plan).toContainText("还剩不到 1 分钟");
  await expect(page.locator("#payment-sync")).toContainText("无法确认退款资格");
  await expect(page.locator("#refund")).toBeHidden();
  api["/me"] = failure;
  api["/payments"] = (r) => r.fulfill({ json: { payments: [receipt], refund_days: 7 } });
  await retry.click();
  await expect(plan).toHaveText("暂时无法确认会员状态");
  await expect(page.locator("#payment-sync")).toBeHidden();
  await expect(page.locator("#refund")).toBeVisible();
  api["/me"] = (r) => r.fulfill({ json: member });
  await retry.click();
  await expect(plan).toContainText("还剩不到 1 分钟");
  await expect(retry).toBeHidden();
  await page.click("#refund");
  await page.clock.fastForward(46000);
  await expect(plan).toHaveText("暂时无法确认会员状态");
  await expect(page.locator("#refund-review")).toBeHidden();
  await expect(page.locator("#refund")).toBeHidden();
  await expect(retry).toBeVisible();
  await page.click("#sign-out");
  await expect(page.locator("#view-email")).toBeVisible();
  await expect(retry).toBeHidden();
  expect(calls).not.toContain("/payments/refund");
});

test("correct address after reopening a rejected code, preserving the invitation", async ({ popup }) => {
  const { page, open, api, calls } = popup;
  await open();
  await page.fill("#email", "typo@example.com");
  await page.fill("#invite", invite);
  await page.click("#send-code");
  api["/auth/verify"] = (r) => r.fulfill({ status: 401, json: { error: "wrong_code" } });
  await page.fill("#code", "000000");
  await page.click("#verify");
  await expect(page.getByRole("alert")).toContainText("验证码不对");
  await expect(page.locator("#code")).toBeFocused();
  await page.reload();
  await expect(page.getByRole("alert")).toContainText("验证码不对");
  const change = page.getByRole("button", { name: "修改邮箱" });
  await expect(change).toBeVisible();
  await expect(page.getByRole("button", { name: "重新发送" })).toBeVisible();
  await expect(page.locator("#code")).toBeFocused();
  await page.fill("#code", "000000");
  await change.press("Enter");
  await expect(page.locator("#email")).toBeFocused();
  await expect(page.locator("#email")).toHaveValue("typo@example.com");
  await expect(page.locator("#code")).toHaveValue("");
  await expect(page.locator("#invite")).toHaveValue(invite);
  await expect(page.getByRole("alert")).toBeHidden();
  await page.reload();
  await expect(page.locator("#view-email")).toBeVisible();
  await expect(page.locator("#invite")).toHaveValue(invite);
  await expect(page.getByRole("alert")).toBeHidden();
  expect(calls).toEqual(["/auth/code", "/auth/verify"]);
  await page.fill("#email", email);
  await page.click("#send-code");
  await expect(page.locator("#code-hint")).toContainText(email);
  await expect(page.locator("#code-hint")).toContainText(/10 分钟.*本地.*API/);
  await expect(page.locator("#code-hint")).not.toContainText("已发送");
  await expect(page.locator("#code")).toBeFocused();
  let submitted;
  api["/auth/verify"] = (r) => {
    submitted = r.request().postDataJSON();
    return r.fulfill({ json: { session: "fixture" } });
  };
  await page.fill("#code", "012345");
  await page.press("#code", "Enter");
  await expect(page.locator("#account-email")).toHaveText(email);
  expect(submitted).toEqual({ email, invite, code: "012345" });
});

test("a refused request after editing the address does not restore a removed invitation", async ({ popup }) => {
  const { page, api } = popup;
  await popup.open({ pendingEmail: "typo@example.com", pendingInvite: invite });
  await page.click("#change-email");
  await expect(page.locator("#invite")).toHaveValue(invite);
  await page.fill("#email", email);
  await page.fill("#invite", "");
  api["/auth/code"] = (r) => r.fulfill({ status: 429, json: { error: "too_many_requests" } });
  await page.click("#send-code");
  await expect(page.getByRole("alert")).toContainText("稍后");
  await expect(page.locator("#email")).toHaveValue(email);
  await expect(page.locator("#invite")).toHaveValue("");

  api["/auth/code"] = (r) => r.fulfill({ status: 204 });
  let submitted;
  api["/auth/verify"] = (r) => {
    submitted = r.request().postDataJSON();
    return r.fulfill({ json: { session: "fixture" } });
  };
  await page.click("#send-code");
  await page.fill("#code", "012345");
  await page.click("#verify");
  await expect(page.locator("#view-main")).toBeVisible();
  expect(submitted).toEqual({ email, invite: "", code: "012345" });
});

test("resend after reopen: throttle keeps the draft; success clears it and keeps the invite", async ({ popup }) => {
  const { page, open, api, calls } = popup;
  await open({ pendingEmail: email, pendingInvite: invite });
  const resend = page.getByRole("button", { name: "重新发送" });
  expect(await resend.count()).toBe(1);
  await page.fill("#code", "012345");
  api["/auth/code"] = (r) => r.fulfill({ status: 429, json: { error: "too_many_requests" } });
  await resend.click();
  await expect(page.getByRole("alert")).toContainText("稍后");
  await expect(page.locator("#code")).toHaveValue("012345");
  await expect(page.locator("#code")).toBeFocused();
  await expect(page.getByRole("status")).not.toContainText("已重新");
  let requested, submitted;
  api["/auth/code"] = (r) => {
    requested = r.request().postDataJSON();
    return r.fulfill({ status: 204 });
  };
  await resend.click();
  await expect(page.getByRole("status")).toContainText("已重新");
  await expect(page.getByRole("alert")).toBeHidden();
  await expect(page.locator("#code")).toHaveValue("");
  await expect(page.locator("#code")).toBeFocused();
  expect(requested).toEqual({ email });
  expect(calls).toEqual(["/auth/code", "/auth/code"]);
  api["/auth/verify"] = (r) => {
    submitted = r.request().postDataJSON();
    return r.fulfill({ json: { session: "fixture" } });
  };
  await page.fill("#code", "123456");
  await page.click("#verify");
  await expect(page.locator("#view-main")).toBeVisible();
  expect(submitted).toEqual({ email, invite, code: "123456" });
});

for (const value of ["123", "12x456", "1234567"]) {
  test(`require six digits before submitting ${value}`, async ({ popup }) => {
    const { page, calls } = popup;
    await popup.open({ pendingEmail: email });
    await page.fill("#code", value);
    if (value === "123") await page.press("#code", "Enter");
    else await page.click("#verify");
    expect(await page.locator("#code").getAttribute("aria-invalid")).toBe("true");
    await expect(page.locator("#code")).toHaveAccessibleDescription(/6 位数字/);
    await expect(page.locator("#code")).toBeFocused();
    expect(calls).toEqual([]);
    await page.fill("#code", "012345");
    await page.press("#code", "Enter");
    await expect(page.locator("#view-main")).toBeVisible();
    expect(calls.filter((path) => path === "/auth/verify")).toHaveLength(1);
  });
}

test("quota reset: explain the UTC boundary and clear the old warning on reopen", async ({ popup }) => {
  const { page, open, api, calls } = popup;
  api["/me"] = (r) => r.fulfill({ json: { ...free, used_today_bytes: free.daily_cap_bytes } });
  api["/rules"] = (r) => r.fulfill({ json: { version: 1, services: [] } });
  api["/credentials"] = (r) => r.fulfill({ status: 429, json: { error: "daily_cap_reached" } });
  await open(signedIn);
  await expect(page.locator("#account-usage")).toHaveText("今日已用 100 MB / 100 MB");
  await page.click("#toggle");
  const alert = page.getByRole("alert");
  await expect(alert).toContainText("免费流量");
  expect.soft(await alert.innerText()).toContain("00:00 UTC");
  expect.soft(await alert.innerText()).toContain("重新开启");
  expect.soft(await alert.innerText()).not.toContain("自动");
  api["/me"] = (r) => r.fulfill({ json: free });
  await page.reload();
  await expect(page.locator("#account-usage")).toHaveText("今日已用 0 MB / 100 MB");
  await expect(page.locator("#toggle")).toHaveText("开启");
  await expect(alert).toBeHidden();
  expect(calls.filter((path) => path === "/credentials")).toHaveLength(1);
});

test("refund decision: cancel without submitting, then confirm once and show pending and final states", async ({ popup }) => {
  const { page, open, api, calls } = popup;
  const receipt = { ref: "order-2", plan: "yearly", amount_cents: 3499, days: 365, paid_at: Math.floor(Date.now() / 1000) - 60 };
  const older = { ...receipt, ref: "order-1", plan: "monthly", amount_cents: 399, days: 30, paid_at: receipt.paid_at - 60 };
  let status = "paid";
  let submitted;
  api["/me"] = (r) => r.fulfill({ json: status === "refunded" ? free : {
    ...free, plan: "member", daily_cap_bytes: null, member_until: Math.floor(Date.now() / 1000) + 31536000,
  } });
  api["/payments"] = (r) => r.fulfill({ json: {
    payments: [{ ...older, status: "paid", refundable: true }], refund_days: 7,
  } });
  await open(signedIn);
  await page.click("#refund");
  await expect(page.locator("#refund-terms")).toContainText(/\$3\.99.*30 天/);

  // A new receipt on reopen must require a new decision, not reuse the old one.
  api["/payments"] = (r) => r.fulfill({ json: {
    payments: [
      { ...receipt, status, refundable: status === "paid" },
      { ...older, status: "paid", refundable: false },
    ], refund_days: 7,
  } });
  api["/payments/refund"] = (r) => {
    submitted = r.request().postDataJSON();
    status = "refunding";
    return r.fulfill({ status: 202, json: { status } });
  };
  await page.reload();
  await expect(page.locator("#receipt")).toContainText("$34.99");
  await expect(page.locator("#refund-review")).toBeHidden();
  const ask = page.getByRole("button", { name: "申请退款" });
  const cancel = page.getByRole("button", { name: "取消退款" });
  const confirm = page.getByRole("button", { name: "确认退款" });
  await ask.press("Enter");
  expect(await cancel.count()).toBe(1);
  await expect(cancel).toBeFocused();
  await expect(page.locator("#refund-terms")).toBeVisible();
  expect(calls).not.toContain("/payments/refund");
  await expect(confirm).toHaveAccessibleDescription(/\$34.99.*365 天.*奖励.*一次/);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(352);
  await cancel.press("Enter");
  await expect(ask).toBeFocused();
  await expect(confirm).toBeHidden();
  expect(calls).not.toContain("/payments/refund");
  await ask.click();
  await page.keyboard.press("Tab");
  await expect(confirm).toBeFocused();
  await page.keyboard.press("Enter");
  await page.keyboard.press("Enter");
  await expect(page.locator("#receipt")).toContainText("退款处理中");
  await expect(ask).toBeHidden();
  await expect(confirm).toBeHidden();
  status = "refunded";
  await page.reload();
  await expect(page.locator("#receipt")).toContainText("已退款");
  await expect(ask).toBeHidden();
  await expect(confirm).toBeHidden();
  expect(submitted).toEqual({ ref: receipt.ref });
  expect(calls.filter((path) => path === "/payments/refund")).toHaveLength(1);
});

test("customer alert: unavailable checkout is explained without claiming a payment result", async ({ popup }) => {
  const { page, api } = popup;
  api["/checkout"] = (r) => r.fulfill({ status: 503, json: { error: "payments_unavailable" } });
  await popup.open(signedIn);
  await page.click("#earn > summary");
  await page.click("#upgrade");
  const alert = page.getByRole("alert");
  await expect(alert).toBeVisible();
  expect(await alert.innerText()).toMatch(/支付.*暂不可用.*稍后/);
  await expect(alert).not.toContainText(/payments_unavailable|已付款|未扣款|已退款/);
  await expect(page.locator("#upgrade")).toBeEnabled();
  expect(page.context().pages().filter((p) => p.url().startsWith("http"))).toEqual([]);
});

for (const failure of ["offline", "unexpected_error"]) {
  test(`customer alert: ${failure} preserves input and clears on recovery`, async ({ popup }) => {
    const { page, api } = popup;
    api["/auth/code"] = (r) => failure === "offline" ? r.abort() : r.fulfill({ status: 500, json: { error: failure } });
    await popup.open();
    await page.fill("#email", email);
    await page.click("#send-code");
    const alert = page.getByRole("alert");
    await expect(alert).toBeVisible();
    expect(await alert.innerText()).not.toMatch(/Failed to fetch|unexpected_error/);
    await expect(alert).toContainText(failure === "offline" ? "网络" : "重新打开");
    await expect(alert).not.toContainText("自动重新开启");
    await expect(page.locator("#email")).toHaveValue(email);
    api["/auth/code"] = (r) => r.fulfill({ status: 204 });
    await page.click("#send-code");
    await expect(page.locator("#view-code")).toBeVisible();
    await expect(alert).toBeHidden();
  });
}

test("missing clipboard: clear manual copy and feedback on sign-out", async ({ popup }) => {
  const { page, api } = popup;
  api["/auth/signout"] = (r) => r.fulfill({ status: 204 });
  await page.addInitScript(() => Object.defineProperty(navigator, "clipboard", { value: undefined }));
  await popup.open(signedIn);
  await page.click("#earn > summary");
  await page.click("#copy-invite");
  const manual = page.locator("#manual-invite");
  await expect(manual).toBeVisible();
  await expect(manual).toHaveValue(invite);
  await expect(page.locator("#copy-status")).toContainText("手动复制");
  await page.click("#sign-out");
  await expect(page.locator("#view-email")).toBeVisible();
  expect.soft(await manual.inputValue()).toBe("");
  expect(await page.textContent("#copy-status")).toBe("");
});

for (const link of [undefined, `https://example.com/i/${invite}`]) {
  test(`copy invite ${link ? "link" : "code"}: honest feedback on denial and retry`, async ({ popup }) => {
    const { page, api } = popup;
    const copied: string[] = [];
    let denied = false;
    await page.exposeFunction("writeInvite", (text: string) => {
      if (denied) throw new Error("Clipboard unavailable");
      copied.push(text);
    });
    await page.addInitScript(() => {
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText: (window as Window & { writeInvite?: unknown }).writeInvite },
      });
    });
    api["/referral"] = (r) => r.fulfill({ json: { code: invite, link, invited: 0, rewarded: 0, reward_days: 7, earned_seconds: 0 } });
    await popup.open(signedIn);
    await page.click("#earn > summary");
    const button = page.locator("#copy-invite");
    const feedback = page.locator("#referral").getByRole("status");
    const manual = page.getByRole("textbox", { name: "手动复制" });
    const value = link ?? invite;
    expect.soft(await button.innerText()).toBe(link ? "复制链接" : "复制邀请码");
    await button.click();
    await expect.poll(() => copied.length).toBe(1);
    expect(copied).toEqual([value]);
    await expect(feedback).toContainText("已复制");
    denied = true;
    await button.click();
    await expect(feedback).toContainText("手动复制");
    await expect(feedback).not.toContainText("已复制");
    await expect(manual).toHaveValue(value);
    await expect(manual).toBeFocused();
    expect(copied).toEqual([value]);
    denied = false;
    await button.click();
    await expect(feedback).toContainText("已复制");
    await expect(manual).toBeHidden();
    expect(copied).toEqual([value, value]);
  });
}

test("draft lifetime: editing clears the old code and signing out clears the invitation", async ({ popup }) => {
  const { page, api } = popup;
  api["/auth/signout"] = (r) => r.fulfill({ status: 204 });
  await popup.open({ pendingEmail: email, pendingInvite: invite });
  await page.fill("#code", "012345");
  await page.click("#change-email");
  await expect(page.locator("#email")).toBeFocused();
  expect.soft(await page.inputValue("#code")).toBe("");
  await page.click("#send-code");
  await page.fill("#code", "123456");
  await page.click("#verify");
  await page.click("#sign-out");
  await expect(page.locator("#view-email")).toBeVisible();
  expect.soft(await page.inputValue("#invite")).toBe("");
  expect.soft(await page.inputValue("#email")).toBe("");
  expect(await page.inputValue("#code")).toBe("");
});
