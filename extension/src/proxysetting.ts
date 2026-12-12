/** The error code shown when another extension controls the browser's proxy setting. */
export const PROXY_TAKEN = "proxy_taken";

/** The part of `chrome.proxy.settings` used here. */
export interface BrowserProxySettings {
  set(details: { value: { mode: "pac_script"; pacScript: { data: string } }; scope: "regular" }, done: () => void): void;
  clear(details: { scope: "regular" }, done: () => void): void;
  get(details: { incognito: boolean }, done: (details: { levelOfControl: string }) => void): void;
}

export function ownsProxySetting(levelOfControl: string): boolean {
  return levelOfControl === "controlled_by_this_extension";
}

/**
 * The browser accepts a routing script even while another extension's setting wins over it, so after
 * each set the browser is asked who controls the setting.
 */
export function createProxySetting(settings: BrowserProxySettings, lastError: () => string | undefined) {
  return {
    set: (pac: string) =>
      new Promise<void>((resolve, reject) => {
        settings.set({ value: { mode: "pac_script", pacScript: { data: pac } }, scope: "regular" }, () => {
          const failure = lastError();
          if (failure !== undefined) return reject(new Error(failure));
          settings.get({ incognito: false }, ({ levelOfControl }) =>
            ownsProxySetting(levelOfControl) ? resolve() : reject(new Error(PROXY_TAKEN)),
          );
        });
      }),
    clear: () => new Promise<void>((resolve) => settings.clear({ scope: "regular" }, resolve)),
    owned: () =>
      new Promise<boolean>((resolve) =>
        settings.get({ incognito: false }, ({ levelOfControl }) => resolve(ownsProxySetting(levelOfControl))),
      ),
  };
}
