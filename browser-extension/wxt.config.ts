import { defineConfig } from "wxt";

export default defineConfig({
  manifestVersion: 3,
  manifest: ({ browser }) => ({
    name: "Redline Session Helper",
    description:
      "Connect API credit dashboard sessions to Redline on this computer.",
    permissions: [
      "nativeMessaging",
      "cookies",
      "webRequest",
      "storage",
      "alarms",
    ],
    // PNGs come from scripts/generate-icons.mjs (public/icon/*.png).
    action: {
      default_icon: {
        16: "icon/16.png",
        32: "icon/32.png",
        48: "icon/48.png",
        128: "icon/128.png",
      },
    },
    host_permissions: [
      "https://platform.claude.com/*",
      "https://console.anthropic.com/*",
      "https://platform.openai.com/*",
      "https://api.openai.com/*",
    ],
    ...(browser === "firefox"
      ? {
          browser_specific_settings: {
            gecko: {
              id: "redline-session-helper@redline.local",
              strict_min_version: "128.0",
              data_collection_permissions: { required: ["none"] },
            },
          },
        }
      : {}),
  }),
});
