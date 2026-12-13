// Drives the built extension in a real Chromium against a running guitu-api and guitu-proxy.
// Run through scripts/e2e.sh, which starts both and sets GUITU_API_LOG.
import { chromium, expect, test, type BrowserContext, type Page, type Worker } from "@playwright/test";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dist = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../dist");
const apiLog = process.env.GUITU_API_LOG ?? "";
const nodeToken = process.env.GUITU_NODE_TOKEN ?? "";
const api = "http://127.0.0.1:8787/v1";
const email = `e2e-${Date.now()}@example.com`;

let context: BrowserContext;
let worker: Worker;
let popupUrl: string;

function latestCode(address = email): string {
  const matches = [...readFileSync(apiLog, "utf8").matchAll(/sign in code for (\S+): (\d{6})/g)];
  const theirs = matches.filter((match) => match[1] === address);
  return theirs[theirs.length - 1]?.[2] ?? "";
}

async function post(path: string, body: unknown, bearer = ""): Promise<Response> {
  return fetch(`${api}${path}`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...(bearer ? { Authorization: `Bearer ${bearer}` } : {}) },
    body: JSON.stringify(body),
  });
}

async function storedState(): Promise<{ session?: string; enabled?: boolean }> {
  return worker.evaluate(async () => (await chrome.storage.local.get("state")).state ?? {});
}

async function proxyMode(): Promise<string> {
  return worker.evaluate(
    () => new Promise<string>((resolve) => chrome.proxy.settings.get({}, (details) => resolve(details.value.mode))),
  );
}

async function usedBytes(): Promise<number> {
  const { session } = await storedState();
  const response = await fetch(`${api}/me`, { headers: { Authorization: `Bearer ${session}` } });
  return (await response.json()).used_today_bytes;
}

async function signUpThroughApi(address: string, invite = ""): Promise<string> {
  await post("/auth/code", { email: address });
  await expect.poll(() => latestCode(address)).toMatch(/^\d{6}$/);
  const verified = await post("/auth/verify", { email: address, code: latestCode(address), invite });
  return (await verified.json()).session;
}

async function referralOf(session: string): Promise<{ code: string; link: string; invited: number }> {
  return (await fetch(`${api}/referral`, { headers: { Authorization: `Bearer ${session}` } })).json();
}

async function openWaysToEarn(popup: Page): Promise<void> {
  const open = await popup.locator("#earn").evaluate((block) => (block as HTMLDetailsElement).open);
  if (!open) await popup.click("#earn > summary");
}

test.beforeAll(async () => {
  expect(apiLog, "run this through scripts/e2e.sh").not.toBe("");
  context = await chromium.launchPersistentContext("", {
    channel: "chromium",
    args: [`--disable-extensions-except=${dist}`, `--load-extension=${dist}`],
  });
  worker = context.serviceWorkers()[0] ?? (await context.waitForEvent("serviceworker"));
  popupUrl = `chrome-extension://${new URL(worker.url()).host}/popup.html`;
});

test.afterAll(async () => {
  await context?.close();
});

test("sign in, switch on, browse a listed site through the node, switch off", async () => {
  const popup = await context.newPage();
  await popup.goto(popupUrl);

  await test.step("a signed out user sees the email form and no toggle", async () => {
    await expect(popup.locator("#view-email")).toBeVisible();
    await expect(popup.locator("#toggle")).toBeHidden();
  });

  await test.step("the self test runs without an account and reports the direct connection", async () => {
    await popup.click("#self-test");
    const bilibili = popup.locator('#test-results li[data-service="bilibili"] span[data-status]');
    await expect(bilibili).toHaveAttribute("data-status", /^(unlocked|blocked)$/, { timeout: 20_000 });
    await expect(bilibili).toHaveText(/\d+ ms$/);
    await expect(popup.locator("#test-summary")).toContainText("直连");
    await expect(popup.locator('#test-results li[data-service="qq-music"] span[data-status]')).toHaveAttribute(
      "data-status",
      "untested",
    );
  });

  await test.step("a test result can be turned into a picture, signed out, with no invite on it", async () => {
    await expect(popup.locator("#share-card")).toBeHidden();
    await popup.click("#share");
    await expect(popup.locator("#share-card")).toBeVisible();
    await expect(popup.locator("#share-download")).toHaveAttribute("href", /^data:image\/png;base64,.{1000,}/);
  });

  const inviterSession = await signUpThroughApi(`inviter-${Date.now()}@example.com`);
  const inviter = await referralOf(inviterSession);

  await test.step("opening a friend's invite link fills the code into the sign in form", async () => {
    const invitePage = await context.newPage();
    await invitePage.goto(inviter.link);
    await expect(invitePage.locator("#code")).toHaveText(inviter.code);
    await invitePage.close();

    await popup.reload();
    await expect(popup.locator("#invite")).toHaveValue(inviter.code);
  });

  await test.step("a wrong code is refused with a message", async () => {
    await popup.fill("#email", email);
    await popup.click("#send-code");
    await expect(popup.locator("#view-code")).toBeVisible();
    await popup.fill("#code", "000000");
    await popup.click("#verify");
    await expect(popup.locator("#error")).toContainText("验证码不对");
  });

  await test.step("the emailed code signs in", async () => {
    await expect.poll(latestCode).toMatch(/^\d{6}$/);
    await popup.fill("#code", latestCode());
    await popup.click("#verify");
    await expect(popup.locator("#view-main")).toBeVisible();
    await expect(popup.locator("#account-email")).toHaveText(email);
    await expect(popup.locator("#account-plan")).toHaveText("免费版");
    expect((await referralOf(inviterSession)).invited).toBe(1);
  });

  await test.step("the ways to get more time are folded behind one line, with paying last", async () => {
    await expect(popup.locator("#earn > summary")).toHaveText(/^想多用一会儿？[23] 种办法，不用付钱$/);
    await expect(popup.locator("#copy-invite")).toBeHidden();
    await popup.click("#earn > summary");
    await expect(popup.locator("#copy-invite")).toBeVisible();
    await expect(popup.locator("#earned")).toBeHidden();
    const ways = ["referral", "report-row", "ad-row", "upgrade-row"];
    const order = await popup
      .locator("#earn [id]")
      .evaluateAll((nodes, wanted) => nodes.map((node) => node.id).filter((id) => wanted.includes(id)), ways);
    expect(order).toEqual(ways);
  });

  await test.step("the API's probes find the dead node before the user switches on", async () => {
    await expect
      .poll(
        async () => {
          const status = await (await fetch(`${api}/status`)).json();
          const dead = status.services[0].nodes.find((node: { node: string }) => node.node === "线路 1");
          return dead?.status;
        },
        { timeout: 20_000 },
      )
      .toBe("error");
  });

  await test.step("switching on installs the routing script", async () => {
    await popup.click("#toggle");
    await expect(popup.locator("#headline")).toHaveText("线路已开启");
    await expect(popup.locator("#services li")).toHaveCount(3);
    await expect(popup.locator("#services")).toBeVisible();
    expect(await proxyMode()).toBe("pac_script");
  });

  await test.step("the dead node is held back by the API and the two live ones are offered", async () => {
    const state = (await storedState()) as { credential?: { nodes: { host: string; port: number }[] } };
    const offered = state.credential?.nodes.map((node) => `${node.host}:${node.port}`) ?? [];
    expect([...offered].sort()).toEqual(["127.0.0.1:28080", "localhost:28082"]);
    await expect(popup.locator("#route")).toHaveText(`首选线路：${offered[0].split(":")[0]}（另有 1 条备用）`);
  });

  await test.step("a listed site loads through the node and the bytes reach the account", async () => {
    const site = await context.newPage();
    const response = await site.goto("https://www.bilibili.com/", { waitUntil: "domcontentloaded" });
    expect(response?.status()).toBeLessThan(500);
    await expect.poll(usedBytes, { timeout: 20_000 }).toBeGreaterThan(0);
    await site.close();
  });

  await test.step("the self test through the node gives a real verdict and never an error", async () => {
    await expect(popup.locator("#test-results li")).toHaveCount(0);
    await popup.click("#self-test");
    const bilibili = popup.locator('#test-results li[data-service="bilibili"] span[data-status]');
    await expect(bilibili).toHaveAttribute("data-status", /^(unlocked|blocked)$/, { timeout: 20_000 });
    await expect(popup.locator("#test-summary")).toContainText("线路");
    await expect(popup.locator("#test-results li")).toHaveCount(3);
    await expect(popup.locator("#services")).toBeHidden();
    const state = (await storedState()) as { test?: { viaNode: boolean } };
    expect(state.test?.viaNode).toBe(true);
  });

  await test.step("the public status page shows the API's own probe results without the nodes' addresses", async () => {
    const status = await context.newPage();
    await status.goto("http://127.0.0.1:8787/status");
    const row = status.locator("#rows tr", { hasText: "B站" }).filter({ hasText: "线路 3" });
    await expect(status.locator("#rows tr", { hasText: "B站" }).filter({ hasText: "线路 1" }).locator("td.error")).toBeVisible({
      timeout: 20_000,
    });
    await expect(row.locator("td.unlocked, td.blocked")).toBeVisible({ timeout: 20_000 });
    await expect(row).toContainText(/\d+\.\d%（\d+ 次检测）/);
    await expect(status.locator("#rows")).not.toContainText(/127\.0\.0|localhost/);
    await expect(status.locator("#credits")).toHaveText("近 30 天没有需要补偿的故障。");
    await status.close();
  });

  // The node answers 403 for any unlisted host, so a page that loads cannot have gone through it.
  await test.step("an unlisted site still loads, which means it went direct", async () => {
    const site = await context.newPage();
    const response = await site.goto("https://example.com/", { waitUntil: "domcontentloaded" });
    expect(response?.status()).toBe(200);
    await site.close();
  });

  await test.step("choosing to watch an ad to the end gives 30 minutes of membership", async () => {
    await popup.reload();
    await expect(popup.locator("#self-test")).toHaveText("重新检测");
    await expect(popup.locator("#ad-offer")).toHaveText("自愿看一个广告，得 30 分钟会员（今天还可 4 次）");
    await openWaysToEarn(popup);
    const [adPage] = await Promise.all([context.waitForEvent("page"), popup.click("#watch-ad")]);
    await expect(adPage.locator("#offer")).toContainText("30 分钟");
    await expect(adPage.locator("#finish")).toBeDisabled();
    await expect(adPage.locator("#finish")).toBeEnabled({ timeout: 10_000 });
    await adPage.click("#finish");
    await expect(adPage.locator("#rewarded")).toBeVisible();
    await adPage.close();

    await popup.reload();
    await expect(popup.locator("#account-plan")).toHaveText(/^会员 · 还剩 (29|30) 分钟$/);
    await expect(popup.locator("#ad-offer")).toContainText("今天还可 3 次");
    await openWaysToEarn(popup);
    await expect(popup.locator("#earned summary")).toHaveText("已获得 30 分钟 · 查看记录");
    await popup.click("#earned summary");
    await expect(popup.locator("#earned-list li")).toHaveCount(1);
    await expect(popup.locator("#earned-list li")).toContainText("看完一个广告");
    await expect(popup.locator("#earned-list li")).toContainText("30 分钟");
    const state = (await storedState()) as { credential?: { username: string } };
    expect(state.credential?.username).toContain(".member.");
  });

  await test.step("upgrading opens the pay page, and paying makes the account a member at once", async () => {
    await openWaysToEarn(popup);
    await expect(popup.locator("#upgrade-row")).toBeVisible();
    const [payPage] = await Promise.all([context.waitForEvent("page"), popup.click("#upgrade")]);
    await expect(payPage.locator("#order")).toContainText("$3.99");
    await payPage.click("#pay");
    await expect(payPage.locator("#done")).toBeVisible();
    await payPage.close();

    await popup.reload();
    await expect(popup.locator("#account-plan")).toHaveText("会员");
    await openWaysToEarn(popup);
    await expect(popup.locator("#referral")).toBeVisible();
    await expect(popup.locator("#upgrade-row")).toBeHidden();
    const state = (await storedState()) as { credential?: { username: string } };
    expect(state.credential?.username).toContain(".member.");
  });

  await test.step("the payment can be refunded from the popup, which takes the paid days back and keeps the earned ones", async () => {
    await expect(popup.locator("#receipt")).toHaveText("月度会员 $3.99 · 付款后 7 天内可退款");
    await popup.click("#refund");
    await expect(popup.locator("#confirm-refund")).toHaveText("确认退款");
    await expect(popup.locator("#refund-terms")).toContainText("30 天");
    await expect(popup.locator("#account-plan")).toHaveText("会员");
    await popup.click("#confirm-refund");
    await expect(popup.locator("#account-plan")).toHaveText(/^会员 · 还剩 \d+ 分钟$/);
    await expect(popup.locator("#receipt")).toHaveText("月度会员 $3.99 · 已退款");
    await expect(popup.locator("#refund")).toBeHidden();
  });

  await test.step("choosing to add the test result to the public totals shows it on the status page", async () => {
    await expect(popup.locator("#report-offer")).toContainText("得 10 分钟会员");
    // Plan changes can reorder the nodes. Only contribute a result for the current route.
    if (!(await storedState() as { test?: unknown }).test) {
      await popup.click("#self-test");
      await expect(popup.locator('#test-results li[data-service="bilibili"] span[data-status]')).toHaveAttribute(
        "data-status", /^(unlocked|blocked)$/, { timeout: 20_000 },
      );
    }
    await expect(popup.locator("#contribute")).toBeEnabled();
    await popup.click("#contribute");
    await expect(popup.locator("#report-row")).toBeHidden();

    const status = await context.newPage();
    await status.goto("http://127.0.0.1:8787/status");
    await expect(status.locator("#reports tr", { hasText: "B站" })).toContainText(/1 份，其中 [01] 份已解锁/);
    await status.close();
  });

  await test.step("a friend who signs up with my invite code and uses the line earns me a reward", async () => {
    const inviteCode = (await popup.locator("#referral-code").textContent()) ?? "";
    expect(inviteCode).toMatch(/^[0-9A-Z]+-[0-9A-F]{6}$/);
    await expect(popup.locator("#referral-counts")).toHaveText("已邀请 0 位，已获得奖励 0 次。");

    const friendSession = await signUpThroughApi(`friend-${Date.now()}@example.com`, inviteCode);
    await popup.reload();
    await expect(popup.locator("#referral-counts")).toHaveText("已邀请 1 位，已获得奖励 0 次。");

    const friendAccount = await (await fetch(`${api}/me`, { headers: { Authorization: `Bearer ${friendSession}` } })).json();
    const reported = await post("/nodes/usage", { usage: { [friendAccount.user_id]: 21 * 1024 * 1024 } }, nodeToken);
    expect(reported.status).toBe(204);
    await popup.reload();
    await expect(popup.locator("#referral-counts")).toHaveText("已邀请 1 位，已获得奖励 1 次。");
  });

  await test.step("switching off removes the routing script", async () => {
    await popup.click("#toggle");
    await expect(popup.locator("#headline")).toHaveText("未开启");
    expect(await proxyMode()).not.toBe("pac_script");
  });

  await test.step("signing out returns to the email form", async () => {
    await popup.click("#sign-out");
    await expect(popup.locator("#view-email")).toBeVisible();
    expect((await storedState()).session).toBeUndefined();
  });
});
