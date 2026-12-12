import { describe, expect, it } from "vitest";
import { orderNodes, routeLabel } from "../src/nodes";
import type { Node } from "../src/types";

const shanghai: Node = { scheme: "https", host: "sh1.example.net", port: 443 };
const guangzhou: Node = { scheme: "https", host: "gz1.example.net", port: 443 };
const beijing: Node = { scheme: "https", host: "bj1.example.net", port: 443 };

function pingTaking(millisByHost: Record<string, number | Error>) {
  return async (node: Node) => {
    const outcome = millisByHost[node.host];
    if (outcome instanceof Error) throw outcome;
    return outcome;
  };
}

describe("routeLabel", () => {
  it("names the only node", () => {
    expect(routeLabel([shanghai])).toBe("线路：sh1.example.net");
  });

  it("names the first node as preferred and counts the spares, since the browser may have moved on", () => {
    expect(routeLabel([guangzhou, shanghai, beijing])).toBe("首选线路：gz1.example.net（另有 2 条备用）");
  });

  it("says nothing when there is no node", () => {
    expect(routeLabel([])).toBe("");
  });
});

describe("orderNodes", () => {
  it("puts the node that answers fastest first", async () => {
    const ping = pingTaking({ "sh1.example.net": 300, "gz1.example.net": 80, "bj1.example.net": 150 });

    const ordered = await orderNodes([shanghai, guangzhou, beijing], ping);

    expect(ordered.map((node) => node.host)).toEqual(["gz1.example.net", "bj1.example.net", "sh1.example.net"]);
  });

  it("keeps a node that did not answer, but last, so it is used again once it recovers", async () => {
    const ping = pingTaking({
      "sh1.example.net": new Error("unreachable"),
      "gz1.example.net": 200,
      "bj1.example.net": new Error("unreachable"),
    });

    const ordered = await orderNodes([shanghai, guangzhou, beijing], ping);

    expect(ordered.map((node) => node.host)).toEqual(["gz1.example.net", "sh1.example.net", "bj1.example.net"]);
  });

  it("does not measure when there is nothing to choose between", async () => {
    let pings = 0;
    const ordered = await orderNodes([shanghai], async () => pings++);

    expect(ordered).toEqual([shanghai]);
    expect(pings).toBe(0);
  });
});
