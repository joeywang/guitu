import type { PopupMessage } from "./background";
import { SECTIONS, type State } from "./controller";
import { durationLabel, earnedReasonLabel } from "./earned";
import { errorLabel, lineSwitch, resultLabel, selfTestButtonLabel } from "./labels";
import { routeLabel } from "./nodes";
import { earnSummary, membershipEndsSoon, planLabel } from "./plan";
import { drawShareCard } from "./drawsharecard";
import { refundableRef, receiptLabel, receiptStatusLabel } from "./receipts";
import { isFresh, TEST_WINDOW } from "./selftest";
import { shareCard } from "./sharecard";

const ERROR_TEXT: Record<string, string> = {
  sign_in_required: "请先登录。",
  wrong_code: "验证码不对或已过期。请检查输入，或点“重新发送”。",
  too_many_attempts: "验证码输错次数太多，请一小时后再试。",
  too_many_requests: "操作太频繁，请稍后再试。",
  invalid_email: "邮箱格式不对。",
  proxy_taken: "另一个扩展正在控制浏览器的代理设置，线路没有生效。请先停用那个扩展，再重新开启。",
  daily_cap_reached: "今日免费流量已用完。每天 00:00 UTC 重置，届时请重新开启线路。",
  mail_failed: "验证码发送失败，请稍后再试。",
  test_expired: "检测结果已失效，请重新检测后再提交。",
  invalid_report: "这次检测没有可以提交的结果。",
  ad_limit_reached: "今天的广告次数用完了，明天可以再来。",
  ads_not_offered: "你的会员还有很久，不需要看广告。",
  ads_unavailable: "现在没有可看的广告，没有奖励。",
  payments_unavailable: "支付和退款服务暂不可用，请稍后查看订单状态。",
  not_refundable: "这笔付款已经不能退款了。",
  refund_failed: "退款没有成功，会员没有变化，请稍后再试。",
};

function element<T extends HTMLElement>(id: string): T {
  return document.querySelector<T>(`#${id}`)!;
}

const views = {
  email: element("view-email"),
  code: element("view-code"),
  main: element("view-main"),
};
const errorBox = element("error");
const codeInput = element<HTMLInputElement>("code");

function clearCodeError(): void {
  if (!codeInput.hasAttribute("aria-invalid")) return;
  codeInput.removeAttribute("aria-invalid");
  codeInput.removeAttribute("aria-describedby");
  errorBox.hidden = true;
}

codeInput.addEventListener("input", clearCodeError);
codeInput.addEventListener("invalid", (event) => {
  event.preventDefault();
  errorBox.textContent = "请输入 6 位数字验证码。";
  errorBox.hidden = false;
  codeInput.setAttribute("aria-invalid", "true");
  codeInput.setAttribute("aria-describedby", "error");
  codeInput.focus();
});

function send(message: PopupMessage): Promise<State> {
  return chrome.runtime.sendMessage(message);
}

function megabytes(bytes: number): string {
  return `${(bytes / 1024 / 1024).toFixed(0)} MB`;
}

let testExpiry: number | undefined;
let shownTest: State["test"];
let shownReferral: State["referral"];
let shownReceiptRef: string | undefined;
const refundReview = element("refund-review");

function hideShareCard(): void {
  element("share-card").hidden = true;
  element("share-download").hidden = true;
  element("share-download").removeAttribute("href");
}

function renderTest(state: State): void {
  const summary = element("test-summary");
  const list = element("test-results");
  const test = state.test;
  window.clearTimeout(testExpiry);
  shownTest = test && isFresh(test, Date.now() / 1000) ? test : undefined;
  if (shownTest) {
    testExpiry = window.setTimeout(() => {
      renderTest(state);
      if (state.session) renderWaysToEarn();
    }, (shownTest.at + TEST_WINDOW) * 1000 - Date.now() + 1);
  }

  summary.hidden = !test;
  const checking = element<HTMLButtonElement>("self-test").disabled;
  element("self-test").textContent = checking ? "正在检测…" : selfTestButtonLabel(Boolean(test));
  element("share").hidden = !shownTest;
  hideShareCard();
  const reports = state.reports;
  element("report-row").hidden = !shownTest || !state.session || !reports?.available;
  if (reports) {
    element("report-offer").textContent =
      `愿意的话，把这次结果计入公开状态页的汇总（只公开总数，不公开是谁），得 ${reports.reward_minutes} 分钟会员，每天一次。`;
  }
  if (!test) {
    list.replaceChildren();
    return;
  }
  const measured = new Date(test.at * 1000);
  const when = Number.isSafeInteger(test.at) && test.at > 0 && Number.isFinite(measured.getTime())
    ? measured.toLocaleString("zh-CN") : "时间未知";
  const note = test.retry === "failed" ? "本次检测失败，以下是上次结果。"
    : checking ? "正在检测…" : shownTest ? "" : "仅供参考，请重新检测。";
  summary.textContent = `${note}上次检测：${when} · ${test.viaNode ? "归途线路" : "直连"}`;
  list.replaceChildren(
    ...test.results.map((result) => {
      const item = document.createElement("li");
      const name = document.createElement("span");
      name.textContent = result.name;
      const status = document.createElement("span");
      status.textContent = resultLabel(test.viaNode, result.status, result.millis);
      status.className = result.status;
      status.dataset.status = result.status;
      item.dataset.service = result.id;
      item.append(name, status);
      return item;
    }),
  );
}

function show(name: keyof typeof views): void {
  if (name !== "code") codeInput.value = "";
  if (name === "main") element<HTMLFormElement>("form-email").reset();
  for (const [key, view] of Object.entries(views)) view.hidden = key !== name;
}

function renderError(state: State): void {
  errorBox.hidden = !state.error;
  const message = state.error && Object.hasOwn(ERROR_TEXT, state.error)
    ? ERROR_TEXT[state.error]
    : "暂时无法确认操作结果。请检查网络，重新打开归途查看状态。";
  errorBox.textContent = state.error ? errorLabel(message, state.wanted === true) : "";
}

function renderSignIn(state: State): void {
  if (state.pendingEmail) {
    element<HTMLInputElement>("email").value = state.pendingEmail;
    element<HTMLInputElement>("invite").value = state.pendingInvite ?? "";
    element("code-hint").textContent =
      `登录邮箱：${state.pendingEmail}。验证码 10 分钟内有效。同一邮箱每分钟最多申请一次。本地测试未配置邮件时，请查看 API 日志。`;
    const entering = views.code.hidden;
    show("code");
    if (entering) codeInput.focus();
  } else {
    const invite = element<HTMLInputElement>("invite");
    // Once the form is visible, an empty invitation can be an intentional edit.
    if (views.email.hidden && invite.value === "" && state.pendingInvite) invite.value = state.pendingInvite;
    const editing = !views.code.hidden;
    show("email");
    if (editing) element("email").focus();
  }
}

function render(state: State): void {
  clearCodeError();
  renderError(state);
  element("toggle").hidden = !state.session;
  renderTest(state);
  renderReferral(state);
  renderReceipt(state);
  window.clearTimeout(accountTimer);

  if (!state.session) {
    renderSignIn(state);
    return;
  }

  show("main");
  renderLine(state);
  renderAccount(state);
  renderAds(state);
  renderEarned(state);
  renderWaysToEarn();
}

let switching = false;

function renderLine(state: State): void {
  const toggle = element<HTMLButtonElement>("toggle");
  toggle.disabled = switching;
  const line = lineSwitch(state.enabled, state.wanted === true);
  toggle.setAttribute("aria-pressed", String(line.pressed));
  toggle.textContent = line.label;
  if (!switching) element("headline").textContent = line.headline;
  element("detail").textContent = state.enabled
    ? "只有下面这些服务走我们的线路。是否真的解锁，点下面的一键检测。"
    : "开启后，只有国内视频和音乐网站走我们的线路。";
  const route = element("route");
  route.textContent = state.enabled ? routeLabel(state.credential?.nodes ?? []) : "";
  route.hidden = route.textContent === "";

  element("services").hidden = Boolean(state.test);
  element("services").replaceChildren(
    ...state.services.map((service) => {
      const item = document.createElement("li");
      item.textContent = service.name;
      return item;
    }),
  );
}

let accountTimer: number | undefined;
let paymentTimer: number | undefined;

function renderAccount(state: State): void {
  const account = state.account;
  const now = Date.now() / 1000;
  const loading = state.loading ?? [];
  const failed = state.unavailable ?? {};
  const expired = account?.plan === "member" && !((account.member_until ?? 0) > now);
  const unknown = !account || failed.account || expired;
  element("account-email").textContent = account?.email ?? "";
  element("account-plan").textContent = loading.includes("account") ? "正在读取会员状态…"
    : unknown ? "暂时无法确认会员状态" : planLabel(account, now);
  element("account-usage").textContent = !account || loading.includes("account") || failed.account ? ""
    : account.daily_cap_bytes === null ? `今日已用 ${megabytes(account.used_today_bytes)}`
    : `今日已用 ${megabytes(account.used_today_bytes)} / ${megabytes(account.daily_cap_bytes)}`;
  element("upgrade-row").hidden = unknown || loading.includes("account") || !membershipEndsSoon(account, now);
  if (account?.member_until && account.member_until > now && account.plan === "member") {
    accountTimer = window.setTimeout(() => {
      renderAccount(state);
      renderWaysToEarn();
    }, Math.min(60000, (account.member_until - now) * 1000 + 1));
  }
  const rewards = ["ads", "earned", "referral", "reports"] as const;
  const wait = rewards.some((key) => loading.includes(key));
  const unavailable = rewards.some((key) => failed[key]);
  element("reward-sync").hidden = !wait && !unavailable;
  element("reward-sync").textContent = wait ? "正在读取奖励…" : "部分奖励暂不可用。";
  element("sync-retry").hidden = !SECTIONS.some((key) => !loading.includes(key) &&
    (failed[key] || (key === "account" && unknown)));
}

function renderAds(state: State): void {
  const ads = state.ads;
  element("ad-row").hidden = !ads?.available;
  if (ads) {
    element("ad-offer").textContent = `自愿看一个广告，得 ${ads.reward_minutes} 分钟会员（今天还可 ${ads.left_today} 次）`;
  }
}

function renderReferral(state: State): void {
  const referral = state.referral;
  element("referral").hidden = !referral;
  if (!referral || shownReferral?.code !== referral.code || shownReferral.link !== referral.link) {
    shownReferral = referral;
    element("copy-status").textContent = "";
    const manual = element<HTMLInputElement>("manual-invite");
    manual.hidden = true;
    manual.value = "";
  }
  if (referral) {
    element("copy-invite").textContent = referral.link ? "复制链接" : "复制邀请码";
    element("referral-code").textContent = referral.code;
    element("referral-offer").textContent = `朋友用你的邀请码注册并真正用上后，你们各得 ${referral.reward_days} 天会员。`;
    element("referral-counts").textContent = `已邀请 ${referral.invited} 位，已获得奖励 ${referral.rewarded} 次。`;
  }
}

function renderReceipt(state: State): void {
  const receipt = state.payments?.payments[0];
  window.clearTimeout(paymentTimer);
  const loading = state.loading?.includes("payments");
  const stale = loading || state.unavailable?.payments !== false;
  element("payment-sync").hidden = !stale;
  element("payment-sync").textContent = loading ? "正在读取订单…" : "订单暂不可用，无法确认退款资格。";
  const now = Date.now() / 1000;
  const ref = stale ? undefined : refundableRef(state.payments, now);
  if (!ref || ref !== shownReceiptRef) refundReview.hidden = true;
  shownReceiptRef = ref;
  element("receipt-row").hidden = !receipt;
  element("refund").hidden = !ref || !refundReview.hidden;
  if (receipt && state.payments) {
    if (ref) {
      const end = receipt.paid_at + state.payments.refund_days * 86400;
      paymentTimer = window.setTimeout(() => renderReceipt(state), Math.min(86400000, (end - now) * 1000 + 1));
    }
    const status = stale ? "上次同步" : receiptStatusLabel({ ...receipt, refundable: Boolean(ref) }, state.payments.refund_days);
    element("receipt").textContent = status ? `${receiptLabel(receipt)} · ${status}` : receiptLabel(receipt);
    element("refund-terms").textContent =
      `退款项目：${receiptLabel(receipt)}。退款成功后将扣除本次购买的 ${receipt.days} 天会员，保留已获得的奖励时长。每个账号只能退款一次。`;
  }
}

function renderEarned(state: State): void {
  const earned = state.earned;
  element("earned").hidden = !earned || earned.entries.length === 0;
  if (earned) {
    element("earned").querySelector("summary")!.textContent = `已获得 ${durationLabel(earned.total_seconds)} · 查看记录`;
    element("earned-list").replaceChildren(
      ...earned.entries.map((entry) => {
        const item = document.createElement("li");
        const what = document.createElement("span");
        const day = new Date(entry.at * 1000).toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" });
        what.textContent = `${day} ${earnedReasonLabel(entry.reason)}`;
        const amount = document.createElement("span");
        amount.textContent = `+${durationLabel(entry.seconds)}`;
        item.append(what, amount);
        return item;
      }),
    );
  }
}

/** Reads the rows the sections above have shown or hidden, so it runs after them. */
function renderWaysToEarn(): void {
  const freeWays = ["referral", "report-row", "ad-row"].filter((id) => !element(id).hidden).length;
  element("earn").hidden = freeWays === 0 && element("upgrade-row").hidden;
  element("earn").querySelector(":scope > summary")!.textContent = earnSummary(freeWays);
}

async function run(button: HTMLButtonElement, message: PopupMessage): Promise<void> {
  const buttons = views.code.contains(button) ? views.code.querySelectorAll("button") : [button];
  buttons.forEach((item) => (item.disabled = true));
  try {
    if (message.type === "set-enabled") switching = true;
    const state = await send(message);
    if (message.type === "set-enabled") switching = false;
    if (message.type === "self-test") button.disabled = false;
    render(state);
    if (state.pendingEmail && views.code.contains(button)) {
      if (message.type === "request-code" && !state.error) {
        element("code-hint").prepend("已重新申请验证码。");
        codeInput.value = "";
      }
      codeInput.focus();
    }
  } finally {
    if (message.type === "set-enabled") switching = false;
    buttons.forEach((item) => (item.disabled = false));
  }
}

function requestCode(button: HTMLButtonElement): void {
  const email = element<HTMLInputElement>("email").value;
  const invite = element<HTMLInputElement>("invite").value;
  void run(button, { type: "request-code", email, invite });
}

element<HTMLFormElement>("form-email").addEventListener("submit", (event) => {
  event.preventDefault();
  requestCode(element("send-code"));
});

element<HTMLButtonElement>("resend").addEventListener("click", (event) => {
  requestCode(event.currentTarget as HTMLButtonElement);
});

element<HTMLButtonElement>("copy-invite").addEventListener("click", async (event) => {
  const referral = shownReferral;
  if (!referral) return;
  const button = event.currentTarget as HTMLButtonElement;
  const invite = referral.link || referral.code;
  const status = element("copy-status");
  const manual = element<HTMLInputElement>("manual-invite");
  button.disabled = true;
  status.textContent = "";
  manual.hidden = true;
  manual.value = "";
  try {
    await navigator.clipboard.writeText(invite);
    if (shownReferral === referral) status.textContent = referral.link ? "已复制链接。" : "已复制邀请码。";
  } catch {
    if (shownReferral !== referral) return;
    status.textContent = "无法自动复制，请手动复制下方内容。";
    manual.value = invite;
    manual.hidden = false;
    manual.focus();
    manual.select();
  } finally {
    button.disabled = false;
  }
});

element<HTMLButtonElement>("share").addEventListener("click", () => {
  if (!shownTest || !isFresh(shownTest, Date.now() / 1000)) return;
  const canvas = element<HTMLCanvasElement>("share-card");
  drawShareCard(canvas, shareCard(shownTest, shownReferral));
  canvas.hidden = false;
  const download = element<HTMLAnchorElement>("share-download");
  download.href = canvas.toDataURL("image/png");
  download.hidden = false;
});

element<HTMLButtonElement>("change-email").addEventListener("click", (event) => {
  void run(event.currentTarget as HTMLButtonElement, { type: "change-email" });
});

element<HTMLFormElement>("form-code").addEventListener("submit", (event) => {
  event.preventDefault();
  void run(element("verify"), { type: "verify-code", code: codeInput.value });
});

element<HTMLButtonElement>("toggle").addEventListener("click", (event) => {
  const button = event.currentTarget as HTMLButtonElement;
  const enabled = button.getAttribute("aria-pressed") !== "true";
  element("headline").textContent = enabled ? "正在开启…" : "正在关闭…";
  void run(button, { type: "set-enabled", enabled });
});

element<HTMLButtonElement>("self-test").addEventListener("click", (event) => {
  const button = event.currentTarget as HTMLButtonElement;
  window.clearTimeout(testExpiry);
  shownTest = undefined;
  element("share").hidden = true;
  element("report-row").hidden = true;
  hideShareCard();
  button.textContent = "正在检测…";
  void run(button, { type: "self-test" });
});

element<HTMLButtonElement>("upgrade").addEventListener("click", (event) => {
  void run(event.currentTarget as HTMLButtonElement, { type: "upgrade", plan: "monthly" });
});

element("refund").addEventListener("click", () => {
  if (!shownReceiptRef) return;
  element("refund").hidden = true;
  refundReview.hidden = false;
  element("cancel-refund").focus();
});

element("cancel-refund").addEventListener("click", () => {
  refundReview.hidden = true;
  element("refund").hidden = false;
  element("refund").focus();
});

element("confirm-refund").addEventListener("click", (event) => {
  if (!shownReceiptRef || refundReview.hidden) return;
  refundReview.hidden = true;
  void run(event.currentTarget as HTMLButtonElement, { type: "refund", ref: shownReceiptRef });
});

element<HTMLButtonElement>("contribute").addEventListener("click", (event) => {
  void run(event.currentTarget as HTMLButtonElement, { type: "contribute-result" });
});

element<HTMLButtonElement>("watch-ad").addEventListener("click", (event) => {
  void run(event.currentTarget as HTMLButtonElement, { type: "watch-ad" });
});

element<HTMLButtonElement>("sign-out").addEventListener("click", (event) => {
  void run(event.currentTarget as HTMLButtonElement, { type: "sign-out" });
});

// Render the stored switch first. Refresh writes arrive independently, including while a request is stalled.
chrome.storage.local.onChanged.addListener(({ state }) => {
  if (state?.newValue && (state.oldValue?.loading?.length || state.newValue.loading?.length)) {
    render(state.newValue);
  }
});

element("sync-retry").addEventListener("click", () => void send({ type: "get-state" }));
void send({ type: "local-state" }).then((state) => {
  if (!state.session) return render(state);
  render({ ...state, loading: [...SECTIONS] });
  void send({ type: "get-state" });
});
