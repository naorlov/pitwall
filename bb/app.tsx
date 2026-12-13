// The page bb shows in its sidebar as "Pitwall".
import { definePluginApp } from "@get-bb/plugin-sdk/app";
import { PANEL_PATH } from "./views/page-state";
import { PitwallPage } from "./views/page";
import { PitwallSidebar } from "./views/sidebar";

export default definePluginApp((app) => {
  app.slots.navPanel({
    id: "pitwall",
    title: "Pitwall",
    icon: "Radar",
    path: PANEL_PATH,
    component: PitwallPage,
    experimental_sidebar: PitwallSidebar,
  });
});
