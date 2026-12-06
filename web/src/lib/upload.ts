// SPDX-License-Identifier: AGPL-3.0-only
// Uploads a file with progress and a way to stop it. fetch() reports no
// upload progress, so this uses XMLHttpRequest.
import { ApiError, apiBase, getCsrfToken } from "../api/client";

export type Upload<T> = { done: Promise<T>; abort: () => void };

export function upload<T>(
  path: string,
  file: Blob,
  onProgress: (sent: number, total: number) => void,
): Upload<T> {
  const xhr = new XMLHttpRequest();
  const done = new Promise<T>((resolve, reject) => {
    xhr.open("POST", `${apiBase}${path}`);
    xhr.withCredentials = true;
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.setRequestHeader("X-CSRF-Token", getCsrfToken());
    xhr.upload.addEventListener("progress", (e) =>
      onProgress(e.loaded, e.lengthComputable ? e.total : file.size),
    );
    xhr.addEventListener("load", () => {
      let body: { error?: { code?: string; message?: string; field?: string } } | undefined;
      try {
        body = JSON.parse(xhr.responseText) as typeof body;
      } catch {
        body = undefined;
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(body as T);
      else
        reject(
          new ApiError(
            xhr.status,
            body?.error?.code ?? "internal",
            body?.error?.message ?? xhr.statusText,
            body?.error?.field,
          ),
        );
    });
    xhr.addEventListener("error", () => reject(new ApiError(0, "network", "network error")));
    xhr.addEventListener("abort", () =>
      reject(new ApiError(0, "upload_aborted", "the upload was stopped")),
    );
    xhr.send(file);
  });
  return { done, abort: () => xhr.abort() };
}

/** Query string from a record, leaving out empty values. */
export function query(values: Record<string, string | undefined>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(values)) if (v) p.set(k, v);
  return p.toString();
}
