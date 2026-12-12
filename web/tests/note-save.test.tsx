// @vitest-environment jsdom
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  closeEditorSession,
  editorSessionScope,
  EditorSessionProvider,
} from "@fpl/core-ui/lifecycle";
import { AccountAccessProvider } from "../src/platform/auth/AccountAccess";
import { ApiError } from "../src/platform/api/client";
import {
  NoteEditorPane,
  type NavigationGuard,
} from "../src/features/thought-workshop/NoteEditorPane";
import {
  DocumentAccessProvider,
  useDocumentAccess,
} from "../src/features/thought-workshop/DocumentAccess";
import {
  noteInput,
  type Note,
  type NoteInput,
} from "../src/features/thought-workshop/api";
import type { NoteEditorChrome } from "../src/features/thought-workshop/noteEditorChrome";

const io = vi.hoisted(() => ({
  list: vi.fn(),
  write: vi.fn(),
  remove: vi.fn(),
  markdown: vi.fn(),
  warnings: vi.fn(),
}));
vi.mock(
  "../src/features/thought-workshop/drafts/storage",
  async (original) => ({
    ...(await original<
      typeof import("../src/features/thought-workshop/drafts/storage")
    >()),
    listLocalDrafts: io.list,
    putLocalDraft: io.write,
    removeLocalDraft: io.remove,
  }),
);
vi.mock("../src/features/thought-workshop/portability", () => ({
  exportMarkdown: io.markdown,
}));
vi.mock("../src/features/thought-workshop/markdown", () => ({
  markdownWarnings: io.warnings,
}));
vi.mock("../src/features/thought-workshop/NoteTags", () => ({
  NoteTags: () => null,
}));
vi.mock("../src/shared/ui/LoadingState", () => ({ LoadingState: () => null }));
vi.mock("../src/features/thought-workshop/RichEditor", () => ({
  RichEditor: ({ beforeContent }: { beforeContent: ReactNode }) =>
    beforeContent,
}));

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const note: Note = {
  id: "n",
  title: "初始标题",
  knowledge_base_id: "library",
  revision: 1,
  created_at: "",
  updated_at: "",
  deleted_at: null,
  parent_id: null,
  position: 1,
  document: { type: "doc" },
  schema_version: 3,
  excerpt: "",
  tags: [],
  pinned: false,
  favorite: false,
  is_home: false,
};
const save = vi.fn(
  async (_id: string, body: NoteInput, revision: number): Promise<Note> => ({
    ...note,
    ...body,
    revision: revision + 1,
  }),
);
const scope = editorSessionScope("thought", "owner");
const port = {
  inspect: async () => ({ supported: true, serviceScope: "thought" }),
  poll: async () => ({ phase: "idle" as const, operation: "" }),
};
let root: Root, host: HTMLDivElement, chrome: NoteEditorChrome;
let guard: NonNullable<Parameters<NavigationGuard>[0]>;
function Editor({ community }: { community: boolean }) {
  const access = useDocumentAccess();
  return (
    <DocumentAccessProvider value={{ ...access, save, community }}>
      <NoteEditorPane
        note={note}
        onSaved={() => {}}
        onOpen={() => {}}
        registerNavigationGuard={(value) => {
          if (value) guard = value;
        }}
        onChromeChange={(value) => {
          if (value) chrome = value;
        }}
      />
    </DocumentAccessProvider>
  );
}
beforeEach(() => {
  vi.clearAllMocks();
  io.list.mockResolvedValue([]);
  io.warnings.mockReturnValue([]);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});
async function mount(community = false) {
  await act(async () => {
    root.render(
      <AccountAccessProvider userId="owner" permissions={[]}>
        <EditorSessionProvider application="thought" scope={scope} port={port}>
          <Editor community={community} />
        </EditorSessionProvider>
      </AccountAccessProvider>,
    );
  });
}
const title = () =>
  host.querySelector<HTMLInputElement>('[aria-label="笔记标题"]')!;
function edit(value: string) {
  Object.getOwnPropertyDescriptor(
    HTMLInputElement.prototype,
    "value",
  )!.set!.call(title(), value);
  title().dispatchEvent(new Event("input", { bubbles: true }));
}
function shortcut() {
  const event = new KeyboardEvent("keydown", {
    key: "s",
    ctrlKey: true,
    cancelable: true,
  });
  window.dispatchEvent(event);
  expect(event.defaultPrevented).toBe(true);
}
function click(text: string) {
  const button = [...document.querySelectorAll("button")].find(
    (el) => el.textContent === text,
  );
  expect(button).toBeDefined();
  button!.click();
}

it("drains edits made while a shortcut save is pending without waiting for autosave", async () => {
  await mount();
  const first = Promise.withResolvers<Note>();
  save.mockReturnValueOnce(first.promise);
  await act(async () => {
    edit("第一版");
    shortcut();
  });
  expect(save).toHaveBeenCalledTimes(1);
  await act(async () => {
    edit("第二版");
    first.resolve({ ...note, title: "第一版", revision: 2 });
  });
  expect(save).toHaveBeenCalledTimes(2);
  expect(save).toHaveBeenLastCalledWith(
    "n",
    expect.objectContaining({ title: "第二版" }),
    2,
  );
  expect(chrome.state).toBe("saved");
});

it("rejects a blank title for explicit actions and allows the existing blur fallback", async () => {
  await mount();
  await act(async () => {
    title().focus();
    edit("有效标题");
    edit("  ");
    shortcut();
  });
  expect(host.textContent).toContain("标题为空");
  await act(async () => {
    await expect(chrome.save()).rejects.toThrow("标题为空");
    chrome.exportNote("markdown");
  });
  expect(save).not.toHaveBeenCalled();
  expect(io.markdown).not.toHaveBeenCalled();
  await act(async () => {
    title().blur();
  });
  await act(async () => {
    await chrome.save();
  });
  expect(save).toHaveBeenCalledWith(
    "n",
    expect.objectContaining({ title: "有效标题" }),
    1,
  );
  expect(host.textContent).not.toContain("标题为空");
});

it("blocks closing during recovery but leaves an untouched recoverable draft on disk", async () => {
  const scan = Promise.withResolvers<unknown[]>();
  io.list.mockReturnValueOnce(scan.promise);
  await mount();
  await act(async () => {
    await expect(closeEditorSession(scope)).rejects.toThrow("草稿");
  });
  const pending = chrome.save();
  await act(async () => {
    scan.resolve([
      {
        key: "earlier",
        body: { ...noteInput(note), title: "草稿" },
        updatedAt: 1,
        revision: 1,
      },
    ]);
    await expect(pending).rejects.toThrow("草稿");
  });
  await act(async () => {
    await expect(chrome.save()).rejects.toThrow("草稿");
    await expect(closeEditorSession(scope)).rejects.toThrow("草稿");
  });
  expect(guard(vi.fn())).toBe(false);
  expect(io.remove).not.toHaveBeenCalled();
  expect(save).not.toHaveBeenCalled();
});

it("waits for composition and runs only the first deferred navigation", async () => {
  await mount();
  const proceed = vi.fn(),
    other = vi.fn();
  await act(async () => {
    title().dispatchEvent(
      new CompositionEvent("compositionstart", { bubbles: true }),
    );
    edit("草");
    expect(guard(proceed)).toBe(true);
    expect(guard(other)).toBe(true);
  });
  expect(save).not.toHaveBeenCalled();
  expect(proceed).not.toHaveBeenCalled();
  await act(async () => {
    edit("草稿");
    title().dispatchEvent(
      new CompositionEvent("compositionend", { bubbles: true }),
    );
  });
  expect(save).toHaveBeenCalledWith(
    "n",
    expect.objectContaining({ title: "草稿" }),
    1,
  );
  expect(proceed).toHaveBeenCalledTimes(1);
  expect(other).not.toHaveBeenCalled();
  expect(guard(other)).toBe(false);
});

it("exports only the latest acknowledged revision", async () => {
  await mount();
  const first = Promise.withResolvers<Note>();
  save.mockReturnValueOnce(first.promise);
  await act(async () => {
    edit("旧版");
    chrome.exportNote("markdown");
  });
  expect(io.markdown).not.toHaveBeenCalled();
  await act(async () => {
    edit("新版");
    first.resolve({ ...note, title: "旧版", revision: 2 });
  });
  expect(io.markdown.mock.calls[0][0]).toMatchObject({
    title: "新版",
    revision: 3,
  });
});

it("allows retrying failed navigation once the save succeeds", async () => {
  await mount();
  const proceed = vi.fn();
  save.mockRejectedValueOnce(new Error("写入失败"));
  await act(async () => {
    edit("修改");
    guard(proceed);
  });
  expect(proceed).not.toHaveBeenCalled();
  await act(async () => {
    click("重试保存并离开");
  });
  expect(proceed).toHaveBeenCalledTimes(1);
  expect(save).toHaveBeenCalledTimes(2);
});

it.each([409, 403])(
  "does not overwrite a blocked note after HTTP %i",
  async (status) => {
    await mount(status === 403);
    const proceed = vi.fn();
    save.mockRejectedValueOnce(
      new ApiError("拒绝保存", { current: note }, status),
    );
    await act(async () => {
      edit("本地修改");
      guard(proceed);
    });
    await act(async () => {
      click("重试保存并离开");
    });
    expect(proceed).not.toHaveBeenCalled();
    expect(save).toHaveBeenCalledTimes(1);
    expect(io.remove).not.toHaveBeenCalled();
    expect(io.write).toHaveBeenCalledWith(
      expect.objectContaining({
        body: expect.objectContaining({ title: "本地修改" }),
      }),
    );
    if (status === 403) {
      await act(async () => {
        click("保留本机草稿并离开");
      });
      expect(proceed).toHaveBeenCalledTimes(1);
    } else {
      expect(chrome.state).toBe("conflict");
      expect(document.body.textContent).not.toContain("保留本机草稿并离开");
    }
  },
);

it("rechecks the title after an in-flight save before continuing navigation", async () => {
  await mount();
  const first = Promise.withResolvers<Note>();
  const proceed = vi.fn();
  save.mockReturnValueOnce(first.promise);
  await act(async () => {
    edit("新标题");
    guard(proceed);
  });
  await act(async () => {
    edit(" ");
    first.resolve({ ...note, title: "新标题", revision: 2 });
  });
  expect(proceed).not.toHaveBeenCalled();
  expect(document.body.textContent).toContain("标题为空");
  expect(save).toHaveBeenCalledTimes(1);
});

it("revalidates the current revision when the Markdown warning is confirmed", async () => {
  await mount();
  io.warnings.mockReturnValue(["存在格式差异"]);
  await act(async () => {
    chrome.exportNote("markdown");
  });
  expect(io.markdown).not.toHaveBeenCalled();
  await act(async () => {
    edit("确认时的标题");
    click("继续导出");
  });
  expect(io.markdown).toHaveBeenCalledTimes(1);
  expect(io.markdown.mock.calls[0][0]).toMatchObject({
    title: "确认时的标题",
    revision: 2,
  });
});

it("keeps the one-second automatic save and closes an edited session on the newest revision", async () => {
  await mount();
  vi.useFakeTimers();
  try {
    await act(async () => {
      edit("自动保存");
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(999);
    });
    expect(save).not.toHaveBeenCalled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(save).toHaveBeenCalledTimes(1);
    await act(async () => {
      edit("关闭时保存");
    });
    // Closing waits for a passive React effect. Let act commit the saved
    // revision before awaiting the close receipt.
    let closing!: ReturnType<typeof closeEditorSession>;
    await act(async () => {
      closing = closeEditorSession(scope);
      await vi.advanceTimersByTimeAsync(100);
    });
    await closing;
  } finally {
    vi.useRealTimers();
  }
  expect(save).toHaveBeenCalledTimes(2);
  expect(save).toHaveBeenLastCalledWith(
    "n",
    expect.objectContaining({ title: "关闭时保存" }),
    2,
  );
});

it("forgets a cancelled destination even when a later leave succeeds", async () => {
  await mount();
  const abandoned = vi.fn();
  const active = vi.fn();
  save.mockRejectedValueOnce(new Error("暂时不可用"));
  await act(async () => {
    edit("尚未提交");
    expect(guard(abandoned)).toBe(true);
  });
  await act(async () => {
    click("继续编辑");
  });
  expect(abandoned).not.toHaveBeenCalled();
  await act(async () => {
    expect(guard(active)).toBe(true);
    expect(guard(abandoned)).toBe(true);
  });
  expect(active).toHaveBeenCalledTimes(1);
  expect(abandoned).not.toHaveBeenCalled();
  expect(guard(abandoned)).toBe(false);
});

it("validates the current title after IME finishes, before submitting any change", async () => {
  await mount();
  let pending: Promise<Note>;
  await act(async () => {
    title().dispatchEvent(
      new CompositionEvent("compositionstart", { bubbles: true }),
    );
    edit("仍在输入");
    pending = chrome.save();
  });
  await act(async () => {
    edit(" ");
    title().dispatchEvent(
      new CompositionEvent("compositionend", { bubbles: true }),
    );
    await expect(pending).rejects.toThrow("标题为空");
  });
  expect(save).not.toHaveBeenCalled();
});

it.each(["unavailable", "constructor", "postMessage", "close"])(
  "keeps the note save receipt when broadcast fails at %s",
  async (failure) => {
    const closed = vi.fn();
    class Channel {
      constructor() {
        if (failure === "constructor") throw new Error("blocked");
      }
      postMessage() {
        if (failure === "postMessage") throw new Error("not available");
      }
      close() {
        closed();
        if (failure === "close") throw new Error("close failed");
      }
    }
    vi.stubGlobal("BroadcastChannel", failure === "unavailable" ? undefined : Channel);
    await mount();
    await act(async () => edit("保存成功"));
    await act(async () => { await chrome.save(); });
    expect(chrome.state).toBe("saved");
    expect(save).toHaveBeenCalledTimes(1);
    if (failure === "postMessage" || failure === "close")
      expect(closed).toHaveBeenCalledTimes(1);
  },
);
