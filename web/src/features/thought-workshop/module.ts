import {
  THOUGHT_WORKSHOP_DEFINITION,
  type ApplicationDefinition,
} from "@features/applications";
import { BookOpen } from "lucide-react";
import type { WorkshopModule } from "@fpl/navigation";
import { officialPath } from "./community/legacyReference";

const moduleDefinition = {
  definition: THOUGHT_WORKSHOP_DEFINITION,
  supportsProjects: true,
  shell: "thought-workshop",
  shellConfig: {
    className: "thought-shell",
    subtitle: "Thought Workshop",
    backSubtitle: "思绪工坊",
    navigation: [
      {
        page: "thought-workshop-notes",
        label: "知识库",
        icon: BookOpen,
        activePages: ["thought-workshop-notes", "thought-workshop-editor"],
      },
    ],
  },
  matchPath(pathname: string) {
    const community = pathname.match(
      /^\/apps\/thought-workshop\/community(?:\/([^/]+)(?:\/documents\/([^/]+))?)?\/?$/,
    );
    if (community)
      return {
        page: "thought-workshop-community",
        projectId: community[1] ? decodeURIComponent(community[1]) : undefined,
        documentId: community[2] ? decodeURIComponent(community[2]) : undefined,
      };
    if (/^\/apps\/thought-workshop\/favorites\/?$/.test(pathname))
      return { page: "thought-workshop-favorites" };
    if (/^\/apps\/thought-workshop\/published\/?$/.test(pathname))
      return { page: "thought-workshop-published" };
    const official = pathname.match(
      /^\/apps\/thought-workshop\/official-knowledge-bases\/([^/]+)(?:\/documents\/([^/]+))?\/?$/,
    );
    if (official)
      return {
        page: "thought-workshop-official",
        projectId: decodeURIComponent(official[1]),
        documentId: official[2] ? decodeURIComponent(official[2]) : undefined,
      };
    const legacy = pathname.match(
      /^\/apps\/thought-workshop\/notes\/([^/]+)\/?$/,
    );
    if (legacy)
      return {
        page: "thought-workshop-legacy",
        documentId: decodeURIComponent(legacy[1]),
      };
    const match = pathname.match(
      /^\/apps\/thought-workshop\/knowledge-bases\/([^/]+)(?:\/documents\/([^/]+))?\/?$/,
    );
    if (match)
      return {
        page: "thought-workshop-editor",
        projectId: decodeURIComponent(match[1]),
        documentId: match[2] ? decodeURIComponent(match[2]) : undefined,
      };
    if (/^\/apps\/thought-workshop\/?$/.test(pathname))
      return { page: "thought-workshop-notes" };
    return undefined;
  },
  pathFor(page: string, projectId?: string, documentId?: string) {
    if (page === "thought-workshop-community")
      return `/apps/thought-workshop/community${projectId ? `/${encodeURIComponent(projectId)}${documentId ? `/documents/${encodeURIComponent(documentId)}` : ""}` : ""}`;
    if (page === "thought-workshop-favorites")
      return "/apps/thought-workshop/favorites";
    if (page === "thought-workshop-published")
      return "/apps/thought-workshop/published";
    if (page === "thought-workshop-official" && projectId)
      return officialPath(projectId, documentId);
    if (page === "thought-workshop-editor" && projectId)
      return `/apps/thought-workshop/knowledge-bases/${encodeURIComponent(projectId)}${documentId ? `/documents/${encodeURIComponent(documentId)}` : ""}`;
    if (page === "thought-workshop-legacy" && documentId)
      return `/apps/thought-workshop/notes/${encodeURIComponent(documentId)}`;
    if (page === "thought-workshop-notes") return "/apps/thought-workshop";
    return undefined;
  },
  pages: {
    notes: () =>
      import("./ThoughtWorkshopPage").then((m) => ({
        default: m.ThoughtWorkshopPage,
      })),
  },
} as const;

export const THOUGHT_WORKSHOP_MODULE =
  moduleDefinition satisfies WorkshopModule<ApplicationDefinition>;
