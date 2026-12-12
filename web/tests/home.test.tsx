// @vitest-environment jsdom
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import Home from "../src/features/thought-workshop/home/ThoughtHome";
import { useAccountId } from "../src/platform/auth/AccountAccess";
import { ApiError } from "@fpl/http-errors";
const mock = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  reload: vi.fn(),
}));
vi.mock("@platform/api/client", () => ({
  api: { POST: mock.create, GET: mock.reload },
  unwrap: (response: unknown) => response,
}));
vi.mock("@fpl/core-ui", () => ({
  WorkshopHomeFrame: (p: any) => (
    <section>
      <h1>{p.title}</h1>
      {p.links}
      <h2>{p.headline}</h2>
      {p.primaryAction}
      {p.secondaryAction}
      {p.mascot}
      {p.children}
    </section>
  ),
}));
vi.mock("../src/features/thought-workshop/knowledgeApi", async (load) => ({
  ...(await load<typeof import("../src/features/thought-workshop/knowledgeApi")>()),
  listKnowledge: mock.list,
}));
vi.mock("../src/features/thought-workshop/KnowledgeCover", () => ({
  KnowledgeCover: ({ fallback }: any) => fallback,
}));
vi.mock("../src/shared/ui/project-library/cards", () => ({
  ProjectCoverPreview: () => <span data-owner={useAccountId()} />,
}));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root, host: HTMLDivElement, client: QueryClient;
beforeEach(() => {
  vi.resetAllMocks();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
});
afterEach(() => {
  act(() => root.unmount());
  vi.unstubAllGlobals();
  client.clear();
  host.remove();
});
const buttons = () => [
  ...document.querySelectorAll<HTMLButtonElement>("button"),
];
const flush = async () => {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 35));
  });
};
async function mount(write = true, id = "fixture-owner") {
  await act(async () => {
    root.render(
      <QueryClientProvider client={client}>
        <Home
          account={{
            id,
            permissions: write ? ["content.write"] : [],
          }}
          mascot={<span data-original-mascot="yes" />}
          navigateCore={vi.fn()}
        />
      </QueryClientProvider>,
    );
  });
  await flush();
}
function row(id: string, date: string) {
  return {
    id,
    title: id,
    updated_at: date,
    document_count: 4,
    slide_count: 5,
    width: 1280,
    height: 720,
    first_slide: {},
    duration_ms: 60000,
    segment_count: 3,
    preview: { kind: "empty", version: "1" },
  };
}
it("shows only the newest three real records and retains the original mascot", async () => {
  const rows = [
    row("old", "2026-01-01"),
    row("middle", "2026-03-03"),
    row("new", "2026-04-04"),
    row("third", "2026-02-02"),
  ];
  mock.list.mockResolvedValue(rows);
  await mount();
  expect([...host.querySelectorAll("h3")].map((e) => e.textContent)).toEqual([
    "new",
    "middle",
    "third",
  ]);
  expect(host.querySelectorAll('[data-original-mascot="yes"]')).toHaveLength(1);
  expect(host.querySelector("[data-owner=fixture-owner]")).not.toBeNull();
});
it("has an honest empty state and hides write actions for readonly accounts", async () => {
  mock.list.mockResolvedValue([]);
  await mount(false);
  expect(host.textContent).toContain("这里将展示");
  expect(host.textContent).not.toContain("新建知识库");
});
it("offers retry without treating a failed read as an empty library", async () => {
  mock.list.mockRejectedValue(new Error("fixture unavailable"));
  await mount();
  expect(host.textContent).toContain("暂时无法读取");
  expect(host.textContent).not.toContain("这里将展示");
  mock.list.mockResolvedValue([row("recovered", "2026-11-27")]);
  await act(async () => {
    buttons()
      .find((e) => e.textContent === "重新加载")!
      .click();
  });
  await flush();
  expect(host.textContent).toContain("recovered");
});
const action = (label: string) =>
  buttons().find((button) => button.textContent?.includes(label));
async function submitTwice() {
  await act(async () => {
    action("新建知识库")!.click();
  });
  await act(async () => {
    const form = document.querySelector("form")!;
    for (let i = 0; i < 2; i++) {
      form.dispatchEvent(
        new Event("submit", { bubbles: true, cancelable: true }),
      );
    }
  });
}

it("prevents duplicate creation and retains failure feedback", async () => {
  mock.list.mockResolvedValue([]);
  let fail!: (e: Error) => void;
  mock.create.mockImplementation(
    () =>
      new Promise((_ok, reject) => {
        fail = reject;
      }),
  );
  await mount();
  await submitTwice();
  await flush();
  expect(mock.create).toHaveBeenCalledTimes(1);
  expect(buttons().some((e) => e.disabled)).toBe(true);
  await act(async () => {
    fail(new ApiError("fixture create failure", {}, 422));
  });
  await flush();
  expect(document.body.textContent).toContain("fixture create failure");
  expect(document.querySelector("input")?.value).toContain("未命名");
});

it("creates once while the list is loading and opens the returned project", async () => {
  const assign = watchNavigation();
  mock.list.mockImplementation(() => new Promise(() => {}));
  mock.create.mockResolvedValue({ id: "p/1" });
  await mount();
  const signal = mock.list.mock.calls[0][2];
  expect(signal?.aborted).toBe(false);
  await submitTwice();
  await flush();
  expect(signal.aborted).toBe(true);
  expect(mock.create).toHaveBeenCalledTimes(1);
  expect(mock.create.mock.calls[0][1].body).toEqual({
    title: "未命名知识库",
    description: "",
  });
  expect(assign).toHaveBeenCalledExactlyOnceWith(
    "/apps/thought-workshop/knowledge-bases/p%2F1",
  );
});

it("does not invalidate the library after the page was unmounted", async () => {
  mock.list.mockResolvedValue([]);
  const invalidate = vi.spyOn(client, "invalidateQueries");
  let finish!: () => void;
  mock.create.mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = () => resolve({ id: "expired" });
      }),
  );
  await mount();
  await submitTwice();
  await act(async () => root.render(null));
  await act(async () => finish());
  expect(invalidate).not.toHaveBeenCalled();
});

function watchNavigation() {
  const assign = vi.fn();
  vi.stubGlobal(
    "window",
    new Proxy(window, {
      get: (target, key) =>
        key === "location" ? { assign } : Reflect.get(target, key),
    }),
  );
  return assign;
}

it.each(["account", "permission"])(
  "ignores late success after %s changes and returns",
  async (reason) => {
    const assign = watchNavigation();
    mock.list
      .mockResolvedValueOnce([row("private-a", "2026-02-02")])
      .mockImplementation(() => new Promise(() => {}));
    const invalidate = vi.spyOn(client, "invalidateQueries");
    let finish!: () => void;
    mock.create.mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = () => resolve({ id: "expired" });
        }),
    );
    await mount();
    await submitTwice();
    expect(host.textContent).toContain("private-a");
    if (reason === "account") {
      await mount(true, "other");
      expect(host.textContent).not.toContain("private-a");
    } else {
      await mount(false);
    }
    await mount();
    await act(async () => finish());
    expect(invalidate).not.toHaveBeenCalled();
    expect(assign).not.toHaveBeenCalled();
  },
);

it("retries the original request only on demand and reopens the verified project", async () => {
  const assign = watchNavigation();
  mock.list.mockResolvedValue([]);
  mock.create
    .mockRejectedValueOnce(new Error("response lost"))
    .mockResolvedValueOnce({ id: "p/1", revision: 0 });
  let reply!: () => void;
  mock.reload.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        reply = () => resolve({ id: "p/1", revision: 3 });
      }),
  );
  await mount();
  await submitTwice();
  await flush();
  expect(mock.create).toHaveBeenCalledTimes(1);
  const [url, request] = mock.create.mock.calls[0];
  expect(url).toBe("/v1/thought-workshop/knowledge-bases");
  expect(request.headers["X-FPL-Operation-ID"]).toBeTruthy();
  const original = JSON.stringify(request);
  expect(action("新建知识库")?.disabled).toBe(true);
  expect(document.querySelector("form")).toBeNull();
  await act(async () => {
    const retry = action("重试上次创建")!;
    retry.click();
    retry.click();
  });
  await flush();
  expect(mock.create).toHaveBeenCalledTimes(2);
  expect(JSON.stringify(mock.create.mock.calls[1][1])).toBe(original);
  expect(mock.reload).toHaveBeenCalledExactlyOnceWith(
    "/v1/thought-workshop/knowledge-bases/{project_id}",
    expect.objectContaining({ params: { path: { project_id: "p/1" } } }),
  );
  expect(assign).not.toHaveBeenCalled();
  await act(async () => reply());
  await flush();
  expect(assign).toHaveBeenCalledExactlyOnceWith("/apps/thought-workshop/knowledge-bases/p%2F1");
});

it("abandons a 503 receipt without writing and starts a distinct next request", async () => {
  mock.list.mockResolvedValue([]);
  mock.create.mockRejectedValue(new ApiError("unconfirmed", {}, 503));
  await mount();
  await submitTwice();
  await flush();
  const first = mock.create.mock.calls[0][1];
  await act(async () => action("放弃重试")!.click());
  expect(mock.create).toHaveBeenCalledTimes(1);
  expect(action("重试上次创建")).toBeUndefined();
  expect(action("新建知识库")?.disabled).toBe(false);
  await submitTwice();
  await flush();
  expect(mock.create).toHaveBeenCalledTimes(2);
  const next = mock.create.mock.calls[1][1];
  expect(next.headers["X-FPL-Operation-ID"]).toBeTruthy();
  expect(next.headers["X-FPL-Operation-ID"]).not.toBe(first.headers["X-FPL-Operation-ID"]);
});

it("does not restore the previous retry when permission returns", async () => {
  mock.list.mockResolvedValue([]);
  mock.create.mockRejectedValue(new Error("response lost"));
  await mount();
  await submitTwice();
  await flush();
  expect(action("重试上次创建")).toBeDefined();
  await mount(false);
  expect(action("重试上次创建")).toBeUndefined();
  await mount();
  expect(action("重试上次创建")).toBeUndefined();
  expect(mock.create).toHaveBeenCalledTimes(1);
});

it.each(["create","reload"])("does not open a removed knowledge base after a %s response", async (phase) => {
  const assign = watchNavigation();
  mock.list.mockResolvedValue([]);
  mock.create.mockRejectedValueOnce(new Error("response lost"));
  if (phase === "create") {
    mock.create.mockRejectedValueOnce(
      new ApiError("removed", {code: "knowledge_base_trashed"}, 404),
    );
  } else {
    mock.create.mockResolvedValueOnce({ id: "deleted" });
    mock.reload.mockRejectedValueOnce(new ApiError("not found", {}, 404));
  }
  await mount();
  await submitTwice();
  await act(async () => action("重试上次创建")!.click());
  await flush();
  expect(assign).not.toHaveBeenCalled();
  expect(host.textContent).toContain("请刷新列表核对");
  expect(action("重试上次创建")).toBeUndefined();
  expect(mock.create).toHaveBeenCalledTimes(2);
  expect(mock.reload).toHaveBeenCalledTimes(phase === "create" ? 0 : 1);
});
