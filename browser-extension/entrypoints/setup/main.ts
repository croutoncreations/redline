import { browser } from "wxt/browser";
import {
  RELEASES_URL,
  GETTING_STARTED_URL,
  HELPER_GUIDE_URL,
  CLI_INSTALL_URL,
  helperCommand,
  browserSettingsURL,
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
try {
  document.getElementById("install-command")!.textContent = helperCommand(
    import.meta.env.BROWSER,
    browser.runtime.id,
  );
} catch {
  document.getElementById("install-command")!.textContent =
    "This extension ID is not supported. Install an official Redline Session Helper build.";
}
const firefox = import.meta.env.BROWSER === "firefox";
document.getElementById("chromium-hint")!.hidden = firefox;
const picker = document.getElementById("browser") as HTMLSelectElement;
document.getElementById("browser-choice")!.hidden = firefox;
let platformOS: string | null = null;
let validSettingsLink = false;
const renderPlatform = (initializeAdvanced = false) => {
  const mac = platformOS === "mac" && validSettingsLink;
  document.getElementById("mac-setup")!.hidden = !mac;
  if (!mac || initializeAdvanced)
    (document.getElementById("advanced") as HTMLDetailsElement).open = !mac;
};
const updateSettingsLink = () => {
  try {
    link(
      "open-settings",
      browserSettingsURL(
        firefox ? "firefox" : picker.value,
        browser.runtime.id,
      ),
    );
    validSettingsLink = true;
  } catch {
    (
      document.getElementById("open-settings") as HTMLAnchorElement
    ).removeAttribute("href");
    validSettingsLink = false;
  }
  renderPlatform();
};
picker.addEventListener("change", updateSettingsLink);
updateSettingsLink();
void browser.runtime
  .getPlatformInfo()
  .then(({ os }) => {
    platformOS = os;
    renderPlatform(true);
  })
  .catch(() => {
    platformOS = null;
    renderPlatform(true);
  });
