// SPDX-License-Identifier: AGPL-3.0-only
import { createContext, useContext } from "react";

/** Reloads the object tree, for example after a table was created or dropped. */
export const TreeRefreshContext = createContext<() => void>(() => undefined);

export function useTreeRefresh() {
  return useContext(TreeRefreshContext);
}
