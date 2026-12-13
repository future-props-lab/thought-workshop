// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import {
  base64ToBytes, bytesToBase64, fileFromDataUrl, resolveImageMime,
  uploadableImageFile,
} from "../src/features/thought-workshop/imageClipboardCodec";

const signatures = {
  png: [0x89, 0x50, 0x4e, 0x47, 0, 0, 0, 0],
  jpeg: [0xff, 0xd8, 0xff],
  gif: [0x47, 0x49, 0x46, 0, 0, 0],
  webp: [0x52, 0x49, 0x46, 0x46, 0, 0, 0, 0, 0x57, 0x45, 0x42, 0x50],
};
function read(file: File) {
  return new Promise<Uint8Array>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer));
    reader.onerror = () => reject(reader.error);
    reader.readAsArrayBuffer(file);
  });
}

describe("application private image clipboard codec", () => {
  it("roundtrips all byte values across several 0x8000 chunk boundaries", () => {
    const bytes = Uint8Array.from({ length: 0x8000 * 3 + 17 }, (_, i) => i % 256);
    const original = bytes.slice();
    expect(base64ToBytes(bytesToBase64(bytes))).toEqual(original);
    expect(bytes).toEqual(original);
    expect(bytesToBase64(new Uint8Array())).toBe("");
    expect(base64ToBytes("")).toEqual(new Uint8Array());
  });

  it.each(Object.entries(signatures))("sniffs %s, preserves bytes and supplies its extension", async (kind, values) => {
    const bytes = new Uint8Array(values);
    const mime = `image/${kind}`;
    const file = uploadableImageFile(bytes, "原图.旧后缀", "application/octet-stream");
    expect(resolveImageMime(bytes)).toBe(mime);
    expect(file.type).toBe(mime);
    expect(file.name).toBe(`原图.${kind === "jpeg" ? "jpg" : kind}`);
    expect(file.size).toBe(values.length);
    expect(await read(file)).toEqual(bytes);
    expect([...bytes]).toEqual(values);
  });

  it("retains declared supported MIME precedence, including image/jpg alias", async () => {
    const bytes = new Uint8Array(signatures.png);
    const file = uploadableImageFile(bytes, " 白纸.png ", " IMAGE/JPG ");
    expect(file.type).toBe("image/jpg");
    expect(file.name).toBe("白纸.jpg");
    expect(await read(file)).toEqual(bytes);
    expect(resolveImageMime(bytes, "image/webp")).toBe("image/webp");
  });

  it("retains unknown/octet fallback and original partial signature thresholds", () => {
    expect(resolveImageMime(new Uint8Array([1, 2]), "text/plain")).toBe("image/png");
    expect(resolveImageMime(new Uint8Array(signatures.jpeg), " APPLICATION/OCTET-STREAM ")).toBe("image/jpeg");
    expect(resolveImageMime(new Uint8Array(signatures.png), "image/svg+xml")).toBe("image/png");
    expect(resolveImageMime(new Uint8Array(signatures.png).slice(0, 4))).toBe("image/png");
    // Existing PNG recognition checks first four bytes and length >= 8, not the full signature.
    expect(resolveImageMime(new Uint8Array(signatures.png))).toBe("image/png");
    expect(resolveImageMime(new Uint8Array(signatures.gif).slice(0, 3))).toBe("image/png");
    expect(resolveImageMime(new Uint8Array(signatures.webp).slice(0, 11))).toBe("image/png");
  });

  it("preserves Unicode filename normalization and copies the File byte snapshot", async () => {
    for (const [name, expected] of [["", "粘贴图片.png"], ["   ", "粘贴图片.png"], [".png", "粘贴图片.png"], [" 层级.草稿.终稿🖼️.jpeg ", "层级.草稿.终稿🖼️.png"]]) {
      const bytes = new Uint8Array([0, 255, 128]);
      const file = uploadableImageFile(bytes, name);
      bytes[0] = 42;
      expect(file.name).toBe(expected);
      expect(file.type).toBe("image/png");
      expect(await read(file)).toEqual(new Uint8Array([0, 255, 128]));
    }
  });

  it("converts exact case-insensitive base64 data URLs without altering bytes", async () => {
    const bytes = new Uint8Array(signatures.jpeg);
    const file = fileFromDataUrl(`DATA:application/octet-stream;BASE64,${bytesToBase64(bytes)}`, "相片.png");
    expect(file).not.toBeNull();
    expect(file!.type).toBe("image/jpeg");
    expect(file!.name).toBe("相片.jpg");
    expect(await read(file!)).toEqual(bytes);
  });

  it("keeps the exact URL grammar and existing malformed base64 error behavior", () => {
    for (const value of ["", "data:;base64,AA==", "data:image/png;base64,", "data:image/png;charset=utf8;base64,AA==", "data:image/png,AA==", "data:image/png;base64,AA==\n", "data:image/png;base64,%"]) {
      expect(fileFromDataUrl(value, "图")).toBeNull();
    }
    expect(() => base64ToBytes("%")).toThrow();
    expect(() => fileFromDataUrl("data:image/png;base64,A===", "图")).toThrow();
  });
});
