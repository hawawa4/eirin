//! Streaming strip-based stacking orchestrator (cross-platform wgpu GPU + Rayon CPU fallback).
//! Stores calibrated CFA frames in IEEE 754 f16 (2 B/px) for 2x denser RAM/GPU usage and
//! writes zero intermediate FITS files to disk.

use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Instant;

use rayon::prelude::*;

use crate::calib::{debayer_rcd_rows_f16, f16_to_f32, pack_cfa_f16, BayerPattern, CalibrationContext};
use crate::framestore::{FitsFrameSource, FrameStore};
use crate::error::{Result, StageError};
use crate::fits::{decode_pixels, read_fits, read_fits_raw, write_rgb_f32_fits, FitsHeader};
use crate::gpu::GpuStacker;
use crate::register::{
    choose_reference, compute_canvas, compute_wfwhm, register_frame,
    register_frame_with_seed, Canvas, Framing, Homography, RefIndex, Registration,
};
use crate::stars::{
    analyze_cfa_with_count, analyze_lum_with_count, FrameMetrics, QUALITY_STAR_LIMIT,
    REGISTRATION_STAR_LIMIT,
};
use crate::wcs::{self, SubWcs};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Interp {
    Bilinear = 0,
    Bicubic = 1,
}

pub struct StackConfig {
    pub subs: Vec<PathBuf>,
    pub out: PathBuf,
    pub dark: Option<PathBuf>,
    /// Optional list of `(temp_c, path)` master darks from `--dark-library` for per-sub
    /// temperature matching across multi-night sessions. When len <= 1, `dark` is used.
    pub dark_candidates: Vec<(f64, PathBuf)>,
    pub bias: Option<PathBuf>,
    pub flat: Option<PathBuf>,
    pub bayer_override: Option<BayerPattern>,
    pub framing: Framing,
    pub interp: Interp,
    pub keep_fwhm: f64,
    pub keep_round: f64,
    pub keep_bkg: f64,
    pub keep_stars: f64,
    pub sigma_low: f32,
    pub sigma_high: f32,
    pub cc_sigma: f32,
    pub force_cpu: bool,
    pub ram_budget_bytes: usize,
    /// How frames over the RAM budget reach the stacking pass.
    pub overflow: Overflow,
    pub mosaic: bool,
    pub focal: f64,
    pub pixel: f64,
    pub drizzle: usize,
    pub pixfrac: f32,
    /// How each frame is weighted in the mean.
    pub weighting: Weighting,
    /// Width in pixels of the ramp that blends each frame's edges in (0 = off).
    pub feather_px: f32,
    /// Counters another thread can read while the stack runs.
    pub progress: Option<std::sync::Arc<StackProgress>>,
}

/// Frame weights, as Siril's `-weight=` (the formulas are Siril's; each set of weights is then
/// divided by its mean, so the average frame weighs 1).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Weighting {
    /// Every frame weighs the same.
    None,
    /// 1 / (scale^2 * noise^2) per colour: frames with less background noise weigh more.
    Noise,
    /// (1/wFWHM^2 - 1/max^2) / (1/min^2 - 1/max^2): sharper frames weigh more (the worst 0).
    Wfwhm,
    /// ((stars - min) / (max - min))^2: frames with more stars weigh more (the worst 0).
    Nbstars,
}

impl Weighting {
    pub fn parse(s: &str) -> Option<Self> {
        match s.trim().to_ascii_lowercase().as_str() {
            "none" | "" => Some(Self::None),
            "noise" => Some(Self::Noise),
            "wfwhm" => Some(Self::Wfwhm),
            "nbstars" | "stars" => Some(Self::Nbstars),
            _ => None,
        }
    }
}

/// Where a stack is, for progress reports from another thread.
#[derive(Debug, Default)]
pub struct StackProgress {
    /// Subs read, calibrated and measured so far (pass 1).
    pub pass1_done: std::sync::atomic::AtomicUsize,
}

/// One sub's measurements and what the stack did with it.
#[derive(Debug, Clone, serde::Serialize)]
pub struct FrameReport {
    pub file: PathBuf,
    pub registered: bool,
    pub kept: bool,
    /// Why it was left out: "registration", "fwhm", "roundness", "background", "stars".
    pub reasons: Vec<&'static str>,
    pub fwhm: f64,
    pub wfwhm: f64,
    pub roundness: f64,
    pub background: f64,
    pub stars: usize,
    /// Background noise of R, G, B (calibrated CFA units).
    pub noise: [f32; 3],
    /// Weight of R, G, B in the stack (0 when not kept).
    pub weight: [f32; 3],
    /// What the frame was multiplied by to match the reference (green; 0 when not kept).
    pub scale: f32,
    /// Field rotation from the reference frame, in degrees (0 when not registered).
    pub rotation: f64,
    /// Where its centre falls from the reference frame's centre, in pixels.
    pub shift: [f64; 2],
}

/// Where calibrated frames come from during stacking when they do not fit the RAM budget.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Overflow {
    /// Pass 1 writes them to a temporary f16 file next to the output, and stacking reads it
    /// back. Only used when EIRIN_STACK_STACK_OVERFLOW=tempfile.
    TempFile,
    /// No temporary file: stacking reads row windows of the kept subs again and calibrates them
    /// on the fly, a block of rows at a time.
    ReadSubs,
}

impl Overflow {
    /// The faster choice, measured on M31 (1,467 subs, 24 GB of frames) on 10 December 2026:
    /// reading the subs again took 17 to 21 s against 26 s with the temporary file on an
    /// M1 Max, and 23 s against 108 s on a Windows PC. It also writes nothing to disk.
    pub fn for_platform() -> Self {
        Overflow::ReadSubs
    }
}

pub struct StackSummary {
    pub total_subs: usize,
    pub registered: usize,
    pub stacked: usize,
    pub width: usize,
    pub height: usize,
    pub backend: String,
    pub streaming: bool,
    pub mean_rms_px: f64,
    pub pass1_secs: f64,
    pub register_secs: f64,
    pub stack_secs: f64,
    pub total_secs: f64,
    pub frames: Vec<FrameReport>,
}

const GREEN: usize = 1;

/// Limits of the scale measured on the stars: beyond them a frame is all cloud, or mismatched.
const STAR_SCALE_RANGE: (f32, f32) = (0.1, 10.0);

/// The scale and offset per colour (`v * scale + offset`) that put a frame on the reference
/// frame. `star_scale` (`register::star_scale`) is how much fainter the frame's stars are; without
/// it the scale comes from the background's dispersion, as in Siril, which a cloud's gradient
/// inflates: such a frame would be dimmed, look less noisy and weigh up to 3 times the clear ones.
/// As in Siril's `-rgb_equal`, every colour goes to the reference's **green** background
/// and dispersion, so the sky comes out neutral. This matters because the stack is then rescaled
/// by one minimum for all colours: with unequal backgrounds that leaves the weakest colour
/// (blue) close to zero. Mosaics are matched additively (scale 1) so bright-nebula panels do
/// not rescale dark-sky panels; feathering blends the panel edges.
fn channel_normalization(
    ref_med: [f32; 3],
    ref_mad: [f32; 3],
    med: [f32; 3],
    mad: [f32; 3],
    star_scale: Option<f32>,
    mosaic: bool,
) -> ([f32; 3], [f32; 3]) {
    let mut scale = [1.0f32; 3];
    let mut offset = [0.0f32; 3];
    for c in 0..3 {
        if !mosaic {
            // The clamp limits how far a frame may differ from the reference; the equalization
            // of the reference's own colours is applied on top of it.
            let to_ref = match star_scale {
                Some(s) => s.clamp(STAR_SCALE_RANGE.0, STAR_SCALE_RANGE.1),
                None => (ref_mad[c] / mad[c].max(1e-6)).clamp(0.5, 2.0),
            };
            let equalize = if ref_mad[c] > 1e-6 { ref_mad[GREEN] / ref_mad[c] } else { 1.0 };
            scale[c] = to_ref * equalize;
        }
        offset[c] = ref_med[GREEN] - med[c] * scale[c];
    }
    (scale, offset)
}

/// Weights of the kept frames (`kept`) under `mode`, per colour, with mean 1. The min and max
/// of wFWHM and star counts come from `pool` (all registered frames), as in a Siril stack.
/// A frame whose noise could not be measured gets the median weight of the others.
pub fn compute_weights(
    mode: Weighting,
    kept: &[usize],
    pool: &[usize],
    metrics: &[FrameMetrics],
    scales: &[[f32; 3]],
) -> Vec<[f32; 4]> {
    let n = kept.len();
    let mut w = vec![[1.0f64; 3]; n];
    match mode {
        Weighting::None => {}
        Weighting::Noise => {
            for c in 0..3 {
                let mut good = Vec::new();
                for (k, &i) in kept.iter().enumerate() {
                    let sigma = (metrics[i].noise[c] * scales[k][c]) as f64;
                    w[k][c] = if sigma > 0.0 && sigma.is_finite() { 1.0 / (sigma * sigma) } else { f64::NAN };
                    if w[k][c].is_finite() {
                        good.push(w[k][c]);
                    }
                }
                good.sort_by(|a, b| a.total_cmp(b));
                let fill = if good.is_empty() { 1.0 } else { good[good.len() / 2] };
                for wk in w.iter_mut() {
                    if !wk[c].is_finite() {
                        wk[c] = fill;
                    }
                }
            }
        }
        Weighting::Wfwhm => {
            let f: Vec<f64> = pool.iter().map(|&i| metrics[i].wfwhm).filter(|&v| v > 0.0 && v.is_finite()).collect();
            let (fmin, fmax) = f.iter().fold((f64::INFINITY, 0.0f64), |(lo, hi), &v| (lo.min(v), hi.max(v)));
            if f.len() > 1 && fmax > fmin {
                let inv = 1.0 / (1.0 / (fmin * fmin) - 1.0 / (fmax * fmax));
                for (k, &i) in kept.iter().enumerate() {
                    let v = metrics[i].wfwhm;
                    let x = if v > 0.0 && v.is_finite() { (1.0 / (v * v) - 1.0 / (fmax * fmax)) * inv } else { 0.0 };
                    w[k] = [x.max(0.0); 3];
                }
            }
        }
        Weighting::Nbstars => {
            let s: Vec<f64> = pool.iter().map(|&i| metrics[i].quality_star_count as f64).collect();
            let (smin, smax) = s.iter().fold((f64::INFINITY, 0.0f64), |(lo, hi), &v| (lo.min(v), hi.max(v)));
            if s.len() > 1 && smax > smin {
                for (k, &i) in kept.iter().enumerate() {
                    let x = ((metrics[i].quality_star_count as f64 - smin) / (smax - smin)).clamp(0.0, 1.0);
                    w[k] = [x * x; 3];
                }
            }
        }
    }
    // Mean 1 per colour. If every weight is 0 (one frame, or all equally bad), weigh equally.
    for c in 0..3 {
        let mean = w.iter().map(|x| x[c]).sum::<f64>() / n.max(1) as f64;
        for x in w.iter_mut() {
            x[c] = if mean > 0.0 { x[c] / mean } else { 1.0 };
        }
    }
    w.into_iter().map(|x| [x[0] as f32, x[1] as f32, x[2] as f32, 0.0]).collect()
}

#[inline]
fn catmull_rom_weights(t: f32) -> [f32; 4] {
    let t2 = t * t;
    let t3 = t2 * t;
    [
        -0.5 * t3 + t2 - 0.5 * t,
        1.5 * t3 - 2.5 * t2 + 1.0,
        -1.5 * t3 + 2.0 * t2 + 0.5 * t,
        0.5 * t3 - 0.5 * t2,
    ]
}

/// Compute the source CFA row band `[band_y0 .. band_y0 + band_h)` needed to RCD-debayer
/// and bicubic-warp an output strip `[y0 .. y0 + strip_h)` under `h`, padded by ±6 rows.
pub fn source_band_for_strip(
    src_h: usize,
    canvas: Canvas,
    y0: usize,
    strip_h: usize,
    h: &Homography,
) -> (usize, usize) {
    let corners = [
        (canvas.ox as f64, (y0 as f64) + canvas.oy as f64),
        (
            (canvas.width.saturating_sub(1)) as f64 + canvas.ox as f64,
            (y0 as f64) + canvas.oy as f64,
        ),
        (
            canvas.ox as f64,
            (y0 + strip_h.saturating_sub(1)) as f64 + canvas.oy as f64,
        ),
        (
            (canvas.width.saturating_sub(1)) as f64 + canvas.ox as f64,
            (y0 + strip_h.saturating_sub(1)) as f64 + canvas.oy as f64,
        ),
    ];
    let mut y_min = f64::INFINITY;
    let mut y_max = f64::NEG_INFINITY;
    for (rx, ry) in corners {
        if let Some((_, sy)) = h.apply(rx, ry) {
            y_min = y_min.min(sy);
            y_max = y_max.max(sy);
        }
    }
    if !y_min.is_finite() || !y_max.is_finite() {
        return (0, src_h);
    }
    let lo = (y_min.floor() as isize - 6).clamp(0, (src_h - 1) as isize) as usize;
    let hi = (y_max.ceil() as isize + 6).clamp(0, (src_h - 1) as isize) as usize;
    (lo, (hi.saturating_sub(lo)) + 1)
}

/// Source CFA row range `[y0 .. y0 + rows)` needed to Bayer-drizzle an upsampled output strip
/// `[strip_y0 .. strip_y0 + strip_h)` on a `scale`x canvas under `h`.
pub fn source_band_for_strip_scaled(
    src_h: usize,
    canvas: Canvas,
    scale: usize,
    strip_y0: usize,
    strip_h: usize,
    h: &Homography,
) -> (usize, usize) {
    let inv = 1.0 / (scale.max(1) as f64);
    let out_w = canvas.width * scale.max(1);
    let x0 = canvas.ox as f64 + 0.5 * inv - 0.5;
    let x1 = canvas.ox as f64 + (out_w.saturating_sub(1) as f64 + 0.5) * inv - 0.5;
    let y0 = canvas.oy as f64 + (strip_y0 as f64 + 0.5) * inv - 0.5;
    let y1 = canvas.oy as f64 + ((strip_y0 + strip_h.saturating_sub(1)) as f64 + 0.5) * inv - 0.5;
    let mut y_min = f64::INFINITY;
    let mut y_max = f64::NEG_INFINITY;
    for (rx, ry) in [(x0, y0), (x1, y0), (x0, y1), (x1, y1)] {
        if let Some((_, sy)) = h.apply(rx, ry) {
            y_min = y_min.min(sy);
            y_max = y_max.max(sy);
        }
    }
    if !y_min.is_finite() || !y_max.is_finite() {
        return (0, src_h);
    }
    let lo = (y_min.floor() as isize - 3).clamp(0, (src_h - 1) as isize) as usize;
    let hi = (y_max.ceil() as isize + 3).clamp(0, (src_h - 1) as isize) as usize;
    (lo, (hi.saturating_sub(lo)) + 1)
}

#[inline]
fn sample_rgb_band(
    rgb: &[[f32; 3]],
    x: isize,
    y: isize,
    w: usize,
    band_y0: usize,
    band_h: usize,
) -> [f32; 3] {
    let cx = x.clamp(0, (w - 1) as isize) as usize;
    let cy = (y - band_y0 as isize).clamp(0, (band_h - 1) as isize) as usize;
    rgb[cy * w + cx]
}

#[inline]
fn sample_warped_rgb_band(
    rgb: &[[f32; 3]],
    sx: f64,
    sy: f64,
    src_w: usize,
    src_h: usize,
    band_y0: usize,
    band_h: usize,
    interp: Interp,
) -> [f32; 3] {
    let x0 = sx.floor() as isize;
    let y0 = sy.floor() as isize;
    let fx = (sx - x0 as f64) as f32;
    let fy = (sy - y0 as f64) as f32;

    match interp {
        Interp::Bilinear => {
            let x1 = (x0 + 1).min((src_w - 1) as isize);
            let y1 = (y0 + 1).min((src_h - 1) as isize);
            let c00 = sample_rgb_band(rgb, x0, y0, src_w, band_y0, band_h);
            let c10 = sample_rgb_band(rgb, x1, y0, src_w, band_y0, band_h);
            let c01 = sample_rgb_band(rgb, x0, y1, src_w, band_y0, band_h);
            let c11 = sample_rgb_band(rgb, x1, y1, src_w, band_y0, band_h);
            let mut out = [0.0f32; 3];
            for ch in 0..3 {
                let top = c00[ch] * (1.0 - fx) + c10[ch] * fx;
                let bot = c01[ch] * (1.0 - fx) + c11[ch] * fx;
                out[ch] = top * (1.0 - fy) + bot * fy;
            }
            out
        }
        Interp::Bicubic => {
            let wx = catmull_rom_weights(fx);
            let wy = catmull_rom_weights(fy);
            let mut acc = [0.0f32; 3];
            let mut c_min = [f32::INFINITY; 3];
            let mut c_max = [f32::NEG_INFINITY; 3];
            for j in 0..4isize {
                let sy_i = (y0 + j - 1).clamp(0, (src_h - 1) as isize);
                let mut row_acc = [0.0f32; 3];
                for i in 0..4isize {
                    let sx_i = (x0 + i - 1).clamp(0, (src_w - 1) as isize);
                    let s = sample_rgb_band(rgb, sx_i, sy_i, src_w, band_y0, band_h);
                    if (i == 1 || i == 2) && (j == 1 || j == 2) {
                        for ch in 0..3 {
                            c_min[ch] = c_min[ch].min(s[ch]);
                            c_max[ch] = c_max[ch].max(s[ch]);
                        }
                    }
                    let wxi = wx[i as usize];
                    for ch in 0..3 {
                        row_acc[ch] += s[ch] * wxi;
                    }
                }
                let wyj = wy[j as usize];
                for ch in 0..3 {
                    acc[ch] += row_acc[ch] * wyj;
                }
            }
            let mut out = [0.0f32; 3];
            for ch in 0..3 {
                let hi = (c_max[ch] * 1.25).max(c_max[ch]);
                out[ch] = acc[ch].clamp(c_min[ch], hi);
            }
            out
        }
    }
}

#[allow(clippy::too_many_arguments)]
fn cpu_stack_strip(
    frames: &FrameStore,
    src_w: usize,
    src_h: usize,
    bayer: BayerPattern,
    interp: Interp,
    canvas: Canvas,
    y0: usize,
    homographies: &[Homography],
    scales: &[[f32; 3]],
    offsets: &[[f32; 3]],
    weights: &[[f32; 4]],
    sigma_low: f32,
    sigma_high: f32,
    feather_px: f32,
    out_r: &mut [f32],
    out_g: &mut [f32],
    out_b: &mut [f32],
) -> Result<()> {
    let n_frames = frames.len();
    let out_w = canvas.width;
    let strip_h = out_r.len() / out_w;
    let wf = (src_w - 1) as f64;
    let hf = (src_h - 1) as f64;

    let bands: Vec<(usize, usize, Vec<[f32; 3]>)> = (0..n_frames)
        .into_par_iter()
        .map(|f| -> Result<(usize, usize, Vec<[f32; 3]>)> {
            let (by0, bh) = source_band_for_strip(src_h, canvas, y0, strip_h, &homographies[f]);
            let lo = by0.saturating_sub(CFA_MARGIN);
            let hi = (by0 + bh + CFA_MARGIN).min(src_h);
            let rows = frames.read_rows(f, lo, hi - lo)?;
            let rgb = debayer_rcd_rows_f16(&rows, lo, src_w, src_h, by0, bh, bayer);
            Ok((by0, bh, rgb))
        })
        .collect::<Result<Vec<_>>>()?;

    out_r
        .par_chunks_mut(out_w)
        .zip(out_g.par_chunks_mut(out_w))
        .zip(out_b.par_chunks_mut(out_w))
        .enumerate()
        .for_each(|(dy, ((row_r, row_g), row_b))| {
            let ry = (y0 + dy) as f64 + canvas.oy as f64;
            let mut vals_r = Vec::with_capacity(n_frames);
            let mut vals_g = Vec::with_capacity(n_frames);
            let mut vals_b = Vec::with_capacity(n_frames);
            let mut vals_wr = Vec::with_capacity(n_frames);
            let mut vals_wg = Vec::with_capacity(n_frames);
            let mut vals_wb = Vec::with_capacity(n_frames);

            for x in 0..out_w {
                let rx = x as f64 + canvas.ox as f64;
                vals_r.clear();
                vals_g.clear();
                vals_b.clear();
                vals_wr.clear();
                vals_wg.clear();
                vals_wb.clear();

                for f in 0..n_frames {
                    let Some((sx, sy)) = homographies[f].apply(rx, ry) else {
                        continue;
                    };
                    if sx < 0.0 || sy < 0.0 || sx > wf || sy > hf {
                        continue;
                    }
                    let (by0, bh, ref rgb) = bands[f];
                    let c = sample_warped_rgb_band(rgb, sx, sy, src_w, src_h, by0, bh, interp);
                    let fw = if feather_px > 0.0 {
                        let edge_d = sx.min(wf - sx).min(sy.min(hf - sy)) as f32;
                        let t = (edge_d / feather_px).clamp(0.0, 1.0);
                        (t * t * (3.0 - 2.0 * t)).max(1e-3)
                    } else {
                        1.0
                    };
                    vals_r.push(c[0] * scales[f][0] + offsets[f][0]);
                    vals_g.push(c[1] * scales[f][1] + offsets[f][1]);
                    vals_b.push(c[2] * scales[f][2] + offsets[f][2]);
                    vals_wr.push(weights[f][0] * fw);
                    vals_wg.push(weights[f][1] * fw);
                    vals_wb.push(weights[f][2] * fw);
                }

                row_r[x] = winsorized_weighted_mean(&vals_r, &vals_wr, sigma_low, sigma_high);
                row_g[x] = winsorized_weighted_mean(&vals_g, &vals_wg, sigma_low, sigma_high);
                row_b[x] = winsorized_weighted_mean(&vals_b, &vals_wb, sigma_low, sigma_high);
            }
        });
    Ok(())
}

/// Source rows read above and below each band (see `gpu::CFA_MARGIN`).
const CFA_MARGIN: usize = 8;

fn winsorized_weighted_mean(vals: &[f32], weights: &[f32], sigma_low: f32, sigma_high: f32) -> f32 {
    let n = vals.len();
    if n == 0 {
        return 0.0;
    }
    if n <= 2 {
        let mut ws = 0.0f32;
        let mut vs = 0.0f32;
        for (&v, &w) in vals.iter().zip(weights.iter()) {
            vs += v * w;
            ws += w;
        }
        return if ws > 0.0 { vs / ws } else { 0.0 };
    }
    let inv_n = 1.0 / n as f32;
    let mut center = 0.0f32;
    let mut m2 = 0.0f32;
    for (k, &v) in vals.iter().enumerate() {
        let d = v - center;
        center += d / (k + 1) as f32;
        m2 += d * (v - center);
    }
    let mut sigma = (m2 * inv_n).max(0.0).sqrt();
    for _ in 0..10 {
        if sigma < 1e-7 {
            break;
        }
        let lo = center - 1.5 * sigma;
        let hi = center + 1.5 * sigma;
        let mut nc = 0.0f32;
        let mut nm2 = 0.0f32;
        for (k, &v) in vals.iter().enumerate() {
            let vc = v.clamp(lo, hi);
            let d = vc - nc;
            nc += d / (k + 1) as f32;
            nm2 += d * (vc - nc);
        }
        let ns = 1.134 * (nm2 * inv_n).max(0.0).sqrt();
        let conv = (ns - sigma).abs() <= 1e-5 * sigma.max(1e-6);
        center = nc;
        sigma = ns;
        if conv {
            break;
        }
    }
    if sigma < 1e-7 {
        return center;
    }
    let lo = center - sigma_low * sigma;
    let hi = center + sigma_high * sigma;
    let mut ws = 0.0f32;
    let mut vs = 0.0f32;
    for (&v, &w) in vals.iter().zip(weights.iter()) {
        if v >= lo && v <= hi {
            vs += v * w;
            ws += w;
        }
    }
    if ws > 0.0 { vs / ws } else { center }
}

#[allow(clippy::too_many_arguments)]
fn cpu_drizzle_strip(
    frames: &FrameStore,
    src_w: usize,
    src_h: usize,
    bayer: BayerPattern,
    scale: usize,
    pixfrac: f32,
    canvas: Canvas,
    y0: usize,
    homographies: &[Homography],
    scales: &[[f32; 3]],
    offsets: &[[f32; 3]],
    weights: &[[f32; 4]],
    sigma_low: f32,
    sigma_high: f32,
    out_r: &mut [f32],
    out_g: &mut [f32],
    out_b: &mut [f32],
) -> Result<()> {
    let n_frames = frames.len();
    let out_w = canvas.width * scale;
    let strip_h = out_r.len() / out_w;
    let inv_scale = 1.0_f64 / (scale as f64);
    let h_out = 0.5 * inv_scale;
    let h_drop = 0.5 * (pixfrac as f64);
    let reach = h_out + h_drop;

    let windows: Vec<(usize, usize, Vec<u16>)> = (0..n_frames)
        .into_par_iter()
        .map(|f| -> Result<(usize, usize, Vec<u16>)> {
            let (wy0, wrows) = source_band_for_strip_scaled(src_h, canvas, scale, y0, strip_h, &homographies[f]);
            let rows = frames.read_rows(f, wy0, wrows)?;
            Ok((wy0, wrows, rows))
        })
        .collect::<Result<Vec<_>>>()?;

    out_r
        .par_chunks_mut(out_w)
        .zip(out_g.par_chunks_mut(out_w))
        .zip(out_b.par_chunks_mut(out_w))
        .enumerate()
        .for_each(|(dy, ((row_r, row_g), row_b))| {
            let ry = canvas.oy as f64 + ((y0 + dy) as f64 + 0.5) * inv_scale - 0.5;
            let mut vr = Vec::with_capacity(n_frames);
            let mut wr = Vec::with_capacity(n_frames);
            let mut vg = Vec::with_capacity(n_frames);
            let mut wg = Vec::with_capacity(n_frames);
            let mut vb = Vec::with_capacity(n_frames);
            let mut wb = Vec::with_capacity(n_frames);

            for x in 0..out_w {
                let rx = canvas.ox as f64 + (x as f64 + 0.5) * inv_scale - 0.5;
                vr.clear(); wr.clear();
                vg.clear(); wg.clear();
                vb.clear(); wb.clear();

                for f in 0..n_frames {
                    let Some((sx, sy)) = homographies[f].apply(rx, ry) else {
                        continue;
                    };
                    if sx < -reach || sy < -reach || sx > (src_w - 1) as f64 + reach || sy > (src_h - 1) as f64 + reach {
                        continue;
                    }
                    let ix_min = (sx - reach + 1.0).floor().max(0.0) as isize;
                    let ix_max = (sx + reach).floor().min((src_w - 1) as f64) as isize;
                    let iy_min = (sy - reach + 1.0).floor().max(0.0) as isize;
                    let iy_max = (sy + reach).floor().min((src_h - 1) as f64) as isize;

                    let (wy0, wrows, ref cfa) = windows[f];
                    let mut sv = [0.0f32; 3];
                    let mut sw = [0.0f32; 3];
                    for iy in iy_min..=iy_max {
                        let oy = (sy + h_out).min(iy as f64 + h_drop) - (sy - h_out).max(iy as f64 - h_drop);
                        if oy <= 0.0 {
                            continue;
                        }
                        let ly = (iy - wy0 as isize).clamp(0, (wrows - 1) as isize) as usize;
                        for ix in ix_min..=ix_max {
                            let ox = (sx + h_out).min(ix as f64 + h_drop) - (sx - h_out).max(ix as f64 - h_drop);
                            if ox <= 0.0 {
                                continue;
                            }
                            let area = (ox * oy) as f32;
                            let raw = f16_to_f32(cfa[ly * src_w + ix as usize]);
                            let col = bayer.color(ix as usize, iy as usize) as usize;
                            let val = raw * scales[f][col] + offsets[f][col];
                            sv[col] += val * area;
                            sw[col] += area;
                        }
                    }
                    if sw[0] > 0.0 {
                        vr.push(sv[0] / sw[0]);
                        wr.push(weights[f][0] * sw[0]);
                    }
                    if sw[1] > 0.0 {
                        vg.push(sv[1] / sw[1]);
                        wg.push(weights[f][1] * sw[1]);
                    }
                    if sw[2] > 0.0 {
                        vb.push(sv[2] / sw[2]);
                        wb.push(weights[f][2] * sw[2]);
                    }
                }

                row_r[x] = winsorized_weighted_mean(&vr, &wr, sigma_low, sigma_high);
                row_g[x] = winsorized_weighted_mean(&vg, &wg, sigma_low, sigma_high);
                row_b[x] = winsorized_weighted_mean(&vb, &wb, sigma_low, sigma_high);
            }
        });
    Ok(())
}

fn fallback_dark_index(dark: Option<&Path>, candidates: &[(f64, PathBuf)]) -> usize {
    // The library is recursive. Different nights can have identically named masters.
    dark.and_then(|selected| candidates.iter().position(|(_, path)| path == selected))
        .unwrap_or(0)
}

pub fn run_stack<F: FnMut(&str)>(cfg: &StackConfig, mut log: F) -> Result<StackSummary> {
    let t_total = Instant::now();
    if cfg.subs.is_empty() {
        return Err(StageError::new("no subs provided"));
    }

    let first = read_fits(&cfg.subs[0])?;
    let w = first.header.width;
    let h = first.header.height;
    if first.header.channels != 1 {
        return Err(StageError::new(format!(
            "{}: expected 2D raw CFA light frame, got {} channels",
            cfg.subs[0].display(),
            first.header.channels
        )));
    }
    let bayer = cfg
        .bayer_override
        .or_else(|| first.header.get_str("BAYERPAT").and_then(BayerPattern::parse))
        .ok_or_else(|| {
            StageError::new(format!(
                "{}: missing or unsupported BAYERPAT header (expected RGGB/GRBG/GBRG/BGGR)",
                cfg.subs[0].display()
            ))
        })?;
    let ref_header: FitsHeader = first.header.clone();

    let bias_data = match &cfg.bias {
        Some(p) => Some(read_fits(p)?.data),
        None => None,
    };
    let flat_data = match &cfg.flat {
        Some(p) => Some(read_fits(p)?.data),
        None => None,
    };
    // Support per-sub temperature master dark matching when multiple darks exist in dark_library.
    let (calibs, dark_temps): (Vec<Arc<CalibrationContext>>, Vec<f64>) =
        if cfg.dark_candidates.len() > 1 {
            let mut cs = Vec::with_capacity(cfg.dark_candidates.len());
            let mut ts = Vec::with_capacity(cfg.dark_candidates.len());
            for (temp_c, dp) in &cfg.dark_candidates {
                let d_data = Some(read_fits(dp)?.data);
                let c = CalibrationContext::new(
                    w,
                    h,
                    bayer,
                    d_data,
                    bias_data.clone(),
                    flat_data.clone(),
                    cfg.cc_sigma,
                )?;
                cs.push(Arc::new(c));
                ts.push(*temp_c);
            }
            log(&format!(
                "stack: {} subs, {w}x{h} {:?}, per-sub dark matching across {} master darks ({})",
                cfg.subs.len(),
                bayer,
                cs.len(),
                ts.iter()
                    .map(|t| format!("{t:.1}C"))
                    .collect::<Vec<_>>()
                    .join(", ")
            ));
            (cs, ts)
        } else {
            let dark_data = match &cfg.dark {
                Some(p) => Some(read_fits(p)?.data),
                None => None,
            };
            let calib =
                CalibrationContext::new(w, h, bayer, dark_data, bias_data, flat_data, cfg.cc_sigma)?;
            log(&format!(
                "stack: {} subs, {w}x{h} {:?}, {} hot/cold dark pixels flagged",
                cfg.subs.len(),
                bayer,
                calib.bad_pixels.len()
            ));
            (vec![Arc::new(calib)], Vec::new())
        };

    // A sub without CCD-TEMP gets the dark that `dark = "auto"` chose for the whole session
    // (nearest to the subs' median temperature), not simply the coldest one.
    let fallback_idx = if calibs.len() > 1 {
        fallback_dark_index(cfg.dark.as_deref(), &cfg.dark_candidates)
    } else {
        0
    };
    let pick_calib_idx = |hdr: &FitsHeader| -> usize {
        if calibs.len() <= 1 {
            return 0;
        }
        let Some(t) = hdr.get_f64("CCD-TEMP") else {
            return fallback_idx;
        };
        let mut best_i = 0usize;
        let mut best_d = f64::INFINITY;
        for (i, &dt) in dark_temps.iter().enumerate() {
            let d = (dt - t).abs();
            if d < best_d {
                best_d = d;
                best_i = i;
            }
        }
        best_i
    };

    // Decide whether all calibrated f16 CFA frames fit in RAM budget (2 B/px). When they do
    // not, `cfg.overflow` says whether Pass 1 writes them to a temporary file or the stacking
    // pass reads and calibrates the kept subs again (see [`Overflow`]).
    let per_frame_bytes = w * h * 2;
    let total_cfa_bytes = per_frame_bytes.saturating_mul(cfg.subs.len());
    let cache_in_ram = total_cfa_bytes <= cfg.ram_budget_bytes;
    // Leave room for row read-ahead and GPU staging when the full session cannot fit.
    let ram_slots = if cache_in_ram {
        cfg.subs.len()
    } else if cfg.overflow == Overflow::ReadSubs {
        (cfg.ram_budget_bytes / 2) / per_frame_bytes
    } else {
        0
    };
    let cache_dir = cfg
        .out
        .parent()
        .map(|p| p.to_path_buf())
        .unwrap_or_else(|| PathBuf::from("."));
    let disk_store = if !cache_in_ram && cfg.overflow == Overflow::TempFile {
        Some(FrameStore::new(cfg.subs.len(), w, h, false, &cache_dir)?)
    } else {
        None
    };
    let disk_ref = disk_store.as_ref();

    // Pass 1 for one sub. By default it decodes, calibrates, measures and packs the frame in
    // blocks of rows (`pass1_blocks`), which keeps the data in the CPU cache. EIRIN_STACK_PASS1=whole
    // runs the same steps over the whole frame in turn, which gives the same numbers.
    let whole_frame = std::env::var("EIRIN_STACK_PASS1").is_ok_and(|v| v.trim() == "whole");
    let count_limit = if cfg.keep_stars < 100.0 || cfg.weighting == Weighting::Nbstars {
        QUALITY_STAR_LIMIT
    } else {
        REGISTRATION_STAR_LIMIT
    };
    let process_sub = |path: &PathBuf,
                       raw_buf: &mut Vec<u8>,
                       data_buf: &mut Vec<f32>,
                       lum_buf: &mut Vec<f32>,
                       want_packed: bool|
     -> Result<(FrameMetrics, Option<Vec<u16>>, FitsFrameSource)> {
        let hdr = crate::profile::time(&crate::profile::P1_READ, || read_fits_raw(path, raw_buf))?;
        if hdr.width != w || hdr.height != h || hdr.channels != 1 {
            return Err(StageError::new(format!(
                "{}: frame size {}x{}x{} does not match {}x{}x1",
                path.display(),
                hdr.width,
                hdr.height,
                hdr.channels,
                w,
                h
            )));
        }
        let c_idx = pick_calib_idx(&hdr);
        let src = FitsFrameSource {
            path: path.clone(),
            data_offset: hdr.data_offset,
            bitpix: hdr.bitpix,
            bscale: hdr.bscale,
            bzero: hdr.bzero,
            calib_idx: c_idx,
        };
        let calib = &calibs[c_idx];
        if whole_frame {
            data_buf.resize(w * h, 0.0);
            crate::profile::time(&crate::profile::P1_DECODE, || decode_pixels(raw_buf, hdr.bitpix, hdr.bscale, hdr.bzero, data_buf, path))?;
            crate::profile::time(&crate::profile::P1_CALIB, || calib.calibrate_cfa(data_buf));
            let mut m = crate::profile::time(&crate::profile::P1_STARS, || {
                analyze_cfa_with_count(data_buf, w, h, bayer, REGISTRATION_STAR_LIMIT, count_limit, lum_buf)
            });
            m.noise = crate::noise::cfa_noise(data_buf, w, h, bayer);
            m.sky = SubWcs::from_header(&hdr);
            let packed = if want_packed { Some(crate::profile::time(&crate::profile::P1_PACK, || pack_cfa_f16(data_buf))) } else { None };
            if let Some(p) = &cfg.progress {
                p.pass1_done.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
            }
            return Ok((m, packed, src));
        }
        let mut packed = if want_packed { Some(vec![0u16; w * h]) } else { None };
        let (med, mad, noise) = crate::profile::time(&crate::profile::P1_BLOCKS, || {
            pass1_blocks(raw_buf, &hdr, path, calib, bayer, data_buf, lum_buf, packed.as_deref_mut())
        })?;
        let mut m = crate::profile::time(&crate::profile::P1_STARS, || {
            analyze_lum_with_count(lum_buf, w / 2, h / 2, med, mad, REGISTRATION_STAR_LIMIT, count_limit)
        });
        m.noise = noise;
        m.sky = SubWcs::from_header(&hdr);
        if let Some(p) = &cfg.progress {
            p.pass1_done.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
        }
        Ok((m, packed, src))
    };

    // Pass 1: parallel read + calibrate + star detection (+ f16 CFA cache when in RAM).
    // Each Rayon worker reuses its own (raw_u8, cfa_f32, lum_f32) scratch buffers across
    // frames to avoid tens of GB of per-frame mmap/page-fault churn.
    // When spilling to a TempFile, funnel writes through one dedicated I/O thread (bounded
    // queue of 16 frames) so Rayon workers don't contend on filesystem extent locks.
    let t_p1 = Instant::now();
    let pass1: Vec<Result<(FrameMetrics, Option<Vec<u16>>, FitsFrameSource)>> =
        if let Some(st) = disk_ref {
            let (tx, rx) = std::sync::mpsc::sync_channel::<(usize, Vec<u16>)>(16);
            std::thread::scope(|scope| {
                let writer = scope.spawn(move || -> Result<()> {
                    while let Ok((slot, packed)) = rx.recv() {
                        crate::profile::time(&crate::profile::P1_SPILL, || st.put_shared(slot, &packed))?;
                    }
                    Ok(())
                });
                let res: Vec<Result<(FrameMetrics, Option<Vec<u16>>, FitsFrameSource)>> = cfg
                    .subs
                    .par_iter()
                    .enumerate()
                    .map_init(
                        || (Vec::<u8>::new(), Vec::<f32>::new(), Vec::<f32>::new()),
                        |(raw_buf, data_buf, lum_buf), (slot, path)| {
                            let (m, packed, src) = process_sub(path, raw_buf, data_buf, lum_buf, true)?;
                            let packed = packed.expect("process_sub packs when asked");
                            tx.send((slot, packed)).map_err(|_| {
                                StageError::new("stack cache writer thread terminated unexpectedly")
                            })?;
                            Ok((m, None, src))
                        },
                    )
                    .collect();
                drop(tx);
                let write_res = writer.join().unwrap_or_else(|_| {
                    Err(StageError::new("stack cache writer thread panicked"))
                });
                if let Err(e) = write_res {
                    return vec![Err(e)];
                }
                res
            })
        } else {
            cfg.subs
                .par_iter()
                .enumerate()
                .map_init(
                    || (Vec::<u8>::new(), Vec::<f32>::new(), Vec::<f32>::new()),
                    |(raw_buf, data_buf, lum_buf), (slot, path)| {
                        process_sub(path, raw_buf, data_buf, lum_buf, slot < ram_slots)
                    },
                )
                .collect()
        };

    let mut metrics = Vec::with_capacity(cfg.subs.len());
    let mut store = if let Some(st) = disk_store {
        for res in pass1 {
            let (m, _c, _src) = res?;
            metrics.push(m);
        }
        st
    } else if cache_in_ram {
        let mut st = FrameStore::new(cfg.subs.len(), w, h, true, &cache_dir)?;
        for (slot, res) in pass1.into_iter().enumerate() {
            let (m, c, _src) = res?;
            metrics.push(m);
            if let Some(c) = c {
                st.put(slot, c)?;
            }
        }
        st
    } else {
        let mut sources = Vec::with_capacity(cfg.subs.len());
        let mut packed = Vec::with_capacity(ram_slots);
        for (slot, res) in pass1.into_iter().enumerate() {
            let (m, frame, src) = res?;
            metrics.push(m);
            sources.push(src);
            if let Some(frame) = frame {
                packed.push((slot, frame));
            }
        }
        let mut st = FrameStore::new_fits_direct_multi(sources, w, h, calibs.clone());
        for (slot, frame) in packed {
            st.put(slot, frame)?;
        }
        st
    };
    compute_wfwhm(&mut metrics);
    let pass1_secs = t_p1.elapsed().as_secs_f64();
    log(&format!(
        "pass 1 (read+calibrate+stars): {:.2}s ({})",
        pass1_secs,
        if cache_in_ram {
            format!("cached {:.2} GB f16 CFA in RAM", total_cfa_bytes as f64 / 1e9)
        } else if cfg.overflow == Overflow::TempFile {
            format!(
                "{:.2} GB f16 CFA over the {:.0} GB RAM budget: cached on disk in {}",
                total_cfa_bytes as f64 / 1e9,
                cfg.ram_budget_bytes as f64 / 1e9,
                cache_dir.display()
            )
        } else {
            format!(
                "{:.2} GB f16 CFA over the {:.0} GB RAM budget: cached {ram_slots} subs, rereading uncached subs without a temporary file",
                total_cfa_bytes as f64 / 1e9,
                cfg.ram_budget_bytes as f64 / 1e9,
            )
        }
    ));

    // Pass 2: registration against best reference frame (or per-frame WCS plate solve for mosaics)
    let t_reg = Instant::now();
    let ref_idx_num = choose_reference(&metrics);
    let mut mosaic_wcs: Option<crate::color::TanWcs> = None;

    let regs: Vec<Option<Registration>> = if cfg.mosaic {
        let frames_pts = crate::mosaic::read_frames(&cfg.subs, None);
        if frames_pts.is_empty() {
            return Err(StageError::new(
                "mosaic: subs have no RA/DEC headers; cannot plate-solve mosaic frames",
            ));
        }
        let pts: Vec<(f64, f64)> = frames_pts.iter().map(|f| (f.ra, f.dec)).collect();
        let (cra, cdec) = crate::mosaic::mean_pointing(&pts);
        let scale_deg = crate::mosaic::scale_arcsec(cfg.focal, cfg.pixel) / 3600.0;
        let frame_rad = 0.5 * (w as f64).hypot(h as f64) * scale_deg;
        let max_sep = pts
            .iter()
            .map(|&(r, d)| crate::mosaic::separation_deg(r, d, cra, cdec))
            .fold(0.0f64, f64::max);
        let total_rad = (max_sep + frame_rad + 0.5).clamp(1.0, 20.0);
        log(&format!(
            "mosaic: fetching Gaia XP catalogue (center RA {cra:.3}, Dec {cdec:+.3}, radius {total_rad:.2} deg)"
        ));
        let store = crate::gaia_xp::Store::new(None);
        store.ensure(cra, cdec, total_rad, &mut log)?;
        let cat = store.query_disc(cra, cdec, total_rad)?;

        // Unified tangent-plane WCS centered at mosaic mean pointing (north up, east left)
        let ref_wcs = crate::color::TanWcs {
            crval1: cra,
            crval2: cdec,
            crpix1: (w as f64) * 0.5 + 0.5,
            crpix2: (h as f64) * 0.5 + 0.5,
            cd: [[-scale_deg, 0.0], [0.0, scale_deg]],
        };
        mosaic_wcs = Some(ref_wcs);

        let wf = (w - 1) as f64;
        let hf = (h - 1) as f64;
        let sample_pts = [
            (0.0, 0.0), (wf, 0.0), (0.0, hf), (wf, hf),
            (wf * 0.5, 0.0), (wf * 0.5, hf), (0.0, hf * 0.5), (wf, hf * 0.5),
            (wf * 0.5, hf * 0.5),
        ];

        cfg.subs
            .par_iter()
            .enumerate()
            .map(|(i, path)| {
                let hdr = crate::fits::read_header(path).ok()?;
                let ra0 = hdr.get_f64("RA")?;
                let dec0 = hdr.get_f64("DEC")?;
                let xy: Vec<(f64, f64)> = metrics[i].stars.iter().map(|s| (s.x, s.y)).collect();
                let (fwcs, inliers, rms_px) =
                    crate::color::plate_solve(&xy, &cat, ra0, dec0, w, h, cfg.focal, cfg.pixel)
                        .ok()?;
                let mut pairs = Vec::with_capacity(sample_pts.len());
                for &(sx, sy) in &sample_pts {
                    let (ra, dec) = fwcs.pixel_to_sky(sx, sy);
                    let (rx, ry) = ref_wcs.sky_to_pixel(ra, dec)?;
                    pairs.push((rx, ry, sx, sy));
                }
                let ref_to_src = crate::register::fit_homography(&pairs)?;
                let src_to_ref = ref_to_src.invert()?;
                Some(Registration {
                    ref_to_src,
                    src_to_ref,
                    inliers,
                    rms_px,
                })
            })
            .collect()
    } else {
        let ref_index = RefIndex::new(&metrics[ref_idx_num].stars);
        // Register anchor frames (every 16th) in parallel first, then register all remaining
        // frames in parallel seeded by their nearest anchor's homography (fast-path skips
        // 11,480-triangle hashing for ~95%+ of frames while keeping exact 3-pass refinement).
        const ANCHOR_STRIDE: usize = 16;
        let anchor_indices: Vec<usize> = (0..metrics.len()).step_by(ANCHOR_STRIDE).collect();
        let anchors: Vec<Option<Registration>> = anchor_indices
            .par_iter()
            .map(|&i| {
                if i == ref_idx_num {
                    Some(Registration {
                        ref_to_src: Homography::identity(),
                        src_to_ref: Homography::identity(),
                        inliers: metrics[i].nbstars,
                        rms_px: 0.0,
                    })
                } else {
                    register_frame(&ref_index, &metrics[i].stars)
                }
            })
            .collect();

        metrics
            .par_iter()
            .enumerate()
            .map(|(i, m)| {
                if i == ref_idx_num {
                    Some(Registration {
                        ref_to_src: Homography::identity(),
                        src_to_ref: Homography::identity(),
                        inliers: m.nbstars,
                        rms_px: 0.0,
                    })
                } else if i % ANCHOR_STRIDE == 0 {
                    anchors[i / ANCHOR_STRIDE].clone()
                } else {
                    let a_idx = i / ANCHOR_STRIDE;
                    let seed = anchors
                        .get(a_idx)
                        .and_then(|r| r.as_ref().map(|reg| &reg.ref_to_src))
                        .or_else(|| {
                            anchors
                                .get(a_idx + 1)
                                .and_then(|r| r.as_ref().map(|reg| &reg.ref_to_src))
                        });
                    register_frame_with_seed(&ref_index, &m.stars, seed)
                }
            })
            .collect()
    };

    let reg_indices: Vec<usize> = regs
        .iter()
        .enumerate()
        .filter_map(|(i, r)| r.as_ref().map(|_| i))
        .collect();
    if reg_indices.is_empty() {
        return Err(StageError::new("no frames could be registered"));
    }
    // The reference always "registers" to itself, so one registered frame out of many means
    // nothing matched it: stacking it alone would quietly give a one-frame result.
    if cfg.subs.len() > 1 && reg_indices.len() < 2 {
        return Err(StageError::new(format!(
            "only the reference frame registered (of {} subs; reference #{} has {} stars): cloud, \
             trailing or a defocused session? Check the subs",
            cfg.subs.len(),
            ref_idx_num,
            metrics[ref_idx_num].nbstars
        )));
    }
    if reg_indices.len() * 2 < cfg.subs.len() {
        log(&format!(
            "WARNING: only {} of {} subs registered; look at the subs before trusting this stack",
            reg_indices.len(),
            cfg.subs.len()
        ));
    }

    let cuts = crate::register::quality_cuts(
        &reg_indices,
        &metrics,
        cfg.keep_fwhm,
        cfg.keep_round,
        cfg.keep_bkg,
        cfg.keep_stars,
    );
    let kept_indices: Vec<usize> = reg_indices
        .iter()
        .copied()
        .filter(|&i| cuts.reasons(&metrics[i]).is_empty())
        .collect();
    if kept_indices.is_empty() {
        return Err(StageError::new(
            "all registered frames were rejected by quality filters",
        ));
    }

    let mean_rms_px = kept_indices
        .iter()
        .map(|&i| regs[i].as_ref().unwrap().rms_px)
        .sum::<f64>()
        / kept_indices.len() as f64;
    let register_secs = t_reg.elapsed().as_secs_f64();
    log(&format!(
        "register: {}/{} registered, {} kept (ref #{}, mean RMS {:.3} px) in {:.2}s",
        reg_indices.len(),
        cfg.subs.len(),
        kept_indices.len(),
        ref_idx_num,
        mean_rms_px,
        register_secs
    ));

    let kept_regs: Vec<&Registration> = kept_indices
        .iter()
        .map(|&i| regs[i].as_ref().unwrap())
        .collect();
    let canvas = compute_canvas(w, h, &kept_regs, cfg.framing);
    log(&format!(
        "canvas: {}x{} (offset {}, {}) framing {:?}",
        canvas.width, canvas.height, canvas.ox, canvas.oy, cfg.framing
    ));

    // Per-channel normalization onto the reference frame, then weights (`compute_weights`).
    let ref_med = metrics[ref_idx_num].rgb_median;
    let ref_mad = metrics[ref_idx_num].rgb_mad;
    let feather_px: f32 = cfg.feather_px.max(0.0);
    let mut homographies = Vec::with_capacity(kept_indices.len());
    let mut scales = Vec::with_capacity(kept_indices.len());
    let mut offsets = Vec::with_capacity(kept_indices.len());
    let mut unscaled = 0usize;
    for &i in &kept_indices {
        let reg = regs[i].as_ref().unwrap();
        homographies.push(reg.ref_to_src);
        let m = &metrics[i];
        let stars = if i == ref_idx_num {
            Some(1.0)
        } else {
            crate::register::star_scale(&metrics[ref_idx_num].stars, &m.stars, &reg.ref_to_src)
        };
        unscaled += usize::from(stars.is_none());
        let (sc, of) = channel_normalization(ref_med, ref_mad, m.rgb_median, m.rgb_mad, stars, cfg.mosaic);
        scales.push(sc);
        offsets.push(of);
    }
    if unscaled > 0 && !cfg.mosaic {
        log(&format!("scale: {unscaled} subs share too few stars with the reference; scaled by their background"));
    }
    let weights = compute_weights(cfg.weighting, &kept_indices, &reg_indices, &metrics, &scales);
    log(&format!("weights: {:?}, R {} / G {} / B {} (min..max)", cfg.weighting,
        weight_range(&weights, 0), weight_range(&weights, 1), weight_range(&weights, 2)));

    let (cx, cy) = ((w - 1) as f64 / 2.0, (h - 1) as f64 / 2.0);
    let mut frames: Vec<FrameReport> = cfg
        .subs
        .iter()
        .zip(metrics.iter())
        .enumerate()
        .map(|(i, (path, m))| {
            let registered = regs[i].is_some();
            FrameReport {
                file: path.clone(),
                registered,
                kept: false,
                reasons: if registered { cuts.reasons(m) } else { vec!["registration"] },
                fwhm: m.fwhm,
                wfwhm: m.wfwhm,
                roundness: m.roundness,
                background: m.bkg,
                stars: m.quality_star_count,
                noise: m.noise,
                weight: [0.0; 3],
                scale: 0.0,
                rotation: regs[i].as_ref().map_or(0.0, |r| r.src_to_ref.rotation_deg()),
                shift: regs[i]
                    .as_ref()
                    .and_then(|r| r.src_to_ref.apply(cx, cy))
                    .map_or([0.0; 2], |(x, y)| [x - cx, y - cy]),
            }
        })
        .collect();
    for (k, &i) in kept_indices.iter().enumerate() {
        frames[i].kept = true;
        frames[i].weight = [weights[k][0], weights[k][1], weights[k][2]];
        frames[i].scale = scales[k][GREEN];
    }

    // Keep only the selected frames (frees the RAM held by the others)
    store.keep(&kept_indices);
    // Read-ahead for the disk cache: a quarter of the RAM budget, at most 4 GB.
    store.set_read_budget((cfg.ram_budget_bytes as u64 / 4).min(4_000_000_000));

    // Pass 3: GPU (wgpu) or Rayon CPU strip stacking
    let t_stack = Instant::now();
    let gpu = if cfg.force_cpu {
        None
    } else {
        match GpuStacker::try_new() {
            Ok(g) => Some(g),
            Err(e) => {
                log(&format!("stack: GPU unavailable ({e}); falling back to Rayon CPU"));
                None
            }
        }
    };

    let drizzle = cfg.drizzle.max(1);
    let out_w = canvas.width * drizzle;
    let out_h = canvas.height * drizzle;
    if drizzle > 1 {
        log(&format!(
            "stack: {drizzle}x CFA Bayer Drizzle (pixfrac {:.2}, output {out_w}x{out_h})",
            cfg.pixfrac
        ));
    }

    let (backend, mut out_r, mut out_g, mut out_b) = if let Some(gpu) = gpu {
        let label = gpu.label();
        log(&format!("stack: {label} backend"));
        let (r, g, b) = if drizzle > 1 {
            gpu.stack_all_strips_drizzle(
                &store,
                w,
                h,
                bayer,
                drizzle,
                cfg.pixfrac,
                canvas,
                &homographies,
                &scales,
                &offsets,
                &weights,
                cfg.sigma_low,
                cfg.sigma_high,
            )?
        } else {
            gpu.stack_all_strips(
                &store,
                w,
                h,
                bayer,
                cfg.interp,
                canvas,
                &homographies,
                &scales,
                &offsets,
                &weights,
                cfg.sigma_low,
                cfg.sigma_high,
                feather_px,
                &mut log,
            )?
        };
        (label, r, g, b)
    } else {
        log("stack: Rayon CPU backend");
        let npix = out_w * out_h;
        let mut r = vec![0.0f32; npix];
        let mut g = vec![0.0f32; npix];
        let mut b = vec![0.0f32; npix];
        if drizzle > 1 {
            let strip_h_max = 64usize.min(out_h);
            let mut y0 = 0usize;
            while y0 < out_h {
                let sh = strip_h_max.min(out_h - y0);
                let off = y0 * out_w;
                let len = sh * out_w;
                cpu_drizzle_strip(
                    &store,
                    w,
                    h,
                    bayer,
                    drizzle,
                    cfg.pixfrac,
                    canvas,
                    y0,
                    &homographies,
                    &scales,
                    &offsets,
                    &weights,
                    cfg.sigma_low,
                    cfg.sigma_high,
                    &mut r[off..off + len],
                    &mut g[off..off + len],
                    &mut b[off..off + len],
                )?;
                y0 += sh;
            }
        } else {
            // Strip height so the debayered bands of all frames for one strip (12 B/px) stay
            // within about 2 GB; field rotation makes the bands taller than the strip.
            let mut strip_h_max = 128usize.min(canvas.height);
            let band_bytes = |sh: usize| -> usize {
                homographies
                    .iter()
                    .map(|hm| source_band_for_strip(h, canvas, canvas.height / 2, sh, hm).1 * w * 12)
                    .sum()
            };
            while strip_h_max > 8 && band_bytes(strip_h_max) > (2usize << 30) {
                strip_h_max /= 2;
            }
            let mut y0 = 0usize;
            while y0 < canvas.height {
                let sh = strip_h_max.min(canvas.height - y0);
                let off = y0 * canvas.width;
                let len = sh * canvas.width;
                cpu_stack_strip(
                    &store,
                    w,
                    h,
                    bayer,
                    cfg.interp,
                    canvas,
                    y0,
                    &homographies,
                    &scales,
                    &offsets,
                    &weights,
                    cfg.sigma_low,
                    cfg.sigma_high,
                    feather_px,
                    &mut r[off..off + len],
                    &mut g[off..off + len],
                    &mut b[off..off + len],
                )?;
                y0 += sh;
            }
        }
        ("Rayon CPU".to_string(), r, g, b)
    };

    // Output normalization matching Siril `-output_norm`: rescale [min, max] of populated
    // pixels into [0, 1] so downstream BGE / SPCC / stretch see the exact same dynamic range.
    let out_npix = out_w * out_h;
    let (min_val, max_val) = (0..out_npix)
        .into_par_iter()
        .map(|i| {
            let (r, g, b) = (out_r[i], out_g[i], out_b[i]);
            if r == 0.0 && g == 0.0 && b == 0.0 {
                (f32::INFINITY, f32::NEG_INFINITY)
            } else {
                (r.min(g).min(b), r.max(g).max(b))
            }
        })
        .reduce(
            || (f32::INFINITY, f32::NEG_INFINITY),
            |(a_lo, a_hi), (b_lo, b_hi)| (a_lo.min(b_lo), a_hi.max(b_hi)),
        );
    if min_val.is_finite() && max_val.is_finite() && max_val > min_val {
        let inv = 1.0 / (max_val - min_val);
        out_r
            .par_iter_mut()
            .zip(out_g.par_iter_mut())
            .zip(out_b.par_iter_mut())
            .for_each(|((r, g), b)| {
                if *r == 0.0 && *g == 0.0 && *b == 0.0 {
                    return;
                }
                *r = ((*r - min_val) * inv).clamp(0.0, 1.0);
                *g = ((*g - min_val) * inv).clamp(0.0, 1.0);
                *b = ((*b - min_val) * inv).clamp(0.0, 1.0);
            });
    } else {
        out_r.par_iter_mut().for_each(|v| *v = v.clamp(0.0, 1.0));
        out_g.par_iter_mut().for_each(|v| *v = v.clamp(0.0, 1.0));
        out_b.par_iter_mut().for_each(|v| *v = v.clamp(0.0, 1.0));
    }

    let stack_secs = t_stack.elapsed().as_secs_f64();
    log(&format!("stack phase done in {:.2}s", stack_secs));
    crate::profile::report(|m| log(m));

    let mut out_hdr = ref_header.clone();
    if drizzle > 1 {
        let df = drizzle as f64;
        out_hdr.set_f64("DRIZZLE", df);
        if let Some(xp) = out_hdr.get_f64("XPIXSZ") {
            out_hdr.set_f64("XPIXSZ", xp / df);
        }
        if let Some(yp) = out_hdr.get_f64("YPIXSZ") {
            out_hdr.set_f64("YPIXSZ", yp / df);
        }
    }
    if let Some(mwcs) = mosaic_wcs {
        let df = drizzle as f64;
        let on_canvas = crate::color::TanWcs {
            crpix1: (mwcs.crpix1 - canvas.ox as f64 - 0.5) * df + 0.5,
            crpix2: (mwcs.crpix2 - canvas.oy as f64 - 0.5) * df + 0.5,
            cd: mwcs.cd.map(|row| row.map(|v| v / df)),
            ..mwcs
        };
        wcs::set(&mut out_hdr, &on_canvas, out_w, out_h);
    } else {
        // The first sub's solution is for its own pixels, not the canvas'. Take the reference
        // sub's, else that of the best registered sub that has one.
        wcs::clear(&mut out_hdr);
        let rms = |i: usize| regs[i].as_ref().map_or(f64::INFINITY, |r| r.rms_px);
        let solved = kept_indices
            .iter()
            .copied()
            .filter(|&i| metrics[i].sky.is_some())
            .min_by(|&a, &b| (a != ref_idx_num).cmp(&(b != ref_idx_num)).then(rms(a).total_cmp(&rms(b))));
        let solution = solved.and_then(|i| {
            wcs::on_canvas(metrics[i].sky.as_ref()?, regs[i].as_ref()?, w, h, &canvas, drizzle)
        });
        if let (Some(i), Some(solution)) = (solved, solution) {
            wcs::set(&mut out_hdr, &solution, out_w, out_h);
            log(&format!("position: from the plate solution of sub #{i}, centre RA {:.4}, Dec {:+.4}", solution.crval1, solution.crval2));
        }
    }

    let method_str = if drizzle > 1 {
        format!("{drizzle}x CFA Bayer Drizzle pixfrac={:.2}", cfg.pixfrac)
    } else {
        "2-pass RCD".to_string()
    };
    write_rgb_f32_fits(
        &cfg.out,
        out_w,
        out_h,
        &out_r,
        &out_g,
        &out_b,
        Some(&out_hdr),
        Some(kept_indices.len()),
        &[format!(
            "eirin-stack stack ({backend}, {} of {} frames, {method_str}, Winsorized)",
            kept_indices.len(),
            cfg.subs.len()
        )],
    )?;

    let total_secs = t_total.elapsed().as_secs_f64();
    Ok(StackSummary {
        total_subs: cfg.subs.len(),
        registered: reg_indices.len(),
        stacked: kept_indices.len(),
        width: out_w,
        height: out_h,
        backend,
        streaming: !cache_in_ram,
        mean_rms_px,
        pass1_secs,
        register_secs,
        stack_secs,
        total_secs,
        frames,
    })
}

fn weight_range(w: &[[f32; 4]], c: usize) -> String {
    let (lo, hi) = w.iter().fold((f32::INFINITY, 0.0f32), |(lo, hi), x| (lo.min(x[c]), hi.max(x[c])));
    format!("{lo:.2}..{hi:.2}")
}

/// Rows of a sub that `pass1_blocks` handles at a time: 32 rows of a 3840-pixel frame, with
/// the margins, are about 0.6 MB of f32, which stays in the CPU cache.
const PASS1_BLOCK_ROWS: usize = 32;

/// Pass 1 work on one sub whose pixel bytes are in `raw`, one block of rows at a time: decode,
/// calibrate, sample the colour statistics, bin the 2x2 luminance into `lum` and pack to f16
/// into `packed`. Doing all of it while a block is in the CPU cache moves far less data through
/// memory than whole-frame passes, which limit pass 1 on a PC with DDR4. The numbers are the
/// same as `decode_pixels`, `calibrate_cfa`, `cfa_channel_stats` and `pack_cfa_f16` on the
/// whole frame. Returns the per-colour median, MAD and background noise (`noise::cfa_noise`).
#[allow(clippy::too_many_arguments)]
pub(crate) fn pass1_blocks(
    raw: &[u8],
    hdr: &crate::fits::FitsHeader,
    path: &std::path::Path,
    calib: &crate::calib::CalibrationContext,
    bayer: BayerPattern,
    block: &mut Vec<f32>,
    lum: &mut Vec<f32>,
    mut packed: Option<&mut [u16]>,
) -> Result<([f32; 3], [f32; 3], [f32; 3])> {
    use crate::calib::{cfa_stats_step, channel_stats_from_samples, pack_cfa_f16_into};
    let mut noise = crate::noise::CfaNoise::default();
    let (w, h) = (hdr.width, hdr.height);
    let eb = (hdr.bitpix.unsigned_abs() / 8) as usize;
    let (hw, hh) = (w / 2, h / 2);
    lum.resize(hw * hh, 0.0);
    let step = cfa_stats_step(w, h);
    let est = (w / step + 1) * (h / step + 1);
    let mut chans = [Vec::with_capacity(est), Vec::with_capacity(est * 2), Vec::with_capacity(est)];
    let mut y0 = 0;
    while y0 < h {
        let rows = PASS1_BLOCK_ROWS.min(h - y0);
        // Bad-pixel repair reads 2 rows above and below, so calibrate a margin too.
        let src_y0 = y0.saturating_sub(2);
        let src_y1 = (y0 + rows + 2).min(h);
        let src_rows = src_y1 - src_y0;
        block.resize(src_rows * w, 0.0);
        crate::fits::decode_pixels(
            &raw[src_y0 * w * eb..src_y1 * w * eb],
            hdr.bitpix,
            hdr.bscale,
            hdr.bzero,
            block,
            path,
        )?;
        calib.calibrate_cfa_rows(block, src_y0, src_rows, y0, rows);
        let v0 = (y0 - src_y0) * w;
        let valid = &block[v0..v0 + rows * w];

        // The pixels that `cfa_channel_stats` samples: rows k*step and k*step + 1, columns
        // j*step and j*step + 1.
        for r in 0..rows {
            let y = y0 + r;
            if y % step > 1 {
                continue;
            }
            let row = &valid[r * w..(r + 1) * w];
            let c0 = bayer.color(0, y) as usize;
            let c1 = bayer.color(1, y) as usize;
            for x in (0..w).step_by(step) {
                let v = row[x];
                if v.is_finite() {
                    chans[c0].push(v);
                }
                if x + 1 < w {
                    let v = row[x + 1];
                    if v.is_finite() {
                        chans[c1].push(v);
                    }
                }
            }
        }

        for r in 0..rows {
            let y = y0 + r;
            if crate::noise::CfaNoise::wants_row(y) {
                noise.add_row(&valid[r * w..(r + 1) * w], bayer.color(0, y) as usize, bayer.color(1, y) as usize);
            }
        }

        // 2x2 luminance for the row pairs that lie in this block (blocks start on even rows).
        let mut by = y0 / 2;
        while by < hh && 2 * by + 1 < y0 + rows {
            let r = 2 * by - y0;
            let row0 = &valid[r * w..(r + 1) * w];
            let row1 = &valid[(r + 1) * w..(r + 2) * w];
            let out = &mut lum[by * hw..(by + 1) * hw];
            for bx in 0..hw {
                let x = bx * 2;
                out[bx] = 0.25 * (row0[x] + row0[x + 1] + row1[x] + row1[x + 1]);
            }
            by += 1;
        }

        if let Some(p) = packed.as_deref_mut() {
            crate::profile::time(&crate::profile::P1_PACK, || {
                pack_cfa_f16_into(valid, &mut p[y0 * w..(y0 + rows) * w])
            });
        }
        y0 += rows;
    }
    let (med, mad) = channel_stats_from_samples(&mut chans);
    Ok((med, mad, noise.finish()))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn missing_temperature_uses_the_selected_master_even_with_duplicate_names() {
        let candidates = [
            (10.0, PathBuf::from("cold/master.fit")),
            (20.0, PathBuf::from("warm/master.fit")),
        ];
        assert_eq!(fallback_dark_index(Some(&candidates[1].1), &candidates), 1);
    }

    fn synthetic_frames(n: usize, w: usize, h: usize) -> Vec<Vec<u16>> {
        (0..n)
            .map(|f| {
                let mut cfa = vec![0.05f32; w * h];
                for y in 0..h {
                    for x in 0..w {
                        let mut v = 0.05 + 0.001 * f as f32 + 0.0002 * ((x * 7 + y * 13) % 11) as f32;
                        for &(sx, sy) in &[(32.0f32, 40.0f32), (90.0, 150.0), (20.0, 170.0)] {
                            let (dx, dy) = (x as f32 - sx, y as f32 - sy);
                            v += 0.4 * (-(dx * dx + dy * dy) / 6.0).exp();
                        }
                        cfa[y * w + x] = v;
                    }
                }
                pack_cfa_f16(&cfa)
            })
            .collect()
    }

    /// Small rotations and shifts, so each strip needs only part of each frame.
    fn turned(n: usize, w: usize, h: usize) -> Vec<Homography> {
        (0..n)
            .map(|f| {
                let a = 0.01 * f as f64;
                let (c, s) = (a.cos(), a.sin());
                let (cx, cy) = (w as f64 / 2.0, h as f64 / 2.0);
                Homography {
                    m: [c, -s, cx - c * cx + s * cy + 0.3 * f as f64, s, c, cy - s * cx - c * cy - 0.2 * f as f64, 0.0, 0.0, 1.0],
                }
            })
            .collect()
    }

    fn cpu_stack(store: &FrameStore, w: usize, h: usize, canvas: Canvas, homs: &[Homography], strip: usize) -> Vec<f32> {
        let n = store.len();
        let (scales, offsets, weights) = (vec![[1.0f32; 3]; n], vec![[0.0f32; 3]; n], vec![[1.0f32; 4]; n]);
        let npix = canvas.width * canvas.height;
        let (mut r, mut g, mut b) = (vec![0.0f32; npix], vec![0.0f32; npix], vec![0.0f32; npix]);
        let mut y0 = 0;
        while y0 < canvas.height {
            let sh = strip.min(canvas.height - y0);
            let (o, l) = (y0 * canvas.width, sh * canvas.width);
            cpu_stack_strip(
                store, w, h, BayerPattern::Grbg, Interp::Bicubic, canvas, y0, homs, &scales, &offsets,
                &weights, 3.0, 3.0, 0.0, &mut r[o..o + l], &mut g[o..o + l], &mut b[o..o + l],
            )
            .unwrap();
            y0 += sh;
        }
        [r, g, b].concat()
    }

    fn store_of(frames: &[Vec<u16>], w: usize, h: usize, in_ram: bool, dir: &std::path::Path) -> FrameStore {
        let mut st = FrameStore::new(frames.len(), w, h, in_ram, dir).unwrap();
        for (i, f) in frames.iter().enumerate() {
            st.put(i, f.clone()).unwrap();
        }
        st
    }

    #[test]
    fn row_windows_match_the_whole_frame_ram_and_disk() {
        let (w, h, n) = (128usize, 200usize, 6usize);
        let frames = synthetic_frames(n, w, h);
        let homs = turned(n, w, h);
        let canvas = Canvas { ox: 4, oy: 6, width: w - 12, height: h - 16 };
        let dir = std::env::temp_dir().join(format!("darkroom-fs-test-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let ram = store_of(&frames, w, h, true, &dir);
        let disk = store_of(&frames, w, h, false, &dir);
        // one strip covering the canvas reads (nearly) whole frames: the reference
        let whole = cpu_stack(&ram, w, h, canvas, &homs, canvas.height);
        let ram_strips = cpu_stack(&ram, w, h, canvas, &homs, 16);
        let disk_strips = cpu_stack(&disk, w, h, canvas, &homs, 16);
        assert_eq!(whole, ram_strips, "16-row strips differ from one strip");
        assert_eq!(ram_strips, disk_strips, "disk cache differs from RAM");
        drop(disk);
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 0, "disk cache file left behind");
        std::fs::remove_dir_all(&dir).ok();
    }

    #[test]
    fn keep_selects_and_orders_frames() {
        let (w, h) = (16usize, 8usize);
        let frames: Vec<Vec<u16>> = (0..4).map(|i| vec![i as u16; w * h]).collect();
        let dir = std::env::temp_dir();
        for in_ram in [true, false] {
            let mut st = store_of(&frames, w, h, in_ram, &dir);
            st.keep(&[3, 1]);
            assert_eq!(st.len(), 2);
            assert_eq!(st.read_rows(0, 2, 3).unwrap(), vec![3u16; w * 3]);
            assert_eq!(st.read_rows(1, 0, 1).unwrap(), vec![1u16; w]);
            assert!(st.read_rows(0, 6, 3).is_err());
        }
    }

    #[test]
    fn disk_read_ahead_returns_the_same_rows_in_any_order() {
        let (w, h) = (16usize, 40usize);
        // Every pixel distinct: frame * 10000 + row * 100 + column
        let frames: Vec<Vec<u16>> =
            (0..3).map(|f| (0..w * h).map(|i| (f * 10000 + (i / w) * 100 + i % w) as u16).collect()).collect();
        let dir = std::env::temp_dir().join(format!("darkroom-readahead-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let mut st = store_of(&frames, w, h, false, &dir);
        st.keep(&[2, 0]);
        // 5 rows of read-ahead per frame: small enough to refill often, in both directions
        st.set_read_budget((2 * w * 2 * 5) as u64);
        let want = |f: usize, y0: usize, rows: usize| frames[f][y0 * w..(y0 + rows) * w].to_vec();
        for &(y0, rows) in &[(0, 3), (2, 3), (4, 2), (9, 7), (30, 10), (35, 5), (12, 4), (10, 3), (0, 40), (1, 1)] {
            assert_eq!(st.read_rows(0, y0, rows).unwrap(), want(2, y0, rows), "rows {y0}+{rows}");
            assert_eq!(st.read_rows(1, y0, rows).unwrap(), want(0, y0, rows), "rows {y0}+{rows}");
        }
        assert!(st.read_rows(0, 38, 3).is_err());
        drop(st);
        std::fs::remove_dir_all(&dir).ok();
    }

    #[test]
    fn wgpu_and_cpu_stack_match_on_synthetic_frames() {
        let (w, h, n) = (128usize, 200usize, 6usize);
        let frames = synthetic_frames(n, w, h);
        let homs = turned(n, w, h);
        let canvas = Canvas { ox: 4, oy: 6, width: w - 12, height: h - 16 };
        let dir = std::env::temp_dir();
        let store = store_of(&frames, w, h, true, &dir);
        let cpu = cpu_stack(&store, w, h, canvas, &homs, 16);
        if let Ok(gpu) = GpuStacker::try_new() {
            let (scales, offsets, weights) = (vec![[1.0f32; 3]; n], vec![[0.0f32; 3]; n], vec![[1.0f32; 4]; n]);
            let (gr, gg, gb) = gpu
                .stack_all_strips(
                    &store, w, h, BayerPattern::Grbg, Interp::Bicubic, canvas, &homs, &scales,
                    &offsets, &weights, 3.0, 3.0, 0.0, &mut |_| {},
                )
                .unwrap();
            let g = [gr, gg, gb].concat();
            // GPU stores warped strip_all in f16 (8 B/px) for 2x bandwidth and taller strips,
            // so 99.9%+ of pixels agree to < 1e-4 (f16 ULP), while a tiny number of pixels on
            // steep 6-frame star edges can cross the 3-sigma clip boundary by 1 f16 ULP.
            let mut diffs: Vec<f32> = cpu.iter().zip(&g).map(|(a, b)| (a - b).abs()).collect();
            diffs.sort_by(|a, b| a.total_cmp(b));
            let p999 = diffs[(diffs.len() * 999) / 1000];
            let mean_diff: f32 = diffs.iter().sum::<f32>() / diffs.len() as f32;
            // WGSL leaves pack2x16float's rounding to the driver: AMD (RADV) does not round to
            // nearest, which moves values by up to one f16 step (2.4e-4 at 0.5) and the mean
            // by about half a step at the sky level (~1.5e-5 at 0.05). Measured on an RX 9070 XT:
            // p99.9 1.5e-4, mean 2.3e-5.
            assert!(p999 < 2.5e-4, "wgpu vs CPU p99.9 diff = {p999}");
            assert!(mean_diff < 3e-5, "wgpu vs CPU mean diff = {mean_diff}");
            assert!(g.iter().any(|&v| v > 0.2), "GPU stack lost the stars");
        }
    }

    #[test]
    fn shared_cfa_rotates_across_groups_and_retries_with_staging() {
        let Ok(mut gpu) = GpuStacker::try_new() else {
            return;
        };
        if !gpu.supports_shared_cfa() {
            return;
        }

        let (w, h, n) = (128, 540, 5);
        let frames = synthetic_frames(n, w, h);
        let homs = turned(n, w, h);
        let canvas = Canvas { ox: 4, oy: 6, width: w - 12, height: 512 };
        let store = store_of(&frames, w, h, true, &std::env::temp_dir());
        let scales = vec![[1.0; 3]; n];
        let offsets = vec![[0.0; 3]; n];
        let weights = vec![[1.0f32; 4]; n];
        // Five groups per strip make the next strip start on the other slot.
        gpu.test_cfa_group_cap = Some(40_000);
        let run = |gpu: &GpuStacker, request_shared| {
            let mut messages = Vec::new();
            let (r, g, b) = gpu.stack_with_upload(
                &store, w, h, BayerPattern::Grbg, Interp::Bicubic, canvas,
                &homs, &scales, &offsets, &weights, 3.0, 3.0, 0.0, request_shared,
                &mut |message| messages.push(message.to_owned()),
            ).unwrap();
            let pixels = r.into_iter().chain(g).chain(b).map(f32::to_bits).collect::<Vec<_>>();
            (pixels, messages)
        };

        let (staged, messages) = run(&gpu, false);
        assert!(messages.iter().any(|m| m.contains("staged CFA uploads (10 groups across 2 strips)")), "{messages:?}");
        let (shared, messages) = run(&gpu, true);
        assert!(messages.iter().any(|m| m.contains("shared CFA uploads (10 groups across 2 strips)")), "{messages:?}");
        assert!(!messages.iter().any(|m| m.contains("retrying")), "{messages:?}");
        assert!(shared == staged, "shared and staged pixels differ");

        gpu.test_fail_shared_upload = Some(7);
        let (retried, messages) = run(&gpu, true);
        assert!(messages.iter().any(|m| m.contains("injected shared upload failure") && m.contains("retrying")), "{messages:?}");
        assert!(messages.iter().any(|m| m.contains("staged CFA uploads (10 groups across 2 strips)")), "{messages:?}");
        assert!(retried == staged, "staged retry pixels differ");
        // A missing source is independent of the upload method.
        gpu.test_fail_shared_upload = None;
        let missing = FrameStore::new(n, w, h, true, &std::env::temp_dir()).unwrap();
        let mut messages = Vec::new();
        let error = gpu.stack_with_upload(
            &missing, w, h, BayerPattern::Grbg, Interp::Bicubic, canvas,
            &homs, &scales, &offsets, &weights, 3.0, 3.0, 0.0, true,
            &mut |message| messages.push(message.to_owned()),
        ).unwrap_err();
        assert!(error.to_string().contains("frame was dropped"), "{error}");
        assert!(!messages.iter().any(|m| m.contains("retrying") || m.contains("staged CFA")), "{messages:?}");
        println!("verified 10 shared groups across 2 strips and staged retry after the seventh upload failed");
    }

    #[test]
    fn wgpu_and_cpu_drizzle_match_on_synthetic_frames() {
        let (w, h, n) = (96usize, 128usize, 16usize);
        let frames = synthetic_frames(n, w, h);
        // Dithered sub-pixel shifts + small rotations so every Bayer channel has dense 2x coverage
        let homs: Vec<Homography> = (0..n)
            .map(|f| {
                let a = 0.004 * f as f64;
                let (c, s) = (a.cos(), a.sin());
                let (cx, cy) = (w as f64 / 2.0, h as f64 / 2.0);
                let dx = ((f % 4) as f64) * 0.5 - 0.75;
                let dy = ((f / 4) as f64) * 0.5 - 0.75;
                Homography {
                    m: [c, -s, cx - c * cx + s * cy + dx, s, c, cy - s * cx - c * cy + dy, 0.0, 0.0, 1.0],
                }
            })
            .collect();
        let canvas = Canvas { ox: 4, oy: 6, width: w - 12, height: h - 16 };
        let scale = 2usize;
        let pixfrac = 0.8f32;
        let out_w = canvas.width * scale;
        let out_h = canvas.height * scale;
        let npix = out_w * out_h;
        let dir = std::env::temp_dir();
        let store = store_of(&frames, w, h, true, &dir);
        let (scales, offsets, weights) = (vec![[1.0f32; 3]; n], vec![[0.0f32; 3]; n], vec![[1.0f32; 4]; n]);

        let (mut cr, mut cg, mut cb) = (vec![0.0f32; npix], vec![0.0f32; npix], vec![0.0f32; npix]);
        let mut y0 = 0;
        while y0 < out_h {
            let sh = 32.min(out_h - y0);
            let (o, l) = (y0 * out_w, sh * out_w);
            cpu_drizzle_strip(
                &store, w, h, BayerPattern::Grbg, scale, pixfrac, canvas, y0, &homs, &scales,
                &offsets, &weights, 3.0, 3.0, &mut cr[o..o + l], &mut cg[o..o + l], &mut cb[o..o + l],
            )
            .unwrap();
            y0 += sh;
        }
        let cpu = [cr, cg, cb].concat();
        assert!(cpu.iter().any(|&v| v > 0.2), "CPU drizzle lost the stars");

        if let Ok(gpu) = GpuStacker::try_new() {
            let (gr, gg, gb) = gpu
                .stack_all_strips_drizzle(
                    &store, w, h, BayerPattern::Grbg, scale, pixfrac, canvas, &homs, &scales,
                    &offsets, &weights, 3.0, 3.0,
                )
                .unwrap();
            let g = [gr, gg, gb].concat();
            let mut diffs: Vec<f32> = cpu.iter().zip(&g).map(|(a, b)| (a - b).abs()).collect();
            diffs.sort_by(|a, b| a.total_cmp(b));
            let p999 = diffs[(diffs.len() * 999) / 1000];
            let mean_diff: f32 = diffs.iter().sum::<f32>() / diffs.len() as f32;
            assert!(p999 < 2e-4, "wgpu vs CPU drizzle p99.9 diff = {p999}");
            assert!(mean_diff < 2e-5, "wgpu vs CPU drizzle mean diff = {mean_diff}");
            assert!(g.iter().any(|&v| v > 0.2), "GPU drizzle lost the stars");
        }
    }

    fn metrics_with(wfwhm: f64, stars: usize, noise: f32) -> FrameMetrics {
        FrameMetrics {
            stars: Vec::new(),
            nbstars: stars.min(200),
            quality_star_count: stars,
            fwhm: wfwhm,
            wfwhm,
            roundness: 0.9,
            bkg: 0.01,
            rgb_median: [0.01; 3],
            rgb_mad: [0.001; 3],
            noise: [noise; 3],
            sky: None,
        }
    }

    #[test]
    fn normalization_equalizes_every_colour_to_the_reference_green() {
        let (ref_med, ref_mad) = ([22000.0, 18000.0, 14000.0], [300.0, 200.0, 160.0]);
        let (med, mad) = ([33000.0, 27000.0, 21000.0], [450.0, 300.0, 240.0]);
        for mosaic in [false, true] {
            let (scale, offset) = channel_normalization(ref_med, ref_mad, med, mad, None, mosaic);
            for c in 0..3 {
                let background = med[c] * scale[c] + offset[c];
                assert!((background - 18000.0).abs() < 0.1, "colour {c}: {background}");
                let dispersion = if mosaic { mad[c] } else { 200.0 };
                assert!((mad[c] * scale[c] - dispersion).abs() < 0.01, "colour {c}");
            }
        }
    }

    #[test]
    fn clouds_make_a_frame_weigh_less_not_more() {
        // The same stars at half the brightness behind a cloud, whose gradient doubles the
        // background's dispersion, with the same noise per pixel.
        let star = |i: usize, phot| crate::stars::Star {
            x: 40.0 * i as f64, y: 25.0 * (i % 7) as f64, flux: phot, phot, fwhm: 3.0, roundness: 0.9,
        };
        let clear: Vec<_> = (0..20).map(|i| star(i, 1.0 + i as f64)).collect();
        let cloudy: Vec<_> = (0..20).map(|i| star(i, 0.5 * (1.0 + i as f64))).collect();
        let same = crate::register::Homography::identity();
        let s = crate::register::star_scale(&clear, &cloudy, &same).unwrap();
        assert!((s - 2.0).abs() < 1e-5, "{s}");
        assert_eq!(crate::register::star_scale(&clear, &cloudy[..5], &same), None);

        let m = vec![metrics_with(3.0, 100, 0.01), metrics_with(3.0, 100, 0.01)];
        let (med, mad, wide) = ([0.01; 3], [0.001; 3], [0.002; 3]);
        let weights = |star_scale| {
            let (clear, _) = channel_normalization(med, mad, med, mad, Some(1.0), false);
            let (cloudy, _) = channel_normalization(med, mad, med, wide, star_scale, false);
            compute_weights(Weighting::Noise, &[0, 1], &[0, 1], &m, &[clear, cloudy])
        };
        let w = weights(Some(s));
        assert!((w[0][0] / w[1][0] - 4.0).abs() < 1e-4, "{w:?}");
        // By the background it was the other way round.
        let w = weights(None);
        assert!((w[1][0] / w[0][0] - 4.0).abs() < 1e-4, "{w:?}");
    }

    #[test]
    fn noise_weights_follow_one_over_scaled_noise_squared() {
        let m = vec![metrics_with(3.0, 100, 0.01), metrics_with(3.0, 100, 0.02), metrics_with(3.0, 100, 0.01)];
        let idx = [0usize, 1, 2];
        let scales = vec![[1.0f32; 3]; 3];
        let w = compute_weights(Weighting::Noise, &idx, &idx, &m, &scales);
        // 1/0.01^2 : 1/0.02^2 = 4 : 1, mean 1 -> 4/3, 1/3, 4/3.
        for c in 0..3 {
            assert!((w[0][c] - 4.0 / 3.0).abs() < 1e-5);
            assert!((w[1][c] - 1.0 / 3.0).abs() < 1e-5);
        }
        // A frame scaled up by normalization carries more noise: scale 2 = noise doubled.
        let scales = vec![[1.0f32; 3], [1.0; 3], [2.0; 3]];
        let w = compute_weights(Weighting::Noise, &idx, &idx, &m, &scales);
        assert!((w[0][0] / w[2][0] - 4.0).abs() < 1e-4);
        // An unmeasured frame takes the median weight of the others.
        let m2 = vec![metrics_with(3.0, 100, 0.01), metrics_with(3.0, 100, 0.0), metrics_with(3.0, 100, 0.02)];
        let w = compute_weights(Weighting::Noise, &idx, &idx, &m2, &vec![[1.0f32; 3]; 3]);
        assert!(w.iter().all(|x| x[0].is_finite() && x[0] > 0.0));
    }

    #[test]
    fn wfwhm_and_star_weights_use_siril_formulas() {
        let m = vec![metrics_with(2.0, 400, 0.01), metrics_with(4.0, 100, 0.01), metrics_with(3.0, 250, 0.01)];
        let idx = [0usize, 1, 2];
        let scales = vec![[1.0f32; 3]; 3];
        let w = compute_weights(Weighting::Wfwhm, &idx, &idx, &m, &scales);
        // Raw: 1, 0, (1/9 - 1/16)/(1/4 - 1/16) = 0.2593; mean 0.4198.
        let raw = [1.0f64, 0.0, (1.0 / 9.0 - 1.0 / 16.0) / (0.25 - 1.0 / 16.0)];
        let mean = raw.iter().sum::<f64>() / 3.0;
        for k in 0..3 {
            assert!((w[k][1] as f64 - raw[k] / mean).abs() < 1e-5, "wfwhm {k}");
        }
        let w = compute_weights(Weighting::Nbstars, &idx, &idx, &m, &scales);
        let raw = [1.0f64, 0.0, 0.25];
        let mean = raw.iter().sum::<f64>() / 3.0;
        for k in 0..3 {
            assert!((w[k][2] as f64 - raw[k] / mean).abs() < 1e-5, "nbstars {k}");
        }
        // Min and max come from the pool, not only the kept frames.
        let w = compute_weights(Weighting::Wfwhm, &[0, 2], &idx, &m, &scales);
        assert!(w[1][0] > 0.0 && w[0][0] > w[1][0]);
        // No spread: equal weights.
        let same = vec![metrics_with(3.0, 100, 0.01); 3];
        let w = compute_weights(Weighting::Wfwhm, &idx, &idx, &same, &scales);
        assert!(w.iter().all(|x| (x[0] - 1.0).abs() < 1e-6));
    }

    #[test]
    fn weighting_parses() {
        assert_eq!(Weighting::parse("noise"), Some(Weighting::Noise));
        assert_eq!(Weighting::parse("NBSTARS"), Some(Weighting::Nbstars));
        assert_eq!(Weighting::parse(""), Some(Weighting::None));
        assert_eq!(Weighting::parse("x"), None);
    }

}
