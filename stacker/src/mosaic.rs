//! Mosaic pointing detection and optimal cropped-rectangle extraction (upright or rotated)
//! with linear WCS preservation.

use std::collections::BTreeSet;
use std::fs;
use std::path::{Path, PathBuf};

use rayon::prelude::*;

use crate::error::{Result, StageError};
use crate::fits::{read_fits, read_header, write_rgb_f32_fits, FitsHeader};
use crate::image_io::{binary_erosion_box3, connected_components_4, median_f32};
use crate::paths::temp_beside;

/// Subs are a mosaic when their pointings spread (95th percentile of the
/// distances from their centre) over more than this fraction of the field's
/// short side. Dithering and drift move a Seestar by a few arcminutes; the
/// panels of even a two-panel mosaic sit ~0.4 field from the centre.
pub const SPREAD_FRACTION: f64 = 0.25;
pub const MAX_SAMPLE: usize = 2000;
pub const ARCSEC_PER_RAD: f64 = 206264.806;
pub const MAX_HOLE: usize = 64;
pub const MIN_ROTATE_GAIN: f64 = 1.10;
pub const EDGE_TRIM: usize = 3;
pub const SEARCH_BLOCKS: usize = 150;
pub const REFINE_BLOCKS: usize = 400;

#[derive(Debug, Clone, Copy)]
pub struct FramePointing {
    pub ra: f64,
    pub dec: f64,
    pub width: usize,
    pub height: usize,
}

pub fn read_frames(files: &[PathBuf], limit: Option<usize>) -> Vec<FramePointing> {
    let mut sel: Vec<&PathBuf> = files.iter().collect();
    if let Some(lim) = limit {
        if lim == 0 {
            return Vec::new();
        }
        if sel.len() > lim {
            if lim == 1 {
                sel = vec![sel[0]];
            } else {
                let step = (sel.len() - 1) as f64 / (lim - 1) as f64;
                sel = (0..lim)
                    .map(|i| &files[(i as f64 * step).round() as usize])
                    .collect();
            }
        }
    }
    let mut out = Vec::new();
    for f in sel {
        let Ok(h) = read_header(f) else { continue };
        let (Some(ra), Some(dec)) = (h.get_f64("RA"), h.get_f64("DEC")) else {
            continue;
        };
        if ra.is_finite() && dec.is_finite() && (-90.0..=90.0).contains(&dec) && h.width > 0 && h.height > 0 {
            out.push(FramePointing {
                ra,
                dec,
                width: h.width,
                height: h.height,
            });
        }
    }
    out
}

pub fn separation_deg(ra1: f64, dec1: f64, ra2: f64, dec2: f64) -> f64 {
    let (r1, d1, r2, d2) = (
        ra1.to_radians(),
        dec1.to_radians(),
        ra2.to_radians(),
        dec2.to_radians(),
    );
    let a = ((d2 - d1) * 0.5).sin().powi(2)
        + d1.cos() * d2.cos() * ((r2 - r1) * 0.5).sin().powi(2);
    2.0 * a.clamp(0.0, 1.0).sqrt().asin().to_degrees()
}

pub fn scale_arcsec(focal_mm: f64, pixel_um: f64) -> f64 {
    ARCSEC_PER_RAD * pixel_um * 1e-3 / focal_mm
}

pub fn mean_pointing(pts: &[(f64, f64)]) -> (f64, f64) {
    let n = pts.len().max(1) as f64;
    let (mut x, mut y, mut z) = (0.0, 0.0, 0.0);
    for &(ra, dec) in pts {
        let r = ra.to_radians();
        let d = dec.to_radians();
        x += d.cos() * r.cos();
        y += d.cos() * r.sin();
        z += d.sin();
    }
    x /= n;
    y /= n;
    z /= n;
    let mut ra = y.atan2(x).to_degrees().rem_euclid(360.0);
    if ra >= 360.0 {
        ra = 0.0;
    }
    let dec = z.atan2(x.hypot(y)).to_degrees();
    (ra, dec)
}

#[derive(Debug, Clone)]
pub struct Spread {
    pub pointings: usize,
    pub spread_deg: f64,
    pub field_deg: f64,
    pub is_mosaic: bool,
}

impl Spread {
    pub fn describe(&self) -> String {
        format!(
            "{} pointings, up to {:.2} deg from their centre, {:.2} deg field",
            self.pointings, self.spread_deg, self.field_deg
        )
    }
}

pub fn spread(frames: &[FramePointing], focal_mm: f64, pixel_um: f64) -> Option<Spread> {
    if frames.is_empty() || focal_mm <= 0.0 || pixel_um <= 0.0 {
        return None;
    }
    let mut uniq: BTreeSet<(i64, i64)> = BTreeSet::new();
    for f in frames {
        uniq.insert(((f.ra * 1e4).round() as i64, (f.dec * 1e4).round() as i64));
    }
    let pts: Vec<(f64, f64)> = uniq
        .into_iter()
        .map(|(r, d)| (r as f64 / 1e4, d as f64 / 1e4))
        .collect();
    let (cra, cdec) = mean_pointing(&pts);
    // The 95th percentile of every frame's distance, so a few stray frames
    // (a slew, a bad solve) don't make a mosaic. Eirin's own check
    // (internal/stacking/mosaic.go) uses the same rule.
    let mut dist: Vec<f64> = frames.iter().map(|f| separation_deg(f.ra, f.dec, cra, cdec)).collect();
    dist.sort_by(|a, b| a.total_cmp(b));
    let far = dist[((0.95 * dist.len() as f64).ceil() as usize).max(1) - 1];
    let short = (frames[0].width.min(frames[0].height) as f64) * scale_arcsec(focal_mm, pixel_um) / 3600.0;
    Some(Spread {
        pointings: pts.len(),
        spread_deg: far,
        field_deg: short,
        is_mosaic: frames.len() >= 4 && far > SPREAD_FRACTION * short,
    })
}

pub fn detect(files: &[PathBuf], focal_mm: f64, pixel_um: f64) -> Option<Spread> {
    spread(&read_frames(files, Some(MAX_SAMPLE)), focal_mm, pixel_um)
}

// ---------------------------------------------------------------- valid mask & cropping

/// Pixels with data (non-zero in at least one channel and finite), filling interior holes <= `max_hole`.
pub fn valid_mask_planes(planes: &[&[f32]], width: usize, height: usize, max_hole: usize) -> Vec<bool> {
    let npix = width * height;
    let mut empty = vec![false; npix];
    for i in 0..npix {
        let mut all_zero = true;
        let mut all_finite = true;
        for p in planes {
            let v = p[i];
            if !v.is_finite() {
                all_finite = false;
                break;
            }
            if v != 0.0 {
                all_zero = false;
            }
        }
        empty[i] = !all_finite || all_zero;
    }
    if max_hole > 0 && empty.iter().any(|&e| e) && empty.iter().any(|&e| !e) {
        let (labels, n) = connected_components_4(&empty, width, height);
        if n > 0 {
            let mut sizes = vec![0usize; n + 1];
            for &l in &labels {
                if l > 0 {
                    sizes[l as usize] += 1;
                }
            }
            let mut touches_edge = vec![false; n + 1];
            for x in 0..width {
                touches_edge[labels[x] as usize] = true;
                touches_edge[labels[(height - 1) * width + x] as usize] = true;
            }
            for y in 0..height {
                touches_edge[labels[y * width] as usize] = true;
                touches_edge[labels[y * width + (width - 1)] as usize] = true;
            }
            for (i, &l) in labels.iter().enumerate() {
                let lu = l as usize;
                if lu > 0 && !touches_edge[lu] && sizes[lu] <= max_hole {
                    empty[i] = false;
                }
            }
        }
    }
    empty.into_iter().map(|e| !e).collect()
}

/// Largest axis-aligned all-True rectangle `(y, x, h, w)` via exact histogram stack algorithm.
pub fn largest_rectangle(mask: &[bool], width: usize, height: usize) -> (usize, usize, usize, usize) {
    let mut best = (0usize, 0usize, 0usize, 0usize, 0usize); // (area, y, x, h, w)
    let mut heights = vec![0usize; width];
    let mut stack: Vec<(usize, usize)> = Vec::with_capacity(width + 1);
    for r in 0..height {
        let row = &mask[r * width..(r + 1) * width];
        for c in 0..width {
            heights[c] = if row[c] { heights[c] + 1 } else { 0 };
        }
        stack.clear();
        for c in 0..=width {
            let h = if c < width { heights[c] } else { 0 };
            let mut start = c;
            while let Some(&(s0, h0)) = stack.last() {
                if h0 >= h {
                    stack.pop();
                    let area = h0 * (c - s0);
                    if area > best.0 {
                        best = (area, r + 1 - h0, s0, h0, c - s0);
                    }
                    start = s0;
                } else {
                    break;
                }
            }
            stack.push((start, h));
        }
    }
    (best.1, best.2, best.3, best.4)
}

fn shrink_blocks(mask: &[bool], width: usize, height: usize, max_blocks: usize) -> (Vec<bool>, usize, usize, usize) {
    let f = (width.max(height).div_ceil(max_blocks).max(1))
        .min(width)
        .min(height);
    let wb = width / f;
    let hb = height / f;
    let mut blocks = vec![false; wb * hb];
    for by in 0..hb {
        for bx in 0..wb {
            let mut all = true;
            'blk: for dy in 0..f {
                let row = &mask[(by * f + dy) * width..];
                for dx in 0..f {
                    if !row[bx * f + dx] {
                        all = false;
                        break 'blk;
                    }
                }
            }
            blocks[by * wb + bx] = all;
        }
    }
    (blocks, wb, hb, f)
}

pub fn valid_box(valid: &[bool], width: usize, height: usize, coarse: usize) -> Option<(usize, usize, usize, usize)> {
    let (blocks, wb, hb, f) = shrink_blocks(valid, width, height, coarse);
    let (y, x, h, w) = largest_rectangle(&blocks, wb, hb);
    let (mut x0, mut y0, mut x1, mut y1) = if h == 0 {
        let pos = valid.iter().position(|&v| v)?;
        let py = pos / width;
        let px = pos % width;
        (px, py, px + 1, py + 1)
    } else {
        (x * f, y * f, (x + w) * f, (y + h) * f)
    };
    loop {
        let mut grew = false;
        if y0 > 0 && (x0..x1).all(|xx| valid[(y0 - 1) * width + xx]) {
            y0 -= 1;
            grew = true;
        }
        if y1 < height && (x0..x1).all(|xx| valid[y1 * width + xx]) {
            y1 += 1;
            grew = true;
        }
        if x0 > 0 && (y0..y1).all(|yy| valid[yy * width + (x0 - 1)]) {
            x0 -= 1;
            grew = true;
        }
        if x1 < width && (y0..y1).all(|yy| valid[yy * width + x1]) {
            x1 += 1;
            grew = true;
        }
        if !grew {
            break;
        }
    }
    Some((x0, y0, x1 - x0, y1 - y0))
}

fn rotation_matrix(width: usize, height: usize, angle_deg: f64) -> ([[f64; 2]; 2], [f64; 2], (usize, usize)) {
    let t = angle_deg.to_radians();
    let (c, s) = (t.cos(), t.sin());
    let out_h = ((width as f64 * s).abs() + (height as f64 * c).abs() - 1e-6).ceil().max(1.0) as usize;
    let out_w = ((width as f64 * c).abs() + (height as f64 * s).abs() - 1e-6).ceil().max(1.0) as usize;
    let m = [[c, s], [-s, c]];
    let cy_in = (height as f64 - 1.0) * 0.5;
    let cx_in = (width as f64 - 1.0) * 0.5;
    let cy_out = (out_h as f64 - 1.0) * 0.5;
    let cx_out = (out_w as f64 - 1.0) * 0.5;
    let off = [
        cy_in - (m[0][0] * cy_out + m[0][1] * cx_out),
        cx_in - (m[1][0] * cy_out + m[1][1] * cx_out),
    ];
    (m, off, (out_w, out_h))
}

fn rotate_mask(mask: &[bool], width: usize, height: usize, angle_deg: f64) -> (Vec<bool>, usize, usize) {
    if angle_deg == 0.0 {
        return (mask.to_vec(), width, height);
    }
    let (m, off, (ow, oh)) = rotation_matrix(width, height, angle_deg);
    let mut out = vec![false; ow * oh];
    for r in 0..oh {
        for c in 0..ow {
            let sr = (m[0][0] * r as f64 + m[0][1] * c as f64 + off[0]).round() as isize;
            let sc = (m[1][0] * r as f64 + m[1][1] * c as f64 + off[1]).round() as isize;
            if sr >= 0 && sr < height as isize && sc >= 0 && sc < width as isize {
                out[r * ow + c] = mask[sr as usize * width + sc as usize];
            }
        }
    }
    (out, ow, oh)
}

fn best_angle(valid: &[bool], width: usize, height: usize) -> f64 {
    let area = |m: &[bool], w: usize, h: usize, a: f64| -> usize {
        let (rm, rw, rh) = rotate_mask(m, w, h, a);
        let (_, _, bh, bw) = largest_rectangle(&rm, rw, rh);
        bh * bw
    };
    let (small, sw, sh, _) = shrink_blocks(valid, width, height, SEARCH_BLOCKS);
    let mut coarse: Vec<(f64, usize)> = (-45..45)
        .into_par_iter()
        .map(|a| (a as f64, area(&small, sw, sh, a as f64)))
        .collect();
    coarse.sort_by(|a, b| b.1.cmp(&a.1).then(a.0.abs().total_cmp(&b.0.abs())));
    let top: Vec<f64> = coarse.iter().take(2).map(|x| x.0).collect();

    let (big, bw, bh, _) = shrink_blocks(valid, width, height, REFINE_BLOCKS);
    let mut cands = vec![0.0f64];
    for &a in &top {
        for d in -4..=4 {
            let cand = ((a + d as f64 * 0.25) * 1000.0).round() / 1000.0;
            if !cands.iter().any(|&x| (x - cand).abs() < 1e-6) {
                cands.push(cand);
            }
        }
    }
    let scored: Vec<(f64, usize)> = cands
        .into_par_iter()
        .map(|a| (a, area(&big, bw, bh, a)))
        .collect();
    scored
        .into_iter()
        .max_by(|a, b| a.1.cmp(&b.1).then(b.0.abs().total_cmp(&a.0.abs())))
        .map(|x| x.0)
        .unwrap_or(0.0)
}

#[inline]
fn catmull_rom(t: f64) -> [f64; 4] {
    let t2 = t * t;
    let t3 = t2 * t;
    [
        -0.5 * t3 + t2 - 0.5 * t,
        1.5 * t3 - 2.5 * t2 + 1.0,
        -1.5 * t3 + 2.0 * t2 + 0.5 * t,
        0.5 * t3 - 0.5 * t2,
    ]
}

fn resample_plane(
    plane: &[f32],
    valid: &[bool],
    width: usize,
    height: usize,
    m: [[f64; 2]; 2],
    off: [f64; 2],
    out_w: usize,
    out_h: usize,
) -> Vec<f32> {
    let mut vals: Vec<f32> = plane
        .iter()
        .zip(valid.iter())
        .filter(|(&v, &ok)| ok && v.is_finite())
        .map(|(&v, _)| v)
        .collect();
    if vals.is_empty() {
        return vec![0.0f32; out_w * out_h];
    }
    let vmin = vals.iter().copied().fold(f32::INFINITY, f32::min);
    let vmax = vals.iter().copied().fold(f32::NEG_INFINITY, f32::max);
    let med = median_f32(&mut vals);
    let filled: Vec<f64> = plane
        .iter()
        .zip(valid.iter())
        .map(|(&v, &ok)| if ok && v.is_finite() { v as f64 } else { med as f64 })
        .collect();

    let mut out = vec![0.0f32; out_w * out_h];
    out.par_chunks_mut(out_w).enumerate().for_each(|(r, row)| {
        for c in 0..out_w {
            let sr = m[0][0] * r as f64 + m[0][1] * c as f64 + off[0];
            let sc = m[1][0] * r as f64 + m[1][1] * c as f64 + off[1];
            let r0 = sr.floor() as isize;
            let c0 = sc.floor() as isize;
            let wr = catmull_rom(sr - r0 as f64);
            let wc = catmull_rom(sc - c0 as f64);
            let mut acc = 0.0;
            for j in 0..4isize {
                let ry = (r0 + j - 1).clamp(0, height as isize - 1) as usize;
                let mut racc = 0.0;
                for i in 0..4isize {
                    let cx = (c0 + i - 1).clamp(0, width as isize - 1) as usize;
                    racc += filled[ry * width + cx] * wc[i as usize];
                }
                acc += racc * wr[j as usize];
            }
            row[c] = (acc as f32).clamp(vmin, vmax);
        }
    });
    out
}

fn shift_wcs(hdr: &mut FitsHeader, x0: usize, y0: usize) {
    if let Some(v) = hdr.get_f64("CRPIX1") {
        hdr.set_f64("CRPIX1", v - x0 as f64);
    }
    if let Some(v) = hdr.get_f64("CRPIX2") {
        hdr.set_f64("CRPIX2", v - y0 as f64);
    }
}

fn rotate_wcs(hdr: &mut FitsHeader, m: [[f64; 2]; 2], off: [f64; 2]) {
    let (Some(cx), Some(cy)) = (hdr.get_f64("CRPIX1"), hdr.get_f64("CRPIX2")) else {
        return;
    };
    let a = [[m[1][1], m[1][0]], [m[0][1], m[0][0]]];
    let b = [off[1], off[0]];
    let det = a[0][0] * a[1][1] - a[0][1] * a[1][0];
    if det.abs() < 1e-12 {
        return;
    }
    let rx = cx - 1.0 - b[0];
    let ry = cy - 1.0 - b[1];
    let ncx = (a[1][1] * rx - a[0][1] * ry) / det + 1.0;
    let ncy = (-a[1][0] * rx + a[0][0] * ry) / det + 1.0;
    hdr.set_f64("CRPIX1", ncx);
    hdr.set_f64("CRPIX2", ncy);

    let has_cd = ["CD1_1", "CD1_2", "CD2_1", "CD2_2"]
        .iter()
        .any(|k| hdr.get_f64(k).is_some());
    if has_cd {
        let cd = [
            [hdr.get_f64("CD1_1").unwrap_or(0.0), hdr.get_f64("CD1_2").unwrap_or(0.0)],
            [hdr.get_f64("CD2_1").unwrap_or(0.0), hdr.get_f64("CD2_2").unwrap_or(0.0)],
        ];
        for i in 0..2 {
            for j in 0..2 {
                let v = cd[i][0] * a[0][j] + cd[i][1] * a[1][j];
                hdr.set_f64(format!("CD{}_{}", i + 1, j + 1), v);
            }
        }
    } else {
        let pc = [
            [hdr.get_f64("PC1_1").unwrap_or(1.0), hdr.get_f64("PC1_2").unwrap_or(0.0)],
            [hdr.get_f64("PC2_1").unwrap_or(0.0), hdr.get_f64("PC2_2").unwrap_or(1.0)],
        ];
        hdr.remove("CROTA1");
        hdr.remove("CROTA2");
        for i in 0..2 {
            for j in 0..2 {
                let v = pc[i][0] * a[0][j] + pc[i][1] * a[1][j];
                hdr.set_f64(format!("PC{}_{}", i + 1, j + 1), v);
            }
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub struct CropResult {
    pub x: usize,
    pub y: usize,
    pub w: usize,
    pub h: usize,
    pub angle: f64,
}

pub fn crop_to_data<F: FnMut(&str)>(
    path: &Path,
    full_path: &Path,
    mode: &str,
    mut log: F,
) -> Result<CropResult> {
    if mode != "rotate" && mode != "rect" {
        return Err(StageError::new(format!("unknown mosaic crop mode {mode:?}")));
    }
    let img = read_fits(path)?;
    if img.header.channels != 3 {
        return Err(StageError::new(format!(
            "{}: expected 3-channel RGB FITS for mosaic crop",
            path.display()
        )));
    }
    let w_in = img.header.width;
    let h_in = img.header.height;
    let npix = w_in * h_in;
    let r = &img.data[0..npix];
    let g = &img.data[npix..2 * npix];
    let b = &img.data[2 * npix..3 * npix];

    let valid = valid_mask_planes(&[r, g, b], w_in, h_in, MAX_HOLE);
    let Some((ux, uy, uw, uh)) = valid_box(&valid, w_in, h_in, 400) else {
        return Err(StageError::new(format!(
            "{} has no pixels with data",
            path.display()
        )));
    };
    if uw == w_in && uh == h_in {
        log(&format!(
            "mosaic: {} ({w_in}x{h_in}) has data everywhere; not cropped",
            path.file_name().unwrap_or_default().to_string_lossy()
        ));
        return Ok(CropResult { x: ux, y: uy, w: uw, h: uh, angle: 0.0 });
    }
    let n_valid = valid.iter().filter(|&&v| v).count();
    let mut hdr = img.header.clone();

    let mut turn: Option<(f64, (usize, usize, usize, usize))> = None;
    if mode == "rotate" {
        let mut trimmed = valid.clone();
        for _ in 0..EDGE_TRIM {
            trimmed = binary_erosion_box3(&trimmed, w_in, h_in);
        }
        let a = best_angle(&trimmed, w_in, h_in);
        if a != 0.0 {
            let (rm, rw, rh) = rotate_mask(&trimmed, w_in, h_in, a);
            if let Some(rb) = valid_box(&rm, rw, rh, 400) {
                if (rb.2 * rb.3) as f64 >= MIN_ROTATE_GAIN * (uw * uh) as f64 {
                    turn = Some((a, rb));
                } else {
                    log(&format!(
                        "mosaic: turning the image by {a} deg would keep less than {:.0}% more; cropping upright",
                        100.0 * (MIN_ROTATE_GAIN - 1.0)
                    ));
                }
            }
        }
    }

    let (crop, nr, ng, nb) = if let Some((a, (rx, ry, rw, rh))) = turn {
        let (m, mut off, _) = rotation_matrix(w_in, h_in, a);
        off[0] += m[0][0] * ry as f64 + m[0][1] * rx as f64;
        off[1] += m[1][0] * ry as f64 + m[1][1] * rx as f64;
        let nr = resample_plane(r, &valid, w_in, h_in, m, off, rw, rh);
        let ng = resample_plane(g, &valid, w_in, h_in, m, off, rw, rh);
        let nb = resample_plane(b, &valid, w_in, h_in, m, off, rw, rh);
        rotate_wcs(&mut hdr, m, off);
        hdr.add_history(format!(
            "darkroom: turned {a} deg and cropped to {rw}x{rh} of {w_in}x{h_in} (data everywhere)"
        ));
        (CropResult { x: rx, y: ry, w: rw, h: rh, angle: a }, nr, ng, nb)
    } else {
        shift_wcs(&mut hdr, ux, uy);
        hdr.add_history(format!(
            "darkroom: cropped to x={ux} y={uy} w={uw} h={uh} of {w_in}x{h_in} (data everywhere)"
        ));
        let mut nr = vec![0.0f32; uw * uh];
        let mut ng = vec![0.0f32; uw * uh];
        let mut nb = vec![0.0f32; uw * uh];
        for row in 0..uh {
            let src_off = (uy + row) * w_in + ux;
            let dst_off = row * uw;
            nr[dst_off..dst_off + uw].copy_from_slice(&r[src_off..src_off + uw]);
            ng[dst_off..dst_off + uw].copy_from_slice(&g[src_off..src_off + uw]);
            nb[dst_off..dst_off + uw].copy_from_slice(&b[src_off..src_off + uw]);
        }
        (CropResult { x: ux, y: uy, w: uw, h: uh, angle: 0.0 }, nr, ng, nb)
    };

    crate::wcs::point_at_centre(&mut hdr, crop.w, crop.h);
    let tmp = temp_beside(path);
    write_rgb_f32_fits(&tmp, crop.w, crop.h, &nr, &ng, &nb, Some(&hdr), None, &[])?;
    fs::rename(path, full_path)?;
    if let Err(e) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(StageError::new(format!("cannot replace {}: {e}", path.display())));
    }

    let kept = format!(
        "{:.0}% of the pixels with data, {:.0}% of the canvas",
        100.0 * (crop.w * crop.h) as f64 / n_valid.max(1) as f64,
        100.0 * (crop.w * crop.h) as f64 / (w_in * h_in).max(1) as f64
    );
    if crop.angle != 0.0 {
        log(&format!(
            "mosaic: turned the {w_in}x{h_in} canvas {} deg {} and cropped it to {}x{} ({kept}); uncropped stack kept as {}",
            crop.angle.abs(),
            if crop.angle > 0.0 { "clockwise" } else { "anticlockwise" },
            crop.w,
            crop.h,
            full_path.file_name().unwrap_or_default().to_string_lossy()
        ));
    } else {
        log(&format!(
            "mosaic: cropped {w_in}x{h_in} to {}x{} at x={}, y={} ({kept}); uncropped stack kept as {}",
            crop.w,
            crop.h,
            crop.x,
            crop.y,
            full_path.file_name().unwrap_or_default().to_string_lossy()
        ));
    }
    Ok(crop)
}
