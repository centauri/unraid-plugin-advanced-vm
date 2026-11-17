// SPDX-License-Identifier: GPL-2.0-only
import { boot, t } from "./i18n";
export async function api(
  resource: string,
  payload?: unknown,
  parameters: Record<string, string> = {},
): Promise<any> {
  const url = "/plugins/unraid-advanced-vm/api.php";
  const response = await fetch(
    payload
      ? resource
        ? `${url}?resource=${encodeURIComponent(resource)}`
        : url
      : `${url}?${new URLSearchParams({ ...parameters, resource })}`,
    payload
      ? {
          method: "POST",
          headers: { "X-Advanced-VM-CSRF": boot.csrf },
          credentials: "same-origin",
          body: new URLSearchParams({
            csrf_token: boot.csrf,
            payload: JSON.stringify(payload),
          }),
        }
      : { credentials: "same-origin", cache: "no-store" },
  );
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || t("Request failed"));
  return data;
}
