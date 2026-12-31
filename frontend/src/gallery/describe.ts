import {
  exposureText,
  formatDay,
  formatDuration,
  type FrameInfo,
} from "../lib/slideshow/frameInfo";
import type { GalleryImage } from "./types";

/** The capture details shown with a picture, from what the server worked out. */
export function describeImage(img: GalleryImage): FrameInfo {
  const rows: FrameInfo["rows"] = [];
  if (img.telescope) rows.push(["Telescope", img.telescope]);
  const exposure = exposureText(img);
  if (exposure) rows.push(["Exposure", exposure]);
  if (img.date) rows.push(["Date", formatDay(img.date)]);
  if (img.filter) rows.push(["Filter", img.filter]);
  return { title: img.title, rows };
}

/** One line for a card: "Jan 1, 2024 · 5 min". */
export function summaryLine(img: GalleryImage): string {
  const parts = [
    img.date ? formatDay(img.date) : "",
    img.exposure > 0 ? formatDuration(img.exposure) : "",
  ];
  return parts.filter(Boolean).join(" · ");
}
