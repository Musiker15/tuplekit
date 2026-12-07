// SPDX-License-Identifier: AGPL-3.0-only
import { useIntl } from "react-intl";

/** Formats a size in bytes with a fitting unit, in the user's language. */
export function useBytes() {
  const intl = useIntl();
  return (n: number) => {
    const units = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"] as const;
    let v = n;
    let i = 0;
    while (v >= 1024 && i < units.length - 1) {
      v /= 1024;
      i++;
    }
    return intl.formatNumber(v, {
      style: "unit",
      unit: units[i],
      unitDisplay: "short",
      maximumFractionDigits: i === 0 ? 0 : 1,
    });
  };
}
