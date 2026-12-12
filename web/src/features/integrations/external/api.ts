import type { components } from "@generated/api";
import { api, unwrap } from "@platform/api/client";

export type ExternalConnection = components["schemas"]["ExternalConnectionOut"];

export const getExternalConnections = async () =>
  unwrap(await api.GET("/v1/integrations/external-connections"));

export const checkExternalTarget = async (id: string, url: string) =>
  unwrap(
    await api.POST(
      "/v1/integrations/external-connections/{connection_id}/target-check",
      { params: { path: { connection_id: id } }, body: { url } },
    ),
  );
