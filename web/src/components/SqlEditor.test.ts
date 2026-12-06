// SPDX-License-Identifier: AGPL-3.0-only
import { EditorState } from "@codemirror/state";
import { describe, expect, it } from "vitest";
import { plainSpaces } from "./SqlEditor";

describe("SQL editor input", () => {
  it("turns non-breaking spaces into normal spaces", () => {
    const state = EditorState.create({ doc: "", extensions: [plainSpaces] });
    const next = state.update({ changes: { from: 0, insert: "SELECT id, name" } }).state;
    expect(next.doc.toString()).toBe("SELECT id, name");
  });
  it("leaves other text alone", () => {
    const state = EditorState.create({ doc: "x", extensions: [plainSpaces] });
    const next = state.update({ changes: { from: 1, insert: " 'ä​'" } }).state;
    expect(next.doc.toString()).toBe("x 'ä​'");
  });
});
