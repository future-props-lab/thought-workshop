import { getEditorSessionId, useEditorSave } from "@fpl/core-ui/lifecycle";
import { APPLICATION_ID } from "@platform/api/studioAuth";
import { ApiError } from "@platform/api/errors";
import { useDocumentAccess } from "../DocumentAccess";
import { useEffect, useRef } from "react";
import {
  useAccountId,
  useAccountPermission,
} from "@platform/auth/AccountAccess";
import { getReading, recordReading } from "./api";

function reportFailure(error: unknown) {
  // Never include the document title, text or the server response.
  console.warn(
    "阅读位置同步失败",
    error instanceof ApiError ? error.status : "请求失败",
  );
}

export function useReadingPosition(
  resourceId: string | undefined,
  title: string,
  revision: number | null = null,
  contentReady = true,
) {
  const access = useDocumentAccess();
  const root = useRef<HTMLElement | null>(null);
  const user = useAccountId();
  const canReadAccount = useAccountPermission("content.read");
  const local =
    access.community ||
    (!!resourceId?.startsWith("official/") && !canReadAccount);
  const latest = useRef({ title, revision });
  latest.current = { title, revision };
  const owner = useRef({ user, resourceId, local });
  owner.current = { user, resourceId, local };
  const suspend = useRef<(() => void) | null>(null);
  // During shutdown only document writes are admitted. Leave issued requests
  // to the shared request tracker and retire optional work before acknowledging.
  useEditorSave(
    async () => suspend.current?.(),
    !local && !!user && !!resourceId && contentReady,
  );
  useEffect(() => {
    if (!contentReady || !resourceId || !user || !root.current) return;
    const key = local ? `fpl-reading:${user}:${resourceId}` : null;
    const element = root.current;
    // A new provider remounts the reader; cleanup still sees the old props.
    // Only the session that scheduled a remote write may send it.
    const session = () => getEditorSessionId(APPLICATION_ID);
    let scheduledBy = session();
    let scroller: HTMLElement | null = element;
    while (
      scroller &&
      scroller !== document.documentElement &&
      !/(auto|scroll)/.test(getComputedStyle(scroller).overflowY)
    )
      scroller = scroller.parentElement;
    const target = scroller ?? document.documentElement;
    const eventTarget = target === document.documentElement ? window : target;
    let active = true,
      restoring = true,
      timer: number | undefined;
    const paragraphs = () =>
      Array.from(element.querySelectorAll<HTMLElement>("p,h1,h2,h3,h4,li"));
    const current = () =>
      active &&
      owner.current.user === user &&
      owner.current.resourceId === resourceId &&
      owner.current.local === local &&
      (local || !element.closest("[inert]"));
    const save = () => {
      timer = undefined;
      if (!current() || restoring || (!local && session() !== scheduledBy))
        return;
      const top =
        target === document.documentElement
          ? 0
          : target.getBoundingClientRect().top;
      const paragraph = paragraphs().find(
        (node) => node.getBoundingClientRect().bottom > top,
      );
      const ratio =
        target.scrollTop /
        Math.max(1, target.scrollHeight - target.clientHeight);
      const position = {
        note_revision: latest.current.revision,
        paragraph: (paragraph?.textContent ?? "").slice(0, 240),
        ratio: Math.max(0, Math.min(1, ratio)),
      };
      if (key) {
        try {
          localStorage.setItem(key, JSON.stringify({ position }));
        } catch {
          /* Scroll restoration is optional when storage is unavailable. */
        }
      } else
        void recordReading(resourceId, latest.current.title, position).catch(
          reportFailure,
        );
    };
    const scroll = () => {
      if (restoring || !current()) return;
      clearTimeout(timer);
      scheduledBy = session();
      timer = window.setTimeout(save, 1000);
    };
    eventTarget.addEventListener("scroll", scroll, { passive: true });
    const restore = window.setTimeout(async () => {
      try {
        if (!current()) return;
        const reading = key
          ? (JSON.parse(localStorage.getItem(key) ?? "null") as Awaited<
              ReturnType<typeof getReading>
            >)
          : await getReading(resourceId);
        if (!restoring || !current() || (!local && session() !== scheduledBy))
          return;
        if (
          reading &&
          !location.hash &&
          !new URLSearchParams(location.search).has("find")
        ) {
          const position = reading.position;
          // The ratio preserves the offset inside long blocks on the same revision.
          const sameRevision =
            position?.note_revision != null &&
            position.note_revision === latest.current.revision;
          const anchor = sameRevision
            ? undefined
            : paragraphs().find(
                (node) =>
                  !!position?.paragraph &&
                  node.textContent?.slice(0, 240) === position.paragraph,
              );
          if (anchor)
            target.scrollTop +=
              anchor.getBoundingClientRect().top -
              (target === document.documentElement
                ? 0
                : target.getBoundingClientRect().top);
          else
            target.scrollTop =
              (position?.ratio ?? 0) *
              Math.max(0, target.scrollHeight - target.clientHeight);
        }
        restoring = false;
        save();
      } catch (error) {
        if (!key) reportFailure(error);
      } finally {
        restoring = false;
      }
    }, 120);
    suspend.current = () => {
      clearTimeout(restore);
      clearTimeout(timer);
      timer = undefined;
      restoring = false;
    };
    return () => {
      clearTimeout(timer);
      if (local || timer !== undefined) save();
      active = false;
      suspend.current = null;
      clearTimeout(restore);
      eventTarget.removeEventListener("scroll", scroll);
    };
  }, [resourceId, user, contentReady, local]);
  return root;
}
