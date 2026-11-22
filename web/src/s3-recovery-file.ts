// SPDX-License-Identifier: GPL-2.0-only
import type { BackupTarget } from "./backup-targets";
import { el } from "./dom";

const format = "unraid-advanced-vm/s3-recovery";
const keyPattern = /^[0-9a-f]{64}$/;
type Location = Pick<
  Required<BackupTarget>,
  "endpoint" | "region" | "bucket" | "prefix"
>;

function location(target: Partial<Location>): Location {
  const { endpoint, region, bucket, prefix } = target;
  let url: URL | undefined;
  try {
    url = new URL(endpoint || "");
  } catch {
    /* Missing or incomplete address. */
  }
  if (
    typeof endpoint !== "string" ||
    typeof region !== "string" ||
    typeof bucket !== "string" ||
    typeof prefix !== "string" ||
    !url ||
    url.protocol !== "https:" ||
    url.username ||
    url.password ||
    url.pathname !== "/" ||
    url.search ||
    url.hash ||
    !region ||
    !/^[A-Za-z0-9-]{1,64}$/.test(region) ||
    !bucket ||
    !/^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/.test(bucket) ||
    bucket.includes("..") ||
    !prefix ||
    prefix.length > 256 ||
    !/^[A-Za-z0-9_-]+(?:\/[A-Za-z0-9_-]+)*$/.test(prefix)
  ) {
    throw new Error(
      "Enter the S3 endpoint, region, bucket and prefix before saving a recovery file.",
    );
  }
  return { endpoint: url.origin, region, bucket, prefix };
}

export async function fingerprint(value: string) {
  if (!window.isSecureContext)
    throw new Error("Use HTTPS to configure an encryption key.");
  if (!keyPattern.test(value))
    throw new Error("Enter a 64-character hexadecimal recovery key.");
  const bytes = Uint8Array.from(value.match(/../g)!, (part) =>
    parseInt(part, 16),
  );
  try {
    const hash = await crypto.subtle.digest("SHA-256", bytes);
    return Array.from(new Uint8Array(hash), (byte) =>
      byte.toString(16).padStart(2, "0"),
    ).join("");
  } finally {
    bytes.fill(0);
  }
}

export function downloadRecoveryFile(
  target: BackupTarget,
  keyHex: string,
  keyId: string,
) {
  const destination = location(target);
  const document = {
    format,
    version: 1,
    destination,
    fingerprint: keyId,
    keyHex,
  };
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(document, null, 2) + "\n"], {
      type: "application/json",
    }),
  );
  const link = el("a");
  link.href = url;
  link.download =
    "advanced-vm-" +
    destination.bucket +
    "-" +
    keyId.slice(0, 12) +
    ".recovery.json";
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export async function readRecoveryFile(file: File, target: BackupTarget) {
  if (file.size > 8192) throw new Error("Invalid recovery file.");
  const text = (await file.text()).trim();
  if (keyPattern.test(text.toLowerCase())) {
    const keyHex = text.toLowerCase();
    return { keyHex, keyId: await fingerprint(keyHex) };
  }
  let data;
  try {
    data = JSON.parse(text);
  } catch {
    throw new Error("Invalid recovery file.");
  }
  if (
    data?.format !== format ||
    data.version !== 1 ||
    !data.destination ||
    typeof data.keyHex !== "string"
  )
    throw new Error("Invalid recovery file.");
  const keyId = await fingerprint(data.keyHex);
  if (data.fingerprint !== keyId)
    throw new Error("The recovery file fingerprint does not match its key.");
  const saved = location(data.destination);
  const current = location(target);
  if (
    saved.endpoint !== current.endpoint ||
    saved.region !== current.region ||
    saved.bucket !== current.bucket ||
    saved.prefix !== current.prefix
  )
    throw new Error(
      "This recovery file belongs to a different S3 destination.",
    );
  return { keyHex: data.keyHex as string, keyId };
}
