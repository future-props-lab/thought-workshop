import type { JSONContent } from "@tiptap/react";
import { canvasAssetIds, mapCanvasAssets, parseCanvasScene } from "./diagrams/model";
import { base64ToBytes } from "./imageClipboardCodec";

/** Clipboard format and asset validation; no DOM, network or browser clipboard. */
export const THOUGHT_CLIPBOARD_MIME =
  "application/vnd.future-props-lab.thought+json";
/** Chromium/Electron ClipboardItem key; paste events cannot read this via getData. */
export const THOUGHT_CLIPBOARD_WEB_MIME = `web ${THOUGHT_CLIPBOARD_MIME}`;
export const THOUGHT_CLIPBOARD_VERSION = 1;
export const THOUGHT_CLIPBOARD_MAX_BYTES = 128 * 1024 * 1024;

export class ThoughtClipboardFormatError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ThoughtClipboardFormatError";
  }
}

export type ClipboardAsset = {
  mimeType: string;
  data: string;
  filename: string;
};

export type ThoughtClipboardPayload = {
  version: 1;
  sourceScopeId: string | null;
  fragment: { type: "doc"; content: JSONContent[] };
  assets: Record<string, ClipboardAsset>;
};

export function uniqueImageIds(content: JSONContent[], result = new Set<string>()) {
  if (!Array.isArray(content)) return [...result];
  for (const node of content) {
    if (node.type === "image" && typeof node.attrs?.assetId === "string")
      result.add(node.attrs.assetId);
    if (node.type === "canvas")
      canvasAssetIds(parseCanvasScene(node.attrs?.scene)).forEach((id) =>
        result.add(id),
      );
    if (node.content) uniqueImageIds(node.content, result);
  }
  return [...result];
}

export function isPayload(value: unknown): value is ThoughtClipboardPayload {
  if (!value || typeof value !== "object") return false;
  const payload = value as Partial<ThoughtClipboardPayload>;
  return (
    payload.version === THOUGHT_CLIPBOARD_VERSION &&
    !!payload.fragment &&
    payload.fragment.type === "doc" &&
    Array.isArray(payload.fragment.content) &&
    !!payload.assets &&
    typeof payload.assets === "object"
  );
}

export function parsePayloadText(raw: string) {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    throw new ThoughtClipboardFormatError(
      "剪贴板数据损坏，请重新复制或使用导出导入。",
    );
  }
  if (!isPayload(parsed))
    throw new ThoughtClipboardFormatError(
      "剪贴板格式不受支持，请重新复制或使用导出导入。",
    );
  return parsed;
}

export function rewriteAssetIds(
  content: JSONContent[],
  replacements: Record<string, string>,
): JSONContent[] {
  return content.map((node) => ({
    ...node,
    attrs:
      node.type === "image" && typeof node.attrs?.assetId === "string"
        ? {
            ...node.attrs,
            assetId: replacements[node.attrs.assetId] ?? node.attrs.assetId,
          }
        : node.type === "canvas"
          ? {
              scene: mapCanvasAssets(
                parseCanvasScene(node.attrs?.scene),
                (id) => replacements[id] ?? id,
              ),
            }
          : node.attrs,
    content: node.content
      ? rewriteAssetIds(node.content, replacements)
      : node.content,
  }));
}

export function validateImageAssets(
  content: JSONContent[],
  assets: Record<string, ClipboardAsset>,
) {
  let totalBytes = 0;
  for (const assetId of uniqueImageIds(content)) {
    const asset = assets[assetId];
    if (
      !asset ||
      typeof asset.data !== "string" ||
      typeof asset.mimeType !== "string"
    )
      throw new Error("剪贴板中的图片数据无效，请重新复制或使用导出导入。");
    let bytes: Uint8Array;
    try {
      bytes = base64ToBytes(asset.data);
    } catch {
      throw new Error("剪贴板中的图片数据无效，请重新复制或使用导出导入。");
    }
    totalBytes += bytes.byteLength;
    if (totalBytes > THOUGHT_CLIPBOARD_MAX_BYTES)
      throw new Error("剪贴板中的图片过大，请重新复制或使用导出导入。");
  }
}
// Wire version 1 is validated here; stored payloads are not migrated.
