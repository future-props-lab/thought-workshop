import {
  THOUGHT_CLIPBOARD_MIME,
  THOUGHT_CLIPBOARD_WEB_MIME,
  THOUGHT_CLIPBOARD_VERSION,
  THOUGHT_CLIPBOARD_MAX_BYTES,
  ThoughtClipboardFormatError,
  uniqueImageIds,
  isPayload,
  parsePayloadText,
  rewriteAssetIds,
  validateImageAssets,
  type ClipboardAsset,
  type ThoughtClipboardPayload,
} from "./clipboardModel";
import {
  htmlWithInlineAssets,
  hasInlineImageData,
  imageSourceScope,
  inThoughtFigure,
  readCanvasHTML,
  htmlAssetKey,
  sanitizeThoughtPastedHTML,
  hasUnrecoverableManagedImage,
} from "./clipboardHtml";
import {
  bytesToBase64,
  base64ToBytes,
  resolveImageMime,
  uploadableImageFile,
  fileFromDataUrl,
} from "./imageClipboardCodec";
import type { DocumentAccess } from "./DocumentAccess";
import {
  canvasAssetIds,
  mapCanvasAssets,
  parseCanvasScene,
} from "./diagrams/model";
import type { Editor, JSONContent } from "@tiptap/react";
import {
  DOMParser as ProseMirrorDOMParser,
  DOMSerializer,
  type Fragment,
} from "@tiptap/pm/model";
import { fetchApiBlob } from "@platform/api/client";
import { uploadImage } from "./api";

type ClipboardSelection = {
  fragment: Fragment;
  html: string;
  text: string;
  imageIds: string[];
};

let sessionPayload: ThoughtClipboardPayload | null = null;

export function peekSessionThoughtClipboard() {
  return sessionPayload;
}

export function clearSessionThoughtClipboard() {
  sessionPayload = null;
}

function rememberSessionPayload(payload: ThoughtClipboardPayload) {
  sessionPayload = payload;
}

function selectionContent(editor: Editor): ClipboardSelection {
  const fragment = editor.state.selection.content().content;
  const wrapper = document.createElement("div");
  wrapper.appendChild(
    DOMSerializer.fromSchema(editor.schema).serializeFragment(fragment),
  );
  const content = (fragment.toJSON() as JSONContent[] | JSONContent) ?? [];
  return {
    fragment,
    html: wrapper.innerHTML,
    text: fragment.textBetween(0, fragment.size, "\n\n"),
    imageIds: uniqueImageIds(Array.isArray(content) ? content : [content]),
  };
}

function assetFilename(node: JSONContent[], assetId: string) {
  let filename = "粘贴图片";
  const visit = (items: JSONContent[]) => {
    for (const item of items) {
      if (
        item.type === "image" &&
        item.attrs?.assetId === assetId &&
        typeof item.attrs.alt === "string" &&
        item.attrs.alt.trim()
      )
        filename = item.attrs.alt.trim();
      if (item.content) visit(item.content);
    }
  };
  visit(node);
  return filename;
}

export type ClipboardAccess = Pick<DocumentAccess, "assetUrl" | "uploadImage">;
const ordinaryClipboard: ClipboardAccess = {
  uploadImage,
  assetUrl: (id) => `/v1/files/${encodeURIComponent(id)}/content`,
};

async function serializeSelection(
  editor: Editor,
  sourceScopeId?: string,
  access: ClipboardAccess = ordinaryClipboard,
): Promise<ThoughtClipboardPayload> {
  const selected = selectionContent(editor);
  const raw = selected.fragment.toJSON() as JSONContent[] | JSONContent;
  const content = Array.isArray(raw) ? raw : raw ? [raw] : [];
  const assets: Record<string, ClipboardAsset> = {};
  let totalBytes = 0;
  for (const assetId of selected.imageIds) {
    const blob = await fetchApiBlob(access.assetUrl(assetId));
    totalBytes += blob.size;
    if (totalBytes > THOUGHT_CLIPBOARD_MAX_BYTES)
      throw new Error(
        "所选图片过大，无法复制。请使用 Markdown 或完整备份导出。",
      );
    const bytes = new Uint8Array(await blob.arrayBuffer());
    const mimeType = resolveImageMime(bytes, blob.type);
    const file = uploadableImageFile(
      bytes,
      assetFilename(content, assetId),
      mimeType,
    );
    assets[assetId] = {
      mimeType: file.type,
      data: bytesToBase64(bytes),
      filename: file.name,
    };
  }
  return {
    version: THOUGHT_CLIPBOARD_VERSION,
    sourceScopeId: sourceScopeId ?? null,
    fragment: { type: "doc", content },
    assets,
  };
}

function clipboardJson(payload: ThoughtClipboardPayload) {
  return JSON.stringify(payload);
}

function isThoughtClipboardType(type: string) {
  return (
    type === THOUGHT_CLIPBOARD_WEB_MIME ||
    type === THOUGHT_CLIPBOARD_MIME ||
    (type.startsWith("web ") && type.slice(4) === THOUGHT_CLIPBOARD_MIME)
  );
}

function payloadBlob(payload: ThoughtClipboardPayload) {
  return new Blob([clipboardJson(payload)], { type: THOUGHT_CLIPBOARD_MIME });
}

async function writeClipboardItem(data: Record<string, Blob | Promise<Blob>>) {
  await navigator.clipboard.write([new ClipboardItem(data)]);
}

export async function writeThoughtClipboard(
  editor: Editor,
  sourceScopeId?: string,
  access: ClipboardAccess = ordinaryClipboard,
) {
  const selected = selectionContent(editor);
  const canWriteRich =
    typeof navigator.clipboard?.write === "function" &&
    typeof globalThis.ClipboardItem === "function";
  if (canWriteRich) {
    const payloadPromise = serializeSelection(
      editor,
      sourceScopeId,
      access,
    ).then((payload) => {
      rememberSessionPayload(payload);
      return payload;
    });
    const hasImages = selected.imageIds.length > 0;
    const payload = hasImages ? undefined : await payloadPromise;
    if (payload) rememberSessionPayload(payload);
    const html = payload
      ? htmlWithInlineAssets(selected.html, payload)
      : selected.html;
    const plain = new Blob([selected.text], { type: "text/plain" });
    const customPayload = payload
      ? payloadBlob(payload)
      : payloadPromise.then(payloadBlob);
    const htmlBlob = payload
      ? new Blob([html], { type: "text/html" })
      : payloadPromise.then(
          (value) =>
            new Blob([htmlWithInlineAssets(selected.html, value)], {
              type: "text/html",
            }),
        );
    try {
      await writeClipboardItem({
        "text/html": htmlBlob,
        "text/plain": plain,
        [THOUGHT_CLIPBOARD_WEB_MIME]: customPayload,
      });
      return;
    } catch {
      const fallbackPayload = await payloadPromise;
      rememberSessionPayload(fallbackPayload);
      try {
        await writeClipboardItem({
          "text/html": new Blob(
            [htmlWithInlineAssets(selected.html, fallbackPayload)],
            { type: "text/html" },
          ),
          "text/plain": plain,
        });
        return;
      } catch {
        // Fall through to plain-text paths below.
      }
    }
  }
  if (selected.imageIds.length) {
    try {
      const payload = await serializeSelection(editor, sourceScopeId, access);
      rememberSessionPayload(payload);
    } catch {
      // Prefer the original browser-support error when serialization also fails.
    }
    throw new Error(
      "当前浏览器不支持带图片复制，请使用 Markdown 或完整备份导出。",
    );
  }
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(selected.text);
    return;
  }
  if (legacyCopy(selected.text)) return;
  throw new Error("当前浏览器不允许访问剪贴板");
}

export async function readThoughtClipboardPayload() {
  if (typeof navigator.clipboard?.read !== "function") return null;
  try {
    const items = await navigator.clipboard.read();
    for (const item of items) {
      for (const type of item.types) {
        if (!isThoughtClipboardType(type)) continue;
        const blob = await item.getType(type);
        return parsePayloadText(await blob.text());
      }
    }
  } catch {
    return null;
  }
  return null;
}

export async function insertThoughtClipboardPayload(
  editor: Editor,
  payload: ThoughtClipboardPayload,
  targetScopeId?: string,
  access: ClipboardAccess = ordinaryClipboard,
) {
  const content = payload.fragment.content;
  validateImageAssets(content, payload.assets);
  try {
    editor.schema.nodeFromJSON(payload.fragment);
  } catch {
    throw new ThoughtClipboardFormatError(
      "剪贴板内容与当前编辑器不兼容，请使用导出导入。",
    );
  }
  const replacements: Record<string, string> = {};
  const shouldMigrate =
    !payload.sourceScopeId || payload.sourceScopeId !== (targetScopeId ?? null);
  if (shouldMigrate) {
    for (const assetId of uniqueImageIds(content)) {
      const asset = payload.assets[assetId];
      const file = uploadableImageFile(
        base64ToBytes(asset.data),
        asset.filename || "粘贴图片",
        asset.mimeType,
      );
      replacements[assetId] = (await access.uploadImage(file)).asset_id;
    }
  }
  const rewritten = rewriteAssetIds(content, replacements);
  if (shouldMigrate) {
    const strip = (node: JSONContent): JSONContent =>
      node.type === "documentCard" && node.attrs?.kind === "note"
        ? { ...node, attrs: { ...node.attrs, noteId: null } }
        : node.type === "documentDirectory"
          ? { ...node, attrs: { ...node.attrs, parentId: null } }
          : node.type === "documentReference" && node.attrs?.kind === "note"
            ? {
                type: "text",
                text: String(
                  node.attrs.customLabel || node.attrs.label || "文档",
                ),
              }
            : {
                ...node,
                ...(node.content ? { content: node.content.map(strip) } : {}),
              };
    rewritten.splice(0, rewritten.length, ...rewritten.map(strip));
  }
  const { from, to } = editor.state.selection;
  editor.commands.insertContentAt({ from, to }, rewritten, {
    updateSelection: true,
  });
  return true;
}

export async function pasteThoughtClipboard(
  editor: Editor,
  clipboardData: DataTransfer | null | undefined,
  targetScopeId?: string,
  access: ClipboardAccess = ordinaryClipboard,
) {
  const raw = clipboardData?.getData(THOUGHT_CLIPBOARD_MIME) || "";
  if (!raw) return false;
  await insertThoughtClipboardPayload(
    editor,
    parsePayloadText(raw),
    targetScopeId,
    access,
  );
  return true;
}

export async function pasteThoughtHTML(
  editor: Editor,
  html: string,
  targetScopeId?: string,
  access: ClipboardAccess = ordinaryClipboard,
) {
  const source = new DOMParser().parseFromString(html, "text/html");
  // Validate every scene and its required bytes before uploads or insertion.
  source.querySelectorAll("pre[data-fpl-canvas]").forEach((canvas) => {
    readCanvasHTML(canvas, targetScopeId);
  });
  if (hasUnrecoverableManagedImage(html, targetScopeId))
    throw new Error("剪贴板中的图片缺少可迁移数据，请重新复制或使用导出导入。");
  const safeHtml = sanitizeThoughtPastedHTML(html, targetScopeId, {
    preserveMigratableImages: true,
  });
  const parsed = new DOMParser().parseFromString(safeHtml, "text/html");
  try {
    ProseMirrorDOMParser.fromSchema(editor.schema).parseSlice(parsed.body);
  } catch {
    throw new Error("剪贴板内容与当前编辑器不兼容，请使用导出导入。");
  }
  const replacements = new Map<string, string>();
  let anonymousIndex = 0;
  for (const image of parsed.querySelectorAll("img")) {
    const assetId = image.getAttribute("data-asset-id");
    const sourceScope = imageSourceScope(image);
    const needsUpload =
      hasInlineImageData(image) &&
      ((assetId && sourceScope !== (targetScopeId ?? "")) ||
        (!assetId && inThoughtFigure(image)));
    if (!needsUpload) continue;
    const dedupeKey =
      (assetId && htmlAssetKey(sourceScope, assetId)) ||
      image.getAttribute("src") ||
      `anonymous-${anonymousIndex++}`;
    const existing = replacements.get(dedupeKey);
    if (existing) {
      image.setAttribute("data-asset-id", existing);
    } else {
      const file = fileFromDataUrl(
        image.getAttribute("src") || "",
        image.getAttribute("alt") || "粘贴图片",
      );
      if (!file)
        throw new Error("剪贴板中的图片数据无效，请重新复制或使用导出导入。");
      const uploaded = await access.uploadImage(file);
      replacements.set(dedupeKey, uploaded.asset_id);
      image.setAttribute("data-asset-id", uploaded.asset_id);
    }
    image.removeAttribute("src");
    image.removeAttribute("data-fpl-source-scope");
  }
  parsed.querySelectorAll("img[data-asset-id]").forEach((image) => {
    image.removeAttribute("src");
    image.removeAttribute("data-fpl-source-scope");
  });
  parsed.querySelectorAll("figure[data-thought-image]").forEach((figure) => {
    figure.removeAttribute("data-fpl-source-scope");
  });
  for (const canvas of parsed.querySelectorAll("pre[data-fpl-canvas]")) {
    const { scene, assets, sourceScope, needsMigration } = readCanvasHTML(
      canvas,
      targetScopeId,
    );
    if (needsMigration) {
      for (const id of canvasAssetIds(scene)) {
        const key = htmlAssetKey(sourceScope, id);
        if (replacements.has(key)) continue;
        const asset = assets[id];
        const file = uploadableImageFile(
          base64ToBytes(asset.data),
          asset.filename || "画板图片",
          asset.mimeType,
        );
        replacements.set(key, (await access.uploadImage(file)).asset_id);
      }
      canvas.textContent = JSON.stringify(
        mapCanvasAssets(scene, (id) =>
          replacements.get(htmlAssetKey(sourceScope, id))!,
        ),
      );
    }
    canvas.removeAttribute("data-fpl-canvas-assets");
    canvas.removeAttribute("data-fpl-source-scope");
  }
  const slice = ProseMirrorDOMParser.fromSchema(editor.schema).parseSlice(
    parsed.body,
  );
  const { from, to } = editor.state.selection;
  editor.commands.insertContentAt({ from, to }, slice.content.toJSON(), {
    updateSelection: true,
  });
  return true;
}

function legacyCopy(text: string) {
  const textarea = document.createElement("textarea");
  textarea.value = text;
  textarea.setAttribute("readonly", "");
  textarea.style.position = "fixed";
  textarea.style.opacity = "0";
  document.body.appendChild(textarea);
  textarea.select();
  const copied = document.execCommand("copy");
  textarea.remove();
  return copied;
}
