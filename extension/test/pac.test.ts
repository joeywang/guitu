import { describe, expect, it } from "vitest";
import { buildPac } from "../src/pac";

function evaluate(pac: string): (url: string, host: string) => string {
  return new Function(`${pac}; return FindProxyForURL;`)();
}

const nodes = [
  { scheme: "https", host: "sh1.example.net", port: 443 },
  { scheme: "http", host: "127.0.0.1", port: 8080 },
];

describe("buildPac", () => {
  const find = evaluate(buildPac(["bilibili.com", "music.163.com"], nodes));

  it("routes a listed domain and its subdomains through the nodes in order", () => {
    const expected = "HTTPS sh1.example.net:443; PROXY 127.0.0.1:8080";
    expect(find("https://bilibili.com/", "bilibili.com")).toBe(expected);
    expect(find("https://api.bilibili.com/x", "api.bilibili.com")).toBe(expected);
    expect(find("https://music.163.com/", "MUSIC.163.COM")).toBe(expected);
  });

  it("sends everything else direct", () => {
    expect(find("https://example.com/", "example.com")).toBe("DIRECT");
    expect(find("https://163.com/", "163.com")).toBe("DIRECT");
    expect(find("https://evilbilibili.com/", "evilbilibili.com")).toBe("DIRECT");
    expect(find("https://bilibili.com.evil.io/", "bilibili.com.evil.io")).toBe("DIRECT");
  });

  it("never falls back to a direct connection for a routed domain", () => {
    expect(find("https://bilibili.com/", "bilibili.com")).not.toContain("DIRECT");
  });

  it("embeds domains as data so a hostile entry cannot inject script", () => {
    const hostile = evaluate(buildPac(['x"]; globalThis.pwned = true; ["'], nodes));
    hostile("https://example.com/", "example.com");
    expect((globalThis as Record<string, unknown>).pwned).toBeUndefined();
  });

  it("sends everything direct when there are no nodes", () => {
    const noNodes = evaluate(buildPac(["bilibili.com"], []));
    expect(noNodes("https://bilibili.com/", "bilibili.com")).toBe("DIRECT");
  });
});
