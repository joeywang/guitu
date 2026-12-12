import type { Node } from "./types";

function directive(node: Node): string {
  const keyword = node.scheme === "https" ? "HTTPS" : "PROXY";
  return `${keyword} ${node.host}:${node.port}`;
}

// Routed domains get no DIRECT fallback: a dead node must fail visibly, not show the foreign site.
export function buildPac(domains: string[], nodes: Node[]): string {
  const route = nodes.length > 0 ? nodes.map(directive).join("; ") : "DIRECT";
  return `
var DOMAINS = ${JSON.stringify(domains.map((domain) => domain.toLowerCase()))};
var ROUTE = ${JSON.stringify(route)};
function FindProxyForURL(url, host) {
  host = host.toLowerCase();
  for (var i = 0; i < DOMAINS.length; i++) {
    var domain = DOMAINS[i];
    if (host === domain || host.slice(-(domain.length + 1)) === "." + domain) {
      return ROUTE;
    }
  }
  return "DIRECT";
}`;
}
