import {
  browserFile,
  browserJson,
  createFileBrowserAdapter,
  referencedBrowserFiles,
  type FileBrowserItem,
  type FileBrowserPage,
} from "@fpl/core-ui/files";
import { requestApi } from "@platform/api/client";
type Row = Record<string, unknown>;
const read = <T>(path: string, signal?: AbortSignal) =>
  browserJson<T>(requestApi, path, { signal });
const write = (
  path: string,
  method: string,
  body?: unknown,
  signal?: AbortSignal,
) =>
  browserJson(requestApi, path, {
    method,
    signal,
    ...(body
      ? {
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        }
      : {}),
  });
const projects = async (signal?: AbortSignal) =>
  (
    await read<{ items: Array<{ id: string; title?: string; name?: string }> }>(
      "/v1/app/file-projects",
      signal,
    )
  ).items.map((p) => ({ id: p.id, title: p.title || p.name || p.id }));
export const fileBrowser = createFileBrowserAdapter({
  id: "thought-workshop",
  request: requestApi,
  projects,
  projectFiles: {
    async browse(projectId, signal): Promise<FileBrowserPage> {
      await read(
        `/v1/thought-workshop/knowledge-bases/${encodeURIComponent(projectId)}`,
        signal,
      );
      const summaries: Array<{ id: string }> = [];
      let offset = 0;
      for (;;) {
        const page = await read<{
          items: Array<{ id: string }>;
          total: number;
        }>(
          "/v1/thought-workshop/notes?" +
            new URLSearchParams({
              knowledge_base_id: projectId,
              view: "all",
              limit: "100",
              offset: String(offset),
            }),
          signal,
        );
        summaries.push(...page.items);
        offset += page.items.length;
        if (!page.items.length || offset >= page.total) break;
      }
      const documents: unknown[] = [];
      for (let i = 0; i < summaries.length; i += 4) {
        const notes = await Promise.all(
          summaries
            .slice(i, i + 4)
            .map((note) =>
              read<{ document: unknown }>(
                `/v1/thought-workshop/notes/${encodeURIComponent(note.id)}`,
                signal,
              ),
            ),
        );
        documents.push(...notes.map((note) => note.document));
      }
      return {
        items: await referencedBrowserFiles(
          requestApi,
          documents,
          projectId,
          signal,
        ),
        breadcrumbs: [],
      };
    },
  },
});
