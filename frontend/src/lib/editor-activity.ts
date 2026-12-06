import type { editor } from "monaco-editor";
import type { EditorActivity } from "./types";

const countLimit = 1_000_000;

export class EditorActivityTracker {
  private counts: EditorActivity = {
    version: 1,
    edits: 0,
    pastes: 0,
    undos: 0,
    redos: 0,
    added_units: 0,
    removed_units: 0,
    active_seconds: 0,
  };
  private lastEdit: number | null = null;
  private activeMs = 0;

  edit(event: editor.IModelContentChangedEvent, now: number) {
    if (
      event.isFlush ||
      !event.changes.length ||
      this.counts.edits >= countLimit
    )
      return;
    this.counts.edits++;
    if (event.isUndoing) this.counts.undos++;
    if (event.isRedoing) this.counts.redos++;
    for (const change of event.changes) {
      this.counts.added_units = Math.min(
        countLimit,
        this.counts.added_units + change.text.length,
      );
      this.counts.removed_units = Math.min(
        countLimit,
        this.counts.removed_units + change.rangeLength,
      );
    }
    if (this.lastEdit !== null && now - this.lastEdit <= 30_000)
      this.activeMs = Math.min(
        28_800_000,
        this.activeMs + Math.max(0, now - this.lastEdit),
      );
    this.lastEdit = now;
  }

  paste() {
    this.counts.pastes = Math.min(this.counts.edits, this.counts.pastes + 1);
  }

  pause() {
    this.lastEdit = null;
  }

  snapshot(): EditorActivity | undefined {
    return this.counts.edits
      ? { ...this.counts, active_seconds: Math.floor(this.activeMs / 1000) }
      : undefined;
  }
}
