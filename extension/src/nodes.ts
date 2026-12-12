import type { Node } from "./types";

/** The first node is the one we chose, not proof of which one the browser used after a failover. */
export function routeLabel(nodes: Node[]): string {
  if (nodes.length === 0) return "";
  if (nodes.length === 1) return `线路：${nodes[0].host}`;
  return `首选线路：${nodes[0].host}（另有 ${nodes.length - 1} 条备用）`;
}

/** Fastest first. `ping` resolves with the time a node took to answer, in milliseconds, and rejects when it did not. */
export async function orderNodes(nodes: Node[], ping: (node: Node) => Promise<number>): Promise<Node[]> {
  if (nodes.length < 2) return nodes;
  const timed = await Promise.all(
    nodes.map(async (node) => ({ node, millis: await ping(node).catch(() => Number.POSITIVE_INFINITY) })),
  );
  // Array.prototype.sort is stable, so nodes that did not answer keep the API's order.
  return timed.sort((a, b) => (a.millis === b.millis ? 0 : a.millis < b.millis ? -1 : 1)).map(({ node }) => node);
}
