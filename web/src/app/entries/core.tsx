import { brandAsset, localBrandEnabled } from "@platform/programAsset";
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
  brandAsset,
  assetPrefix: "/core-assets",
  localBrand: localBrandEnabled,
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
