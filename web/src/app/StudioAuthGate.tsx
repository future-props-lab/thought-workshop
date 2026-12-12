import { createWorkshopAuthGate } from "@fpl/core-ui/auth";
import type { components } from "@generated/api";
import { requestApi } from "@platform/api/client";
import { APPLICATION_ID, applySessionHeaders } from "@platform/api/studioAuth";
import { LoadingState } from "@shared/ui/LoadingState";

export const { StudioAuthGate, useStudioSession } = createWorkshopAuthGate<
  components["schemas"]["AuthMeOut"]
>({
  application: APPLICATION_ID,
  entryPath: "/apps/thought-workshop",
  title: "思绪工坊",
  applySessionHeaders,
  editor: { request: requestApi, legacySupport: true },
  LoadingState,
});
