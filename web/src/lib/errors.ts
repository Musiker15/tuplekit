// SPDX-License-Identifier: AGPL-3.0-only
import { ApiError } from "../api/client";
import { catalogs, type MessageId, type MessageValues } from "../i18n";

type T = (id: MessageId, values?: MessageValues) => string;

function isMessageId(id: string): id is MessageId {
  return id in catalogs.en;
}

/** Turns an error into a translated sentence. Server codes map to error.<code>. */
export function errorText(t: T, err: unknown): string {
  if (err instanceof ApiError) {
    const id = `error.${err.code}`;
    if (isMessageId(id)) return t(id);
    return t("error.unknown", { code: err.code });
  }
  if (err instanceof DOMException && err.name === "NotAllowedError") {
    return t("error.passkey_cancelled");
  }
  return t("error.unknown", { code: "client" });
}

/** Field errors of a validation answer, keyed by field name. */
export function fieldErrors(t: T, err: unknown): Record<string, string> {
  if (err instanceof ApiError && err.field) {
    return { [err.field]: errorText(t, err) };
  }
  return {};
}
