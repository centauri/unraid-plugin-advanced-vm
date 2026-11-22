// SPDX-License-Identifier: GPL-2.0-only
import { restoreTestEditor } from "./restore-schedule";
import { copyScheduleEditor, scheduleEditor } from "./schedules";
import type { VMScheduleKind } from "./schedule-selection";

export const vmScheduleEditors: Record<VMScheduleKind, typeof copyScheduleEditor> = {
  snapshot: (vm, settings, save, action, openTask) => scheduleEditor(vm, settings, save, action, true, openTask),
  copy: copyScheduleEditor,
  "restore-test": restoreTestEditor,
};
