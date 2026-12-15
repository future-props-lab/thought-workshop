import { canvasAssetIds, parseCanvasScene } from "./diagrams/model";
import {
  ThoughtClipboardFormatError,
  validateImageAssets,
  type ClipboardAsset,
  type ThoughtClipboardPayload,
} from "./clipboardModel";

/** DOM conversion only; callers own all reads, uploads and editor transactions. */
export function hasInlineImageData(image: Element) {
  return /^data:[^;,]+;base64,/i.test(image.getAttribute("src") || "");
}

export function imageSourceScope(image: Element) {
  const figure = image.closest("figure[data-thought-image]");
  return (
    image.getAttribute("data-fpl-source-scope") ??
    figure?.getAttribute("data-fpl-source-scope")
  );
}

export function inThoughtFigure(image: Element) {
  return Boolean(image.closest("figure[data-thought-image]"));
}

function scopeDiffers(image: Element, targetScopeId?: string) {
  return imageSourceScope(image) !== (targetScopeId ?? "");
}

function isMigratableInlineImage(
  image: Element,
  targetScopeId?: string,
  preserveMigratableImages = false,
) {
  if (!preserveMigratableImages || !hasInlineImageData(image)) return false;
  const assetId = image.getAttribute("data-asset-id");
  if (assetId) return scopeDiffers(image, targetScopeId);
  return inThoughtFigure(image);
}

function dataUrl(mimeType: string, data: string) {
  return `data:${mimeType || "application/octet-stream"};base64,${data}`;
}

export function htmlWithInlineAssets(html: string, payload: ThoughtClipboardPayload) {
  const parsed = new DOMParser().parseFromString(html, "text/html");
  parsed
    .querySelectorAll(
      "span[data-document-reference],div[data-document-card],div[data-document-directory]",
    )
    .forEach((reference) => {
      reference.setAttribute(
        "data-fpl-source-scope",
        payload.sourceScopeId || "",
      );
    });
  parsed.querySelectorAll("pre[data-fpl-canvas]").forEach((canvas) => {
    const scene = parseCanvasScene(JSON.parse(canvas.textContent || ""));
    const assets = Object.fromEntries(
      canvasAssetIds(scene).map((id) => [id, payload.assets[id]]),
    );
    canvas.setAttribute("data-fpl-source-scope", payload.sourceScopeId || "");
    if (Object.keys(assets).length)
      canvas.setAttribute("data-fpl-canvas-assets", JSON.stringify(assets));
  });
  parsed.querySelectorAll("img[data-asset-id]").forEach((image) => {
    const assetId = image.getAttribute("data-asset-id");
    const asset = assetId ? payload.assets[assetId] : undefined;
    if (!asset) return;
    image.setAttribute("src", dataUrl(asset.mimeType, asset.data));
    image.setAttribute("data-fpl-source-scope", payload.sourceScopeId || "");
    const figure = image.closest("figure[data-thought-image]");
    if (figure)
      figure.setAttribute("data-fpl-source-scope", payload.sourceScopeId || "");
  });
  return parsed.body.innerHTML;
}

function removeManagedImage(image: Element) {
  const figure = image.closest("figure[data-thought-image]");
  (figure ?? image).remove();
}

export function readCanvasHTML(canvas: Element, targetScopeId?: string) {
  let scene;
  try {
    scene = parseCanvasScene(JSON.parse(canvas.textContent || ""));
  } catch {
    throw new ThoughtClipboardFormatError("剪贴板画板数据无效或版本不支持。");
  }
  const sourceScope = canvas.getAttribute("data-fpl-source-scope");
  const needsMigration =
    canvasAssetIds(scene).length > 0 &&
    (!sourceScope || sourceScope !== targetScopeId);
  let assets: Record<string, ClipboardAsset> = {};
  if (needsMigration) {
    try {
      const value: unknown = JSON.parse(
        canvas.getAttribute("data-fpl-canvas-assets") || "null",
      );
      if (!value || typeof value !== "object" || Array.isArray(value))
        throw new Error();
      assets = value as Record<string, ClipboardAsset>;
      validateImageAssets([{ type: "canvas", attrs: { scene } }], assets);
    } catch {
      throw new Error(
        "剪贴板画板中的图片缺少可迁移数据，请重新复制或使用导出导入。",
      );
    }
  }
  return { scene, assets, sourceScope, needsMigration };
}

export function htmlAssetKey(sourceScope: string | null | undefined, assetId: string) {
  return JSON.stringify([sourceScope ?? null, assetId]);
}

export function sanitizeThoughtPastedHTML(
  html: string,
  targetScopeId?: string,
  options: { preserveMigratableImages?: boolean } = {},
) {
  const parsed = new DOMParser().parseFromString(html, "text/html");
  parsed
    .querySelectorAll("script,iframe,object,embed,style")
    .forEach((node) => node.remove());
  parsed.querySelectorAll("pre[data-fpl-canvas]").forEach((canvas) => {
    try {
      const { scene, needsMigration } = readCanvasHTML(canvas, targetScopeId);
      if (needsMigration && !options.preserveMigratableImages) {
        canvas.remove();
        return;
      }
      // Keep only validated scene JSON, never markup nested in the pre block.
      canvas.textContent = JSON.stringify(scene);
      if (!needsMigration) canvas.removeAttribute("data-fpl-canvas-assets");
    } catch {
      canvas.remove();
    }
  });
  parsed.querySelectorAll("img").forEach((image) => {
    const assetId = image.getAttribute("data-asset-id");
    const sourceScope = imageSourceScope(image);
    const migratable = isMigratableInlineImage(
      image,
      targetScopeId,
      options.preserveMigratableImages,
    );
    if (
      !assetId &&
      !(
        options.preserveMigratableImages &&
        inThoughtFigure(image) &&
        hasInlineImageData(image)
      )
    ) {
      removeManagedImage(image);
      return;
    }
    if (sourceScope && sourceScope !== (targetScopeId ?? "") && !migratable) {
      removeManagedImage(image);
      return;
    }
    if (!migratable) image.removeAttribute("src");
  });
  parsed
    .querySelectorAll('span[data-document-reference][data-ref-kind="note"]')
    .forEach((reference) => {
      if (
        !targetScopeId ||
        reference.getAttribute("data-fpl-source-scope") !== targetScopeId
      )
        reference.replaceWith(
          document.createTextNode(reference.textContent || "文档引用"),
        );
    });
  parsed
    .querySelectorAll<HTMLElement>(
      'div[data-document-card][data-navigation-kind="note"]',
    )
    .forEach((node) => {
      if (!targetScopeId || node.dataset.fplSourceScope !== targetScopeId)
        node.removeAttribute("data-navigation-noteid");
    });
  parsed
    .querySelectorAll<HTMLElement>("div[data-document-directory]")
    .forEach((node) => {
      if (!targetScopeId || node.dataset.fplSourceScope !== targetScopeId)
        node.removeAttribute("data-navigation-parentid");
    });
  parsed.querySelectorAll("*").forEach((node) =>
    Array.from(node.attributes).forEach((attribute) => {
      const name = attribute.name.toLowerCase();
      const allowedImageAttrs = new Set([
        "data-asset-id",
        "data-caption",
        "data-fpl-source-scope",
        "alt",
        "title",
        "width",
        "height",
        ...(options.preserveMigratableImages ? ["src"] : []),
      ]);
      const allowedFigureAttrs = new Set([
        "data-thought-image",
        "data-fpl-source-scope",
        "data-align",
        "data-crop-left",
        "data-crop-top",
        "data-crop-width",
        "data-crop-height",
      ]);
      const allowed =
        (node.matches("aside[data-callout],div[data-callout]") &&
          (name === "data-callout" || name === "data-callout-title")) ||
        (node.matches("div[data-card-grid]") && name === "data-card-grid") ||
        (node.matches("div[data-document-card],div[data-document-directory]") &&
          (name === "data-document-card" ||
            name === "data-document-directory" ||
            name === "data-fpl-source-scope" ||
            [
              "kind",
              "noteid",
              "libraryid",
              "documentid",
              "style",
              "eyebrow",
              "parentid",
            ].some((key) => name === `data-navigation-${key}`))) ||
        (node.matches("span[data-document-reference]") &&
          (name === "data-document-reference" ||
            [
              "kind",
              "noteid",
              "libraryid",
              "documentid",
              "label",
              "customlabel",
            ].some((key) => name === `data-ref-${key}`))) ||
        (node.tagName === "IMG" && allowedImageAttrs.has(name)) ||
        (node.matches("figure[data-thought-image]") &&
          allowedFigureAttrs.has(name)) ||
        (node.matches("pre[data-fpl-canvas]") &&
          (name === "data-fpl-canvas" ||
            name === "data-fpl-source-scope" ||
            (options.preserveMigratableImages &&
              name === "data-fpl-canvas-assets")));
      if (name.startsWith("on") || (name.startsWith("data-") && !allowed))
        node.removeAttribute(attribute.name);
    }),
  );
  parsed.querySelectorAll("figure[data-thought-image]").forEach((figure) => {
    const image = figure.querySelector("img");
    const keepInline =
      options.preserveMigratableImages &&
      image &&
      hasInlineImageData(image) &&
      !image.getAttribute("data-asset-id");
    if (!figure.querySelector("img[data-asset-id]") && !keepInline)
      figure.remove();
  });
  return parsed.body.innerHTML;
}

export function htmlNeedsManagedMigration(
  html: string,
  targetScopeId?: string,
) {
  const parsed = new DOMParser().parseFromString(html, "text/html");
  if (
    [...parsed.querySelectorAll("pre[data-fpl-canvas]")].some((canvas) => {
      try {
        return readCanvasHTML(canvas, targetScopeId).needsMigration;
      } catch {
        // Route malformed or incomplete scenes through the explicit error path.
        return true;
      }
    })
  )
    return true;
  return [...parsed.querySelectorAll("img")].some((image) => {
    const assetId = image.getAttribute("data-asset-id");
    if (assetId) return scopeDiffers(image, targetScopeId);
    return inThoughtFigure(image) && hasInlineImageData(image);
  });
}

export function hasUnrecoverableManagedImage(html: string, targetScopeId?: string) {
  const parsed = new DOMParser().parseFromString(html, "text/html");
  return [...parsed.querySelectorAll("img")].some((image) => {
    const assetId = image.getAttribute("data-asset-id");
    if (assetId)
      return scopeDiffers(image, targetScopeId) && !hasInlineImageData(image);
    return inThoughtFigure(image) && !hasInlineImageData(image);
  });
}
// Source scope stays attached until the coordinator replaces migrated assets.
