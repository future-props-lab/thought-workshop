import { createFileBrowserAdapter } from "@fpl/core-ui/files";
import { requestApi } from "@platform/api/client";

export const fileBrowser = createFileBrowserAdapter({
  id: "thought-workshop",
  request: requestApi,
  projectFiles: "references",
});
