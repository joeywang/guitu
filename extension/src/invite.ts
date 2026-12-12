const INVITE_PATH = /^\/i\/([0-9a-z]+-[0-9a-f]{6})$/i;

/** The invite code carried by the address of one of our API's invite pages, or nothing for any other address. */
export function inviteCodeFromUrl(url: string, apiOrigin: string): string | undefined {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return undefined;
  }
  if (parsed.origin !== apiOrigin) return undefined;
  return INVITE_PATH.exec(parsed.pathname)?.[1].toUpperCase();
}
