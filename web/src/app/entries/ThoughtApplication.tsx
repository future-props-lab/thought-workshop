import {
  lazy,
  startTransition,
  useCallback,
  useEffect,
  useRef,
  useState,
} from "react";
import { useStudioSession } from "@app/StudioSession";
import { WorkshopUtilities } from "@app/layout/StudioGlobalHeader";
import {
  AmadeusPageProvider,
  AmadeusWorkspace,
} from "@features/amadeus/PageProvider";
import {
  useAccountId,
  useAccountPermission,
} from "@platform/auth/AccountAccess";
import { RuntimeAccessProvider } from "@features/accounts/RuntimeAccessProvider";
import type { KnowledgeSection } from "@features/thought-workshop/KnowledgeSections";
import type { NavigationGuard } from "@features/thought-workshop/NoteEditorPane";
import { THOUGHT_WORKSHOP_MODULE as thought } from "@features/thought-workshop/module";
import { NavigationProtection } from "@shared/ui/NavigationProtection";
import { useNavigationProtection } from "@shared/ui/navigationGuards";
import { ApplicationUpdate } from "./ApplicationUpdate";
import { ApplicationPage } from "@app/layout/ApplicationPage";
import { guardedNavigation } from "@shared/ui/navigationGuards";
import "@app/layout/workshop-shell.css";

const ThoughtWorkshopPage = lazy(thought.pages.notes);
const ReadOnly = lazy(() =>
  import("@features/thought-workshop/ThoughtReadOnlyPage").then((module) => ({
    default: module.ThoughtReadOnlyPage,
  })),
);
const Community = lazy(() =>
  import("@features/thought-workshop/community/KnowledgeCommunityPage").then(
    (module) => ({ default: module.KnowledgeCommunityPage }),
  ),
);
const Official = lazy(() =>
  import("@features/thought-workshop/community/LegacyOfficialPage").then(
    (module) => ({ default: module.LegacyOfficialPage }),
  ),
);
const sectionPages: Record<KnowledgeSection, string> = {
  private: "thought-workshop-notes",
  community: "thought-workshop-community",
  published: "thought-workshop-published",
  favorites: "thought-workshop-favorites",
};

function currentPath() {
  return location.pathname + location.search + location.hash;
}

function ThoughtContent() {
  // All authenticated pages participate, including ordinary browser tabs.
  const owner = useAccountId();
  const writable = useAccountPermission("content.write");
  const protection = useNavigationProtection();
  const removeGuard = useRef<(() => void) | undefined>(undefined);
  const [path, setPath] = useState(currentPath);
  const registerNavigationGuard = useCallback<NavigationGuard>(
    (guard) => {
      removeGuard.current?.();
      removeGuard.current = guard ? protection?.register(guard) : undefined;
    },
    [protection],
  );
  useEffect(() => () => removeGuard.current?.(), []);
  useEffect(() => {
    const pop = () => {
      const next = currentPath();
      const resume = (deferred = false) => {
        if (currentPath() !== next) history.pushState({}, "", next);
        if (deferred) setPath(next);
        else startTransition(() => setPath(next));
      };
      if (protection?.protect(() => resume(true)))
        history.pushState({}, "", path);
      else resume();
    };
    window.addEventListener("popstate", pop);
    return () => window.removeEventListener("popstate", pop);
  }, [path, protection]);
  const navigate = (page: string, project?: string, document?: string) => {
    const next = thought.pathFor(page, project, document);
    if (!next || next === currentPath()) return;
    let deferred = false;
    deferred = guardedNavigation(() => {
      history.pushState({}, "", next);
      if (deferred) setPath(next);
      else startTransition(() => setPath(next));
    });
  };
  const section = (value: KnowledgeSection) => navigate(sectionPages[value]);
  const back = () => guardedNavigation(() => location.assign("/core/"), true);
  const route = thought.matchPath(new URL(path, location.origin).pathname);
  if (!route)
    return (
      <section className="independent-not-found">
        <h1>页面不存在</h1>
        <a href="/apps/thought-workshop">返回思绪工坊</a>
      </section>
    );
  const { page, projectId, documentId } = route;
  const utilityBar =
    page === sectionPages.private ? <WorkshopUtilities /> : undefined;
  const communitySection =
    page === sectionPages.community
      ? "community"
      : page === sectionPages.favorites
        ? "favorites"
        : page === sectionPages.published
          ? "published"
          : undefined;
  if (communitySection)
    return (
      <Community
        section={communitySection}
        publication={projectId}
        noteId={documentId}
        navigate={section}
        onOpen={(publication, document) =>
          navigate(sectionPages.community, publication, document)
        }
        onOpenNote={(project) => navigate("thought-workshop-editor", project)}
        onBack={back}
        registerNavigationGuard={registerNavigationGuard}
      />
    );
  if (page === "thought-workshop-official")
    return (
      <Official
        key={owner}
        libraryId={projectId}
        documentId={documentId}
        onOpen={(publication, document) =>
          navigate(sectionPages.community, publication, document)
        }
        onBack={() => section("community")}
      />
    );
  if (!writable)
    return (
      <ReadOnly
        key={owner}
        projectId={projectId}
        documentId={documentId}
        utilityBar={<WorkshopUtilities />}
        onBack={back}
        onNavigateSection={section}
        onOpenOfficial={(id) => navigate("thought-workshop-official", id)}
        onOpen={(project, document) =>
          navigate(
            project ? "thought-workshop-editor" : sectionPages.private,
            project,
            document,
          )
        }
      />
    );
  return (
    <ThoughtWorkshopPage
      key={owner}
      page={page}
      projectId={projectId}
      noteId={documentId}
      utilityBar={utilityBar}
      onNavigateSection={section}
      onOpenOfficial={(id) => navigate("thought-workshop-official", id)}
      onNavigate={(project, document, replace) => {
        const nextPage = project
          ? "thought-workshop-editor"
          : sectionPages.private;
        if (replace) {
          const next = thought.pathFor(nextPage, project, document);
          if (next) {
            history.replaceState({}, "", next);
            setPath(next);
          }
        } else navigate(nextPage, project, document);
      }}
      onBack={back}
      registerNavigationGuard={registerNavigationGuard}
    />
  );
}

export default function ThoughtApplication() {
  const session = useStudioSession();
  const assistantOnly = location.pathname.replace(/\/+$/, "") === "/amadeus";
  return (
    <RuntimeAccessProvider>
      <AmadeusPageProvider
        key={session.me.user.id}
        session={session}
        workspaceOnly={assistantOnly}
      >
        <NavigationProtection>
          <ApplicationUpdate />
          {assistantOnly ? (
            <AmadeusWorkspace session={session} />
          ) : (
            <ApplicationPage>
              <ThoughtContent />
            </ApplicationPage>
          )}
        </NavigationProtection>
      </AmadeusPageProvider>
    </RuntimeAccessProvider>
  );
}
