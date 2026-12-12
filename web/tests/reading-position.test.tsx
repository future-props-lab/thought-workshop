// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  EditorSessionProvider,
  editorSessionScope,
  useEditorSave,
  withEditorRequest,
  type EditorSessionInput,
} from "@fpl/core-ui/lifecycle";
import { AccountAccessProvider } from "../src/platform/auth/AccountAccess";
import { APPLICATION_ID } from "../src/platform/api/studioAuth";
import { ApiError } from "../src/platform/api/errors";
import { useReadingPosition } from "../src/features/thought-workshop/knowledge-tools/ReadingPosition";

const io = vi.hoisted(() => ({
  getReading: vi.fn(),
  recordReading: vi.fn(),
  community: false,
}));
vi.mock("../src/features/thought-workshop/knowledge-tools/api", () => io);
vi.mock("../src/features/thought-workshop/DocumentAccess", () => ({
  useDocumentAccess: () => ({ community: io.community }),
}));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const saveBody = vi.fn(async () => {});
let phase: "idle" | "saving";
const poll = vi.fn(async (_input: EditorSessionInput) => ({
  phase,
  operation: phase === "saving" ? "stop-1" : "",
}));
const port = {
  inspect: async () => ({ supported: true, serviceScope: "fixture" }),
  poll,
};
let host: HTMLDivElement, root: Root;

function Editor({ id }: { id: string }) {
  const ref = useReadingPosition(id, "title", 3);
  useEditorSave(saveBody);
  return (
    <article ref={ref} style={{ overflowY: "auto" }}>
      <p>fixture paragraph</p>
    </article>
  );
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.clearAllMocks();
  io.community = false;
  io.getReading.mockResolvedValue(null);
  io.recordReading.mockResolvedValue({});
  phase = "idle";
  host = document.createElement("div");
  host.id = "root";
  // jsdom doesn't reflect HTMLElement.inert to the attribute yet.
  Object.defineProperty(host, "inert", {
    get: () => host.hasAttribute("inert"),
    set: (value: boolean) => host.toggleAttribute("inert", value),
  });
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  localStorage.clear();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

async function mount(id = "note", owner = "reader") {
  await act(async () => {
    root.render(
      <AccountAccessProvider userId={owner} permissions={["content.read"]}>
        <EditorSessionProvider
          application={APPLICATION_ID}
          scope={editorSessionScope(APPLICATION_ID, owner)}
          port={port}
        >
          {id && <Editor id={id} />}
        </EditorSessionProvider>
      </AccountAccessProvider>,
    );
  });
}
const advance = async (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
function scroll() {
  host.querySelector("article")!.dispatchEvent(new Event("scroll"));
}
async function stop() {
  phase = "saving";
  await advance(520);
  await advance(20);
  expect(saveBody).toHaveBeenCalledTimes(1);
  expect(
    poll.mock.calls.some(
      ([request]) => request.saved && request.operation === "stop-1",
    ),
  ).toBe(true);
}

it("retires a delayed scroll before the save acknowledgement, then resumes on new input", async () => {
  await mount();
  await advance(150);
  expect(io.recordReading).toHaveBeenCalledTimes(1);
  scroll();
  await stop();
  expect(host.inert).toBe(true);
  scroll();
  await advance(1100);
  expect(io.recordReading).toHaveBeenCalledTimes(1);
  phase = "idle";
  await advance(400);
  expect(host.inert).toBe(false);
  scroll();
  await advance(1001);
  expect(io.recordReading).toHaveBeenCalledTimes(2);
  await act(async () => root.render(null));
  expect(io.recordReading).toHaveBeenCalledTimes(2);
});

it("a pending restore cannot start a write or move the viewport after saving", async () => {
  let finish!: () => void;
  io.getReading.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = () => resolve({ position: { ratio: 1, note_revision: 3 } });
      }),
  );
  await mount();
  await advance(150);
  const article = host.querySelector("article")!;
  Object.defineProperty(article, "scrollHeight", { value: 200 });
  await stop();
  await act(async () => finish());
  await act(async () => root.render(null));
  expect(article.scrollTop).toBe(0);
  expect(io.recordReading).not.toHaveBeenCalled();
});

it("reports an optional 409 without replaying it or blocking the body save", async () => {
  const warning = vi.spyOn(console, "warn").mockImplementation(() => {});
  io.recordReading.mockRejectedValueOnce(new ApiError("private", {}, 409));
  await mount();
  await advance(160);
  await stop();
  expect(warning).toHaveBeenCalledWith(
    expect.stringContaining("阅读位置"),
    409,
  );
  await act(async () => root.render(null));
  expect(io.recordReading).toHaveBeenCalledTimes(1);
});

it("keeps community position local and flushes an ordinary pending scroll on exit", async () => {
  io.community = true;
  await mount();
  await advance(150);
  const article = host.querySelector("article")!;
  Object.defineProperty(article, "scrollHeight", { value: 200 });
  article.scrollTop = 100;
  scroll();
  await act(async () => root.render(null));
  expect(
    JSON.parse(localStorage.getItem("fpl-reading:reader:note")!).position.ratio,
  ).toBe(0.5);
  expect(io.getReading).not.toHaveBeenCalled();
  expect(io.recordReading).not.toHaveBeenCalled();
});

it("retains normal exit persistence without sending the delayed write twice", async () => {
  await mount();
  await advance(140);
  const article = host.querySelector("article")!;
  Object.defineProperty(article, "scrollHeight", { value: 200 });
  article.scrollTop = 50;
  scroll();
  await mount("");
  await advance(1200);
  expect(io.recordReading).toHaveBeenCalledTimes(2);
  expect(io.recordReading).toHaveBeenLastCalledWith(
    "note",
    "title",
    expect.objectContaining({ ratio: 0.25 }),
  );
});

it("drops a previous reader's pending position on an account change", async () => {
  await mount();
  await advance(150);
  scroll();
  io.recordReading.mockClear();
  await mount("other-note", "another");
  await advance(1200);
  expect(io.recordReading).toHaveBeenCalledExactlyOnceWith(
    "other-note",
    "title",
    expect.anything(),
  );
});

it("never overwrites a stored position with a default after the read failed", async () => {
  const warning = vi.spyOn(console, "warn").mockImplementation(() => {});
  io.getReading.mockRejectedValueOnce(new ApiError("not shown", {}, 503));
  await mount();
  await advance(150);
  expect(warning).toHaveBeenCalledWith(
    expect.stringContaining("阅读位置"),
    503,
  );
  expect(io.recordReading).not.toHaveBeenCalled();
  scroll();
  await advance(1000);
  expect(io.recordReading).toHaveBeenCalledTimes(1);
});

it("waits for the issued request without holding up the document save", async () => {
  let finish!: () => void;
  const request = new Request(
    "https://fixture.invalid/v1/thought-workshop/preferences/reading",
    { method: "POST" },
  );
  const send = vi.fn(
    () =>
      new Promise<Response>((resolve) => {
        finish = () => resolve(new Response(null, { status: 204 }));
      }),
  );
  io.recordReading.mockImplementationOnce(() =>
    withEditorRequest(APPLICATION_ID, request, send),
  );
  await mount();
  await advance(150);
  expect(send).toHaveBeenCalledTimes(1);
  expect(request.headers.has("X-FPL-Editor-Session")).toBe(true);
  phase = "saving";
  await advance(520);
  expect(saveBody).toHaveBeenCalledTimes(1);
  expect(poll.mock.calls.some(([input]) => input.saved)).toBe(false);
  await act(async () => finish());
  await advance(120);
  await advance(20);
  expect(
    poll.mock.calls.some(
      ([input]) => input.saved && input.operation === "stop-1",
    ),
  ).toBe(true);
  expect(send).toHaveBeenCalledTimes(1);
});
