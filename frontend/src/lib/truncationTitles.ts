// ── Full text on hover for truncated text ───────────────────────────────────
// Anything cut with `text-overflow: ellipsis` (file names in the Library,
// project names, paths…) shows its full text as a tooltip on hover. One
// delegated listener does it for the whole app, so components need nothing:
// when the pointer enters an element, the nearest ancestor that is actually
// truncated right now gets a `title` with its full text. Elements that already
// have their own `title` are left alone.

/** How far up from the hovered element to look for the truncating box. */
const MAX_DEPTH = 5;

/** Remembers the title we set, so a title the component sets itself is never touched. */
const MARK = "autoTitle"; // data-auto-title

/** Decorative bits (icons, the Library's ★) aren't part of the text. */
const SKIP = '[role="img"], [aria-hidden="true"], svg, select, input, button, textarea';

function isTruncated(el: HTMLElement): boolean {
  if (el.clientWidth === 0) return false; // inline boxes report 0: their block parent decides
  if (getComputedStyle(el).textOverflow !== "ellipsis") return false;
  return el.scrollWidth > el.clientWidth + 1; // +1: subpixel rounding
}

/** The element's visible text, skipping decorative children, whitespace collapsed. */
export function fullText(el: HTMLElement): string {
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT, {
    acceptNode: (n) =>
      n instanceof Element && n !== el && n.matches(SKIP)
        ? NodeFilter.FILTER_REJECT // drops the whole subtree
        : NodeFilter.FILTER_ACCEPT,
  });
  let text = "";
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    if (n.nodeType === Node.TEXT_NODE) text += n.nodeValue ?? "";
  }
  return text.replace(/\s+/g, " ").trim();
}

function ownsTitle(el: HTMLElement): boolean {
  const mark = el.dataset[MARK];
  return mark !== undefined && el.getAttribute("title") === mark;
}

/** Sets, refreshes or removes our title on `el`; true if `el` now carries one. */
function refresh(el: HTMLElement): boolean {
  const ours = ownsTitle(el);
  if (!ours) {
    delete el.dataset[MARK];
    if (el.hasAttribute("title")) return false; // the component's own tooltip wins
  }
  const text = isTruncated(el) ? fullText(el) : "";
  if (text) {
    el.setAttribute("title", text);
    el.dataset[MARK] = text;
    return true;
  }
  if (ours) {
    el.removeAttribute("title");
    delete el.dataset[MARK];
  }
  return false;
}

export function installTruncationTitles(): () => void {
  let current: HTMLElement | null = null;

  function onOver(e: MouseEvent) {
    let el = e.target instanceof HTMLElement ? e.target : null;
    for (let depth = 0; el && el !== document.body && depth < MAX_DEPTH; depth++) {
      if (refresh(el)) {
        current = el;
        return;
      }
      el = el.parentElement;
    }
    current = null;
  }

  // Scrolling under a still pointer (virtualised lists, resized columns) can
  // change what's under it without a new mouseover: re-check the last one.
  function onScroll() {
    if (current && !refresh(current)) current = null;
  }

  document.addEventListener("mouseover", onOver, { capture: true, passive: true });
  document.addEventListener("scroll", onScroll, { capture: true, passive: true });
  return () => {
    document.removeEventListener("mouseover", onOver, { capture: true });
    document.removeEventListener("scroll", onScroll, { capture: true });
  };
}
