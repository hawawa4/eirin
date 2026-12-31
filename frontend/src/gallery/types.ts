// Mirrors internal/app/gallery_server.go (GalleryImage, GalleryInfo). The
// gallery service exists only in the server build, so there are no generated
// bindings for it: these types are written by hand.

export type GalleryView = "grid" | "atlas" | "universe" | "slideshow";
export type GalleryTheme = "blue" | "red" | "grey";

export interface GalleryImage {
  /** Opaque id of the picture (links and the atlas key it by). */
  path: string;
  /** Ids of its files, the preview route's `path`: the PNG/JPEG/TIFF export and the processed FITS ("high quality"). Either may be missing. */
  imgPath?: string;
  hqPath?: string;
  title: string;
  telescope: string;
  filter: string;
  /** "2006-01-02", or empty. */
  date: string;
  /** Stacked subs and one sub's seconds (0 when they differ), when known. */
  subs: number;
  subExposure: number;
  /** Total integration in seconds, when known. */
  exposure: number;
  solved: boolean;
  ra: number;
  dec: number;
  /** Arcsec per pixel. */
  pixelScale: number;
  rotation: number;
}

export interface GalleryInfo {
  title: string;
  subtitle: string;
  about: string;
  theme: GalleryTheme;
  view: GalleryView;
  homeUrl: string;
  homeLabel: string;
  /** False until the server has read a library snapshot. */
  loaded: boolean;
  /** The pictures, each once: its export and its FITS are two files of one picture. */
  images: GalleryImage[];
  /** The plate-solved pictures, for the sky atlas. */
  sky: GalleryImage[];
}
