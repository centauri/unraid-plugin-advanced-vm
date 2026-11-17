// SPDX-License-Identifier: GPL-2.0-only
import "./types";
export const boot = window.AVM;
export const t = (source: string) => boot.catalog[source] || source;
