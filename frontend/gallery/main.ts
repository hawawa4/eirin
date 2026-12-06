import { mount } from "svelte";
import "../src/style.less";
import GalleryApp from "../src/gallery/GalleryApp.svelte";
import { installTruncationTitles } from "../src/lib/truncationTitles";

installTruncationTitles();

mount(GalleryApp, { target: document.getElementById("app")! });
