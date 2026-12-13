// @vitest-environment jsdom
import { act, type ComponentProps } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import type { Editor } from "@tiptap/react";
import type { FileBrowserItem } from "@fpl/core-ui/files";
import type { ProductFilePicker } from "@shared/ui/LibraryAttachmentPicker";
import { RichEditor } from "@features/thought-workshop/RichEditor";

const pick = vi.hoisted(() => vi.fn((_props: ComponentProps<typeof ProductFilePicker>) => null));
const upload = vi.hoisted(() => vi.fn());
vi.mock("@shared/ui/LibraryAttachmentPicker", () => ({
  ProductFilePicker: pick,
}));
vi.mock("@features/thought-workshop/api", async (original) => ({
  ...(await original<typeof import("@features/thought-workshop/api")>()),
  uploadImage: upload,
}));

const host = document.createElement("div");
const toolbar = document.createElement("div");
let root: ReturnType<typeof createRoot>;
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  toolbar.remove();
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

async function mount(outlineTitle?: string, readOnly = false) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  document.body.append(host, toolbar);
  root = createRoot(host);
  let editor!: Editor;
  await act(async () => {
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <RichEditor
          libraryId="library"
          outlineTitle={outlineTitle}
          documentChrome={{
            toolsTarget: toolbar,
            expanded: false,
            setExpanded: vi.fn(),
          }}
          readOnly={readOnly}
          document={{ type: "doc", content: [{ type: "paragraph" }] }}
          onChange={() => {}}
          onReady={(value) => {
            editor = value;
          }}
        />
      </QueryClientProvider>,
    );
  });
  return editor;
}

for (const title of ["笔记", undefined]) {
  it(
    "keeps search available without write tools in " + (title ? "reader" : "history"),
    async () => {
      await mount(title, true);
      expect(pick).not.toHaveBeenCalled();
      expect(document.querySelector('[aria-label="正文工具"]')).toBeNull();
      const search = (title ? toolbar : host).querySelector<HTMLButtonElement>(
        'button[aria-label="文内查找"]',
      )!;
      await act(async () => search.click());
      expect(host.querySelector('[aria-label="查找文本"]')).toBeTruthy();
    },
  );

  it(
    "inserts owned attachments and ignores a late library read in " +
      (title ? "notes" : "templates"),
    async () => {
      const editor = await mount(title);
      expect((title ? toolbar : host).querySelector('[aria-label="正文工具"]')).toBeTruthy();
      const props = pick.mock.lastCall![0];
      expect(props.projectId).toBe("library");
      const item: FileBrowserItem = {
        key: "file",
        type: "file",
        id: "asset",
        name: "本地.txt",
        size: 4,
        mimeType: "text/plain",
        source: "application",
        kind: "document",
      };
      const abort = new AbortController();
      const image = new File(["image"], "文件.png", { type: "image/png" });
      const read = vi.fn(async () => image);
      await act(async () => {
        await props.onSelect!([item], abort.signal, read);
      });
      expect(read).not.toHaveBeenCalled();
      expect(editor.getJSON().content).toContainEqual(
        expect.objectContaining({
          type: "attachment",
          attrs: expect.objectContaining({
            assetId: "asset",
            filename: item.name,
          }),
        }),
      );
      const borrowed = {
        ...item,
        source: "core" as const,
        kind: "image",
        mimeType: image.type,
        name: image.name,
      };
      const pending = Promise.withResolvers<File>();
      const late = props.onSelect!([borrowed], abort.signal, () => pending.promise);
      abort.abort();
      pending.resolve(image);
      await expect(late).rejects.toMatchObject({ name: "AbortError" });
      expect(upload).not.toHaveBeenCalled();
      upload.mockResolvedValue({ asset_id: "new" });
      await act(async () => {
        await props.onSelect!([borrowed], new AbortController().signal, read);
      });
      expect(upload).toHaveBeenCalledOnce();
      expect(editor.getJSON().content).toContainEqual(
        expect.objectContaining({
          type: "image",
          attrs: expect.objectContaining({ assetId: "new" }),
        }),
      );
    },
  );
}
