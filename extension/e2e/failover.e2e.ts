// What a real Chromium does with a chain of two nodes when the first one dies, is full, or hangs up.
// Run through scripts/e2e-failover.sh, which starts the API and says where the node binary is.
// Each test uses its own browser profile, because Chromium remembers a failed proxy for minutes.
import { chromium, expect, test, type BrowserContext, type Page, type Worker } from "@playwright/test";
import { spawn, type ChildProcess } from "node:child_process";
import { readFileSync } from "node:fs";
import net from "node:net";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dist = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../dist");
const apiLog = process.env.GUITU_API_LOG ?? "";
const nodeBinary = process.env.GUITU_PROXY_BIN ?? "";
const rulesFile = process.env.GUITU_RULES ?? "";

const FIRST = { host: "127.0.0.1", port: 28080 };
const SECOND = { host: "localhost", port: 28082 };
const LISTED_PAGES = [
  "https://www.bilibili.com/",
  "https://api.bilibili.com/x/web-interface/zone",
  "https://api.bilibili.com/x/web-interface/nav",
];

let context: BrowserContext;
let worker: Worker;
let nodes: ChildProcess[] = [];

function startNode(port: number, ...flags: string[]): ChildProcess {
  const node = spawn(nodeBinary, ["-listen", `127.0.0.1:${port}`, "-rules", rulesFile, ...flags], { stdio: "ignore" });
  nodes.push(node);
  return node;
}

async function stopNode(node: ChildProcess): Promise<void> {
  const exited = new Promise((resolve) => node.once("exit", resolve));
  node.kill("SIGKILL");
  await exited;
}

function listening(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const socket = net.connect(port, "127.0.0.1");
    socket.once("connect", () => resolve(true)).once("error", () => resolve(false));
    socket.once("close", () => socket.destroy());
  });
}

async function signInAndSwitchOn(email: string): Promise<Page> {
  const popup = await context.newPage();
  await popup.goto(`chrome-extension://${new URL(worker.url()).host}/popup.html`);
  await popup.fill("#email", email);
  await popup.click("#send-code");
  const code = () =>
    [...readFileSync(apiLog, "utf8").matchAll(/sign in code for (\S+): (\d{6})/g)]
      .filter((match) => match[1] === email)
      .pop()?.[2] ?? "";
  await expect.poll(code).toMatch(/^\d{6}$/);
  await popup.fill("#code", code());
  await popup.click("#verify");
  await popup.click("#toggle");
  await expect(popup.locator("#headline")).toHaveText("线路已开启");
  return popup;
}

/** Makes the chain exactly the given nodes, in this order, in both the routing script and the extension's state. */
async function forceChain(...chain: { host: string; port: number }[]): Promise<void> {
  const route = chain.map((node) => `PROXY ${node.host}:${node.port}`).join("; ");
  await worker.evaluate(
    async ({ wanted, nodes }) => {
      const current = await new Promise<chrome.types.ChromeSettingGetResult<chrome.proxy.ProxyConfig>>((resolve) =>
        chrome.proxy.settings.get({}, resolve),
      );
      const pac = (current.value.pacScript?.data ?? "").replace(/var ROUTE = .*;/, `var ROUTE = ${JSON.stringify(wanted)};`);
      await new Promise<void>((resolve) =>
        chrome.proxy.settings.set({ value: { mode: "pac_script", pacScript: { data: pac } }, scope: "regular" }, resolve),
      );
      const { state } = await chrome.storage.local.get("state");
      await chrome.storage.local.set({ state: { ...state, credential: { ...state.credential, nodes } } });
    },
    { wanted: route, nodes: chain.map((node) => ({ scheme: "http", ...node })) },
  );
}

async function preferredPort(): Promise<number> {
  return worker.evaluate(async () => (await chrome.storage.local.get("state")).state.credential.nodes[0].port);
}

async function load(url: string): Promise<string> {
  const page = await context.newPage();
  try {
    const response = await page.goto(url, { waitUntil: "domcontentloaded", timeout: 30_000 });
    return `loaded ${response?.status()}`;
  } catch (error) {
    return String(error).match(/net::\w+/)?.[0] ?? String(error);
  } finally {
    await page.close();
  }
}

/** Opens one tunnel through a node with the extension's own credential and keeps it open. */
async function holdTunnel(node: { host: string; port: number }): Promise<net.Socket> {
  const state = (await worker.evaluate(async () => (await chrome.storage.local.get("state")).state)) as {
    credential: { username: string; password: string };
  };
  const basic = Buffer.from(`${state.credential.username}:${state.credential.password}`).toString("base64");
  const socket = net.connect(node.port, "127.0.0.1");
  socket.write(
    `CONNECT www.bilibili.com:443 HTTP/1.1\r\nHost: www.bilibili.com:443\r\nProxy-Authorization: Basic ${basic}\r\n\r\n`,
  );
  const answer = await new Promise<string>((resolve) => socket.once("data", (data) => resolve(data.toString())));
  expect(answer).toContain("200");
  return socket;
}

test.beforeEach(async () => {
  expect(nodeBinary, "run this through scripts/e2e-failover.sh").not.toBe("");
  context = await chromium.launchPersistentContext("", {
    channel: "chromium",
    args: [`--disable-extensions-except=${dist}`, `--load-extension=${dist}`],
  });
  worker = context.serviceWorkers()[0] ?? (await context.waitForEvent("serviceworker"));
});

test.afterEach(async () => {
  await context?.close();
  await Promise.all(nodes.filter((node) => node.exitCode === null && node.signalCode === null).map(stopNode));
  nodes = [];
});

test("a node that dies in the middle of a session", async () => {
  const first = startNode(FIRST.port);
  const second = startNode(SECOND.port);
  await expect.poll(() => listening(FIRST.port)).toBe(true);
  await expect.poll(() => listening(SECOND.port)).toBe(true);
  await signInAndSwitchOn(`failover-kill-${Date.now()}@example.com`);
  await forceChain(FIRST, SECOND);

  const whileBothRun = await load(LISTED_PAGES[0]);
  await stopNode(first);
  const afterFirstDied = await load(LISTED_PAGES[1]);
  await stopNode(second);
  const afterBothDied = await load(LISTED_PAGES[2]);

  expect(whileBothRun).toMatch(/^loaded/);
  expect(afterFirstDied, "the browser should move to the second node").toMatch(/^loaded/);
  expect(afterBothDied, "with no node left, a listed site must fail and never load direct").not.toMatch(/^loaded/);
});

/** A stand in node that asks for the password like a real one, then hangs up without answering. */
function startNodeThatHangsUp(port: number): Promise<net.Server> {
  const server = net.createServer((socket) => {
    socket.on("error", () => undefined);
    socket.on("data", (data) => {
      if (data.toString().includes("Proxy-Authorization")) {
        socket.destroy();
      } else {
        socket.write(
          'HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm="guitu"\r\nContent-Length: 0\r\n\r\n',
        );
      }
    });
  });
  return new Promise((resolve) => server.listen(port, "127.0.0.1", () => resolve(server)));
}

test("a node that hangs up instead of answering is not skipped either", async () => {
  startNode(FIRST.port);
  startNode(SECOND.port);
  await expect.poll(() => listening(FIRST.port)).toBe(true);
  await expect.poll(() => listening(SECOND.port)).toBe(true);
  await signInAndSwitchOn(`failover-hangup-${Date.now()}@example.com`);
  await Promise.all(nodes.map(stopNode));
  nodes = [];
  const hangsUp = await startNodeThatHangsUp(FIRST.port);
  startNode(SECOND.port);
  await expect.poll(() => listening(SECOND.port)).toBe(true);
  await forceChain(FIRST, SECOND);

  const withASpareNode = await load(LISTED_PAGES[1]);
  hangsUp.close();

  expect(withASpareNode).toBe("net::ERR_EMPTY_RESPONSE");
});

// The browser itself never skips a node that answers 503, so the extension turns the chain after the failure.
test("a node that is full and answers 503 fails once, then the extension moves it back", async () => {
  startNode(FIRST.port, "-max-tunnels", "1");
  startNode(SECOND.port);
  await expect.poll(() => listening(FIRST.port)).toBe(true);
  await expect.poll(() => listening(SECOND.port)).toBe(true);
  await signInAndSwitchOn(`failover-full-${Date.now()}@example.com`);
  const held = await holdTunnel(FIRST);
  await forceChain(FIRST, SECOND);

  const firstTry = await load(LISTED_PAGES[1]);
  await expect.poll(preferredPort).toBe(SECOND.port);
  const reload = await load(LISTED_PAGES[1]);
  await forceChain(FIRST);
  const withNoSpareNode = await load(LISTED_PAGES[2]);
  held.destroy();

  expect(firstTry).toBe("net::ERR_TUNNEL_CONNECTION_FAILED");
  expect(reload, "the reload should go through the spare node").toMatch(/^loaded/);
  expect(withNoSpareNode, "with no spare there is nothing to turn to").toBe("net::ERR_TUNNEL_CONNECTION_FAILED");
});
