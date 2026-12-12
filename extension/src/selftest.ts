import type { Probe, Service, TestResult, TestStatus } from "./types";

function matches(pattern: string, body: string): boolean {
  try {
    return pattern !== "" && new RegExp(pattern).test(body);
  } catch {
    return false;
  }
}

export function classify(body: string, probe: Probe): TestStatus {
  if (matches(probe.unlocked, body)) return "unlocked";
  if (matches(probe.blocked, body)) return "blocked";
  return "unknown";
}

async function testOne(
  service: Service,
  fetchText: (url: string) => Promise<string>,
  nowMillis: () => number,
): Promise<TestResult> {
  const result = { id: service.id, name: service.name };
  if (!service.probe) return { ...result, status: "untested" };
  const started = nowMillis();
  let status: TestStatus;
  try {
    status = classify(await fetchText(service.probe.url), service.probe);
  } catch {
    status = "error";
  }
  return { ...result, status, millis: Math.round(nowMillis() - started) };
}

export async function runSelfTest(
  services: Service[],
  fetchText: (url: string) => Promise<string>,
  nowMillis: () => number,
): Promise<TestResult[]> {
  return Promise.all(services.map((service) => testOne(service, fetchText, nowMillis)));
}
