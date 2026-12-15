// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError } from "@platform/api/errors";
import { AccountAccessProvider } from "@platform/auth/AccountAccess";
import { ThoughtWorkshopPage } from "@features/thought-workshop/ThoughtWorkshopPage";

const api = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn() }));
vi.mock("@platform/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@platform/api/client")>()),
  api,
  fetchApiBlob: vi.fn(),
  requestApi: vi.fn(),
  unwrap: (value: unknown) => value,
}));
vi.mock("@features/thought-workshop/KnowledgeSidebar", () => ({
  KnowledgeSidebar: () => null,
}));
vi.mock("@features/thought-workshop/NoteEditorPane", () => ({
  NoteEditorPane: () => null,
}));
vi.mock("@features/thought-workshop/knowledge-tools/DocumentRelations", () => ({
  DocumentRelations: () => null,
}));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const list = "/v1/integrations/external-connections";
const sync = "/v1/thought-workshop/notes/{note_id}/external-sync";
const note = { id: "note", kind: "note", title: "Fixture", revision: 1 };
let root: Root, host: HTMLDivElement, client: QueryClient;
beforeEach(() => {
  vi.resetAllMocks();
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});
afterEach(() => {
  act(() => root.unmount());
  client.clear();
  host.remove();
});

async function render({
  manage = true,
  configError = 0,
  needsReview = false,
  listError = 0,
  items = [] as object[],
} = {}) {
  api.GET.mockImplementation(async (path: string) => {
    if (path === "/v1/thought-workshop/notes/{note_id}") return note;
    if (path === "/v1/thought-workshop/knowledge-bases") return [];
    if (path === sync) {
      if (configError) throw new ApiError("配置不可用", {}, configError);
      if (needsReview)
        return {
          binding: {
            connection_id: "c",
            title: "Remote",
            url: "https://example.invalid/docx/fixture",
          },
          tasks: [{ id: "task", status: "needs_review", message: "请核对" }],
        };
      return { tasks: [], binding: null };
    }
    if (path === list) {
      if (listError) throw new ApiError("列表不可用", {}, listError);
      return { items };
    }
    throw new Error(path);
  });
  await act(async () =>
    root.render(
      <QueryClientProvider client={client}>
        <AccountAccessProvider
          userId="test"
          permissions={
            manage
              ? ["content.write", "configuration.manage"]
              : ["content.write"]
          }
        >
          <ThoughtWorkshopPage
            page="thought-workshop-editor"
            noteId="note"
            utilityBar={<span />}
            onNavigate={vi.fn()}
            onBack={vi.fn()}
            onOpenOfficial={vi.fn()}
            registerNavigationGuard={vi.fn()}
          />
        </AccountAccessProvider>
      </QueryClientProvider>,
    ),
  );
  await waitFor(() => host.textContent?.includes(note.title));
  const open = Array.from(host.querySelectorAll("button")).find(
    (b) => b.textContent === "同步到…",
  );
  if (!manage) {
    expect(open).toBeUndefined();
    return;
  }
  expect(open).toBeDefined();
  await act(async () => open!.click());
  await waitFor(() =>
    document.querySelector(".article-sync-error, .article-sync-panel form"),
  );
}
async function waitFor(ready: () => unknown) {
  const deadline = Date.now() + 1500;
  while (!ready() && Date.now() < deadline) {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 5));
    });
  }
  expect(ready()).toBeTruthy();
}
it("does not offer sync or read connection settings without configuration.manage", async () => {
  await render({ manage: false });
  expect(api.GET.mock.calls.map(([path]) => path)).not.toContain(sync);
  expect(api.GET.mock.calls.map(([path]) => path)).not.toContain(list);
});
it.each([403, 503])(
  "stops before reading connections on sync status %i",
  async (configError) => {
    await render({ configError });
    expect(document.querySelector(".article-sync-error")?.textContent).toBe(
      "配置不可用",
    );
    expect(document.querySelector(".article-sync-panel form")).toBeNull();
    expect(api.GET.mock.calls.map(([path]) => path)).not.toContain(list);
  },
);
it.each([403, 500])(
  "does not suggest configuration when the list failed with %i",
  async (listError) => {
    await render({ listError });
    expect(document.querySelector(".article-sync-error")?.textContent).toBe(
      "列表不可用",
    );
    expect(document.querySelector(".article-sync-panel a")).toBeNull();
  },
);
it("links an empty catalog to the embedded Core tab through document navigation", async () => {
  await render();
  const link = document.querySelector<HTMLAnchorElement>(
    ".article-sync-panel a",
  )!;
  expect(link.getAttribute("href")).toBe(
    "/core/integrations?kind=external-connections",
  );
  const guard = vi.fn((event: Event) => event.preventDefault());
  window.addEventListener("future-props:before-navigation", guard, {
    once: true,
  });
  link.click();
  expect(guard.mock.calls[0][0]).toMatchObject({ documentNavigation: true });
});
it("keeps the catalog cache shape and forwards only the target check", async () => {
  const items = [
    { id: "c", enabled: true, name: "Connected" },
    { id: "other", enabled: false, name: "Disabled" },
  ];
  await render({ items });
  expect(client.getQueryData(["integrations", "external-connections"])).toEqual(
    { items },
  );
  expect(document.querySelector(".article-sync-panel a")).toBeNull();
  const url = "https://example.invalid/docx/fixture";
  const target = { can_write: true, url, text: "body", title: "Fixture" };
  api.POST.mockResolvedValue(target);
  const selector = document.querySelector<HTMLButtonElement>(
    '[aria-label="使用连接"]',
  )!;
  act(() => selector.click());
  const options = Array.from(
    document.querySelectorAll<HTMLButtonElement>('[role="option"]'),
  );
  expect(options.map((item) => item.textContent)).toEqual([
    "选择飞书连接",
    "Connected",
  ]);
  act(() => options[1].click());
  const field = document.querySelector<HTMLInputElement>(
    ".article-sync-panel input[type=url]",
  )!;
  act(() => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(field, url);
    field.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const check = Array.from(
    document.querySelectorAll<HTMLButtonElement>(".article-sync-panel button"),
  ).find((b) => b.textContent === "检查目标");
  await act(async () => check!.click());
  await waitFor(
    () => document.querySelector(".article-sync-text")?.textContent === "body",
  );
  expect(
    document.querySelector<HTMLButtonElement>(
      ".article-sync-panel button[type=submit]",
    )?.disabled,
  ).toBe(false);
  expect(api.POST).toHaveBeenCalledExactlyOnceWith(
    list + "/{connection_id}/target-check",
    {
      params: { path: { connection_id: "c" } },
      body: { url },
    },
  );
});

it("preserves unresolved receipts when the connection catalog is unavailable", async () => {
  await render({ listError: 500, needsReview: true });
  expect(document.querySelector(".article-sync-error")?.textContent).toBe(
    "列表不可用",
  );
  expect(
    document.querySelector(".article-sync-recovery-actions")?.textContent,
  ).toContain("核对远端并尝试继续");
  for (const name of [".article-sync-prepare", ".article-sync-unbind"]) {
    expect(document.querySelector<HTMLButtonElement>(name)?.disabled).toBe(
      true,
    );
  }
  expect(api.POST).not.toHaveBeenCalled();
});
