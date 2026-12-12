import { build } from "esbuild";
import { cp, mkdir, rm } from "node:fs/promises";

await rm("dist", { recursive: true, force: true });
await mkdir("dist");
await build({
  entryPoints: ["src/background.ts", "src/popup.ts"],
  bundle: true,
  format: "esm",
  target: "chrome120",
  outdir: "dist",
});
await cp("manifest.json", "dist/manifest.json");
await cp("popup.html", "dist/popup.html");
console.log("built dist/");
