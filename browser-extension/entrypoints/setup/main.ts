import { browser } from "wxt/browser";
import {
  RELEASES_URL,
  GETTING_STARTED_URL,
  HELPER_GUIDE_URL,
  CLI_INSTALL_URL,
  helperCommand,
} from "../../lib/setup";
import "./style.css";
const link = (id: string, href: string) => {
  (document.getElementById(id) as HTMLAnchorElement).href = href;
};
link("download", RELEASES_URL);
link("getting-started", GETTING_STARTED_URL);
link("helper-guide", HELPER_GUIDE_URL);
link("cli-install", CLI_INSTALL_URL);
document.getElementById("extension-id")!.textContent = browser.runtime.id;
document.getElementById("install-command")!.textContent = helperCommand(
  import.meta.env.BROWSER,
  browser.runtime.id,
);

document.getElementById("chromium-hint")!.hidden =
  import.meta.env.BROWSER === "firefox";
