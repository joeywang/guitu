// Opens each service's pages directly (no node) and lists every host the pages request,
// marked with the rule that covers it: gate, media, or none.
// Usage, from extension/: node tools/observe-domains.mjs ../rules/rules.json
// It shows what the sites load for a visitor where this runs, which may differ inside China.
import { chromium } from "@playwright/test";
import { readFileSync } from "node:fs";

const PAGES = {
  bilibili: ["https://www.bilibili.com/", "https://www.bilibili.com/video/BV1GJ411x7h7"],
  "netease-music": [
    "https://music.163.com/",
    "https://music.163.com/#/song?id=186016",
    "https://music.163.com/outchain/player?type=2&id=186016&auto=1&height=66",
  ],
  "qq-music": ["https://y.qq.com/", "https://y.qq.com/n/ryqq/player"],
};
const SETTLE_MILLIS = 10_000;

function coveredBy(host, service) {
  const matches = (domain) => host === domain || host.endsWith(`.${domain}`);
  if (service.gate.some(matches)) return "gate";
  if (service.media.some(matches)) return "media";
  return "none";
}

const rules = JSON.parse(readFileSync(process.argv[2], "utf8"));
const browser = await chromium.launch({
  channel: "chromium",
  args: ["--autoplay-policy=no-user-gesture-required"],
});
const report = {};

for (const service of rules.services) {
  const hosts = new Map();
  const context = await browser.newContext();
  const page = await context.newPage();
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (!url.protocol.startsWith("http")) return;
    const seen = hosts.get(url.hostname) ?? { requests: 0, types: new Set() };
    seen.requests += 1;
    seen.types.add(request.resourceType());
    hosts.set(url.hostname, seen);
  });
  for (const url of PAGES[service.id] ?? []) {
    await page.goto(url, { waitUntil: "domcontentloaded", timeout: 45_000 }).catch((error) => {
      console.error(`${service.id}: ${url} did not load: ${String(error).split("\n")[0]}`);
    });
    await page.waitForTimeout(SETTLE_MILLIS);
    console.error(`${service.id}: ${url} ended at ${page.url()} titled "${await page.title().catch(() => "")}"`);
  }
  await context.close();
  report[service.id] = [...hosts.entries()]
    .map(([host, seen]) => ({
      host,
      requests: seen.requests,
      types: [...seen.types].sort().join(","),
      rule: coveredBy(host, service),
    }))
    .sort((a, b) => a.rule.localeCompare(b.rule) || b.requests - a.requests);
}
await browser.close();

for (const [id, rows] of Object.entries(report)) {
  console.log(`\n== ${id} ==`);
  for (const row of rows) console.log(`${row.rule.padEnd(5)} ${String(row.requests).padStart(4)}  ${row.host}  [${row.types}]`);
}
