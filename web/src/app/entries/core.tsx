import { lazy } from "react";
import { fileBrowser } from "@platform/fileBrowser";
import { createRoot } from "react-dom/client";
import { CoreWorkspace, configureCorePlatform } from "@fpl/core-ui";
import "@fpl/core-ui/style.css";
const ProductHome = lazy(
  () => import("@features/thought-workshop/home/ThoughtHome"),
);
configureCorePlatform({
  apiPrefix: "/v1/core",
  routePrefix: "/core",
  csrfCookie: "dsh_thought_workshop_csrf",
  brandAsset: import.meta.env.VITE_FPL_LOCAL_BRAND === "1"
    ? "/brand/thought-workshop-mark.png"
    : "/app-icon.svg",
  assetPrefix: "/core-assets",
  localBrand: import.meta.env.VITE_FPL_LOCAL_BRAND === "1",
  product: {
    application: "dsh-thought-workshop",
    fileBrowser,
    name: "思绪工坊",
    projectsUrl: "/apps/thought-workshop",
  },
});
createRoot(document.getElementById("root")!).render(
  <CoreWorkspace home={ProductHome} />,
);
