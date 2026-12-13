/** Browser-local byte conversion; clipboard orchestration retains upload ownership. */
export function bytesToBase64(bytes: Uint8Array) {
  let binary = "";
  const chunkSize = 0x8000;
  for (let index = 0; index < bytes.length; index += chunkSize)
    binary += String.fromCharCode(...bytes.subarray(index, index + chunkSize));
  return btoa(binary);
}

export function base64ToBytes(value: string) {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index++)
    bytes[index] = binary.charCodeAt(index);
  return bytes;
}

const IMAGE_MIME_EXTENSIONS: Record<string, string> = {
  "image/png": ".png",
  "image/jpeg": ".jpg",
  "image/jpg": ".jpg",
  "image/gif": ".gif",
  "image/webp": ".webp",
};

function extensionForImageMime(mimeType: string) {
  return IMAGE_MIME_EXTENSIONS[mimeType.toLowerCase()] ?? null;
}

function sniffImageMime(bytes: Uint8Array) {
  if (
    bytes.length >= 8 &&
    bytes[0] === 0x89 &&
    bytes[1] === 0x50 &&
    bytes[2] === 0x4e &&
    bytes[3] === 0x47
  )
    return "image/png";
  if (
    bytes.length >= 3 &&
    bytes[0] === 0xff &&
    bytes[1] === 0xd8 &&
    bytes[2] === 0xff
  )
    return "image/jpeg";
  if (
    bytes.length >= 6 &&
    bytes[0] === 0x47 &&
    bytes[1] === 0x49 &&
    bytes[2] === 0x46
  )
    return "image/gif";
  if (
    bytes.length >= 12 &&
    bytes[0] === 0x52 &&
    bytes[1] === 0x49 &&
    bytes[2] === 0x46 &&
    bytes[3] === 0x46 &&
    bytes[8] === 0x57 &&
    bytes[9] === 0x45 &&
    bytes[10] === 0x42 &&
    bytes[11] === 0x50
  )
    return "image/webp";
  return null;
}

export function resolveImageMime(bytes: Uint8Array, declaredType?: string) {
  const declared = (declaredType || "").toLowerCase().trim();
  if (declared && declared !== "application/octet-stream") {
    if (extensionForImageMime(declared)) return declared;
  }
  return sniffImageMime(bytes) || "image/png";
}

/** Backend upload validates by filename extension; alt text alone is rejected. */
export function uploadableImageFile(
  bytes: Uint8Array,
  filename: string,
  declaredType?: string,
) {
  const mimeType = resolveImageMime(bytes, declaredType);
  const extension = extensionForImageMime(mimeType) || ".png";
  const base =
    (filename || "粘贴图片").replace(/\.[^.]+$/u, "").trim() || "粘贴图片";
  return new File([bytes], `${base}${extension}`, { type: mimeType });
}

export function fileFromDataUrl(value: string, filename: string) {
  const match = value.match(/^data:([^;,]+);base64,([A-Za-z0-9+/=]+)$/i);
  if (!match) return null;
  return uploadableImageFile(base64ToBytes(match[2]), filename, match[1]);
}
