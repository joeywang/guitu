import { describe, expect, it } from "vitest";
import { inviteCodeFromUrl } from "../src/invite";

const origin = "http://127.0.0.1:8787";

describe("inviteCodeFromUrl", () => {
  it("reads the code from an invite page of our API, in capitals", () => {
    expect(inviteCodeFromUrl(`${origin}/i/1a-9c676f`, origin)).toBe("1A-9C676F");
  });

  it("ignores a query string and a fragment", () => {
    expect(inviteCodeFromUrl(`${origin}/i/1-9C676F?from=wechat#top`, origin)).toBe("1-9C676F");
  });

  it("gives nothing for another page of our API", () => {
    expect(inviteCodeFromUrl(`${origin}/status`, origin)).toBeUndefined();
  });

  it("gives nothing for the same path on someone else's site", () => {
    expect(inviteCodeFromUrl("https://evil.example/i/1-9C676F", origin)).toBeUndefined();
  });

  it("gives nothing for something that does not look like a code", () => {
    expect(inviteCodeFromUrl(`${origin}/i/<script>`, origin)).toBeUndefined();
    expect(inviteCodeFromUrl(`${origin}/i/1-9C676F/extra`, origin)).toBeUndefined();
  });

  it("gives nothing for text that is not an address", () => {
    expect(inviteCodeFromUrl("not a url", origin)).toBeUndefined();
  });
});
