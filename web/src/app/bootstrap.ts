import { startWorkshop } from "@fpl/loading/boot";
import { brandAsset, localBrandEnabled } from "@platform/programAsset";

void startWorkshop({
  icon: localBrandEnabled ? brandAsset : undefined,
  rootPath: "/apps/thought-workshop",
  loadCore: () => import("./entries/core"),
  loadWorkshop: () => import("./entries/thought"),
});
