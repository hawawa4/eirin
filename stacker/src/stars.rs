//! Fast star detection and per-frame quality metrics (wFWHM, roundness, sky background, star count)
//! directly on a calibrated CFA image (using 2x2 binned luminance for speed & SNR, then full-res centroids).

use crate::calib::{cfa_channel_stats, BayerPattern};
use crate::image_io::median_f32;

pub const REGISTRATION_STAR_LIMIT: usize = 200;
pub const QUALITY_STAR_LIMIT: usize = 2000;

#[derive(Debug, Clone, Copy)]
pub struct Star {
    pub x: f64,
    pub y: f64,
    pub flux: f64,
    /// Background-subtracted flux in the same window, without clipping negative pixels: unlike
    /// `flux`, noise doesn't inflate it, so it compares a star between frames (`star_scale`).
    pub phot: f64,
    pub fwhm: f64,
    pub roundness: f64,
}

#[derive(Debug, Clone)]
pub struct FrameMetrics {
    pub stars: Vec<Star>,
    pub nbstars: usize,
    /// Accepted stars counted for inspection or star-count rejection.
    pub quality_star_count: usize,
    pub fwhm: f64,
    pub wfwhm: f64,
    pub roundness: f64,
    pub bkg: f64,
    pub rgb_median: [f32; 3],
    pub rgb_mad: [f32; 3],
    /// Background noise of each colour (FnNoise1 method, see `noise`), set by pass 1.
    pub noise: [f32; 3],
    /// The sub's own plate solution, when its header has one. Set by pass 1.
    pub sky: Option<crate::wcs::SubWcs>,
}

/// Detect stars directly on a calibrated CFA frame and compute quality metrics.
pub fn analyze_cfa(cfa: &[f32], w: usize, h: usize, bayer: BayerPattern, max_stars: usize) -> FrameMetrics {
    let mut lum = Vec::new();
    analyze_cfa_with_buf(cfa, w, h, bayer, max_stars, &mut lum)
}

/// Detect stars directly on a calibrated CFA frame, reusing `lum` scratch buffer across frames.
pub fn analyze_cfa_with_buf(
    cfa: &[f32],
    w: usize,
    h: usize,
    bayer: BayerPattern,
    max_stars: usize,
    lum: &mut Vec<f32>,
) -> FrameMetrics {
    analyze_cfa_with_count(cfa, w, h, bayer, max_stars, max_stars, lum)
}

/// Measure stars and optionally count more, reusing the luminance scratch buffer.
pub(crate) fn analyze_cfa_with_count(
    cfa: &[f32],
    w: usize,
    h: usize,
    bayer: BayerPattern,
    max_stars: usize,
    count_limit: usize,
    lum: &mut Vec<f32>,
) -> FrameMetrics {
    let (rgb_median, rgb_mad) = cfa_channel_stats(cfa, w, h, bayer);

    let hw = w / 2;
    let hh = h / 2;
    lum.resize(hw * hh, 0.0);
    for by in 0..hh {
        let y = by * 2;
        let row0 = &cfa[y * w..(y + 1) * w];
        let row1 = &cfa[(y + 1) * w..(y + 2) * w];
        let out = &mut lum[by * hw..(by + 1) * hw];
        for bx in 0..hw {
            let x = bx * 2;
            out[bx] = 0.25 * (row0[x] + row0[x + 1] + row1[x] + row1[x + 1]);
        }
    }

    analyze_lum_with_count(lum, hw, hh, rgb_median, rgb_mad, max_stars, count_limit)
}

/// Star detection and quality metrics from the 2x2-binned luminance of a calibrated CFA
/// frame and the per-colour median and MAD of the frame (`cfa_channel_stats`).
pub fn analyze_lum(
    lum: &[f32],
    hw: usize,
    hh: usize,
    rgb_median: [f32; 3],
    rgb_mad: [f32; 3],
    max_stars: usize,
) -> FrameMetrics {
    analyze_lum_with_count(lum, hw, hh, rgb_median, rgb_mad, max_stars, max_stars)
}

/// Measure stars within the original candidate limit, with a separate cap for the count.
pub(crate) fn analyze_lum_with_count(
    lum: &[f32],
    hw: usize,
    hh: usize,
    rgb_median: [f32; 3],
    rgb_mad: [f32; 3],
    max_stars: usize,
    count_limit: usize,
) -> FrameMetrics {
    let bkg = ((rgb_median[0] + rgb_median[1] + rgb_median[2]) / 3.0) as f64;
    let step = if hw * hh >= 500_000 { 8 } else { 4 };
    let mut sample = Vec::with_capacity((hw / step + 1) * (hh / step + 1));
    for by in (0..hh).step_by(step) {
        let row = &lum[by * hw..(by + 1) * hw];
        for bx in (0..hw).step_by(step) {
            let v = row[bx];
            if v.is_finite() {
                sample.push(v);
            }
        }
    }
    let lmed = median_f32(&mut sample);
    for v in &mut sample {
        *v = (*v - lmed).abs();
    }
    let lsig = (1.4826 * median_f32(&mut sample)).max(1e-6);

    let thr = lmed + 8.0 * lsig;
    let margin = 4usize;
    let mut candidates: Vec<(f32, usize, usize)> = Vec::new();
    if hw > 2 * margin && hh > 2 * margin {
        for by in margin..(hh - margin) {
            for bx in margin..(hw - margin) {
                let v = lum[by * hw + bx];
                if v <= thr || v >= 0.98 {
                    continue;
                }
                let mut is_max = true;
                'check: for dy in -2isize..=2 {
                    let row = ((by as isize + dy) as usize) * hw;
                    for dx in -2isize..=2 {
                        if dx == 0 && dy == 0 {
                            continue;
                        }
                        if lum[row + (bx as isize + dx) as usize] > v {
                            is_max = false;
                            break 'check;
                        }
                    }
                }
                if is_max {
                    candidates.push((v, bx, by));
                }
            }
        }
    }
    candidates.sort_by(|a, b| b.0.total_cmp(&a.0));
    let count_limit = count_limit.max(max_stars);
    candidates.truncate(count_limit * 2);

    let r = 4isize;
    let measurement_candidates = max_stars * 2;
    let mut stars = Vec::with_capacity(candidates.len().min(max_stars));
    let mut quality_star_count = 0;
    for (candidate_index, &(_peak, bx, by)) in candidates.iter().enumerate() {
        let mut ring = Vec::with_capacity(32);
        for d in -r..=r {
            ring.push(lum[((by as isize - r) as usize) * hw + (bx as isize + d) as usize]);
            ring.push(lum[((by as isize + r) as usize) * hw + (bx as isize + d) as usize]);
            ring.push(lum[((by as isize + d) as usize) * hw + (bx as isize - r) as usize]);
            ring.push(lum[((by as isize + d) as usize) * hw + (bx as isize + r) as usize]);
        }
        let local_bg = median_f32(&mut ring) as f64;

        let mut sum_w = 0.0;
        let mut sum_x = 0.0;
        let mut sum_y = 0.0;
        let mut phot = 0.0;
        for dy in -3isize..=3 {
            let y = (by as isize + dy) as usize;
            for dx in -3isize..=3 {
                let x = (bx as isize + dx) as usize;
                let v = lum[y * hw + x] as f64 - local_bg;
                phot += v;
                let w_val = v.max(0.0);
                sum_w += w_val;
                sum_x += w_val * (x as f64);
                sum_y += w_val * (y as f64);
            }
        }
        if sum_w <= 1e-6 {
            continue;
        }
        let cx = sum_x / sum_w;
        let cy = sum_y / sum_w;

        let mut mxx = 0.0;
        let mut myy = 0.0;
        let mut mxy = 0.0;
        for dy in -3isize..=3 {
            let y = (by as isize + dy) as usize;
            for dx in -3isize..=3 {
                let x = (bx as isize + dx) as usize;
                let w_val = (lum[y * hw + x] as f64 - local_bg).max(0.0);
                let rx = (x as f64) - cx;
                let ry = (y as f64) - cy;
                mxx += w_val * rx * rx;
                myy += w_val * ry * ry;
                mxy += w_val * rx * ry;
            }
        }
        mxx /= sum_w;
        myy /= sum_w;
        mxy /= sum_w;

        let tr = mxx + myy;
        let disc = ((mxx - myy) * (mxx - myy) + 4.0 * mxy * mxy).sqrt();
        let lam1 = (0.5 * (tr + disc)).max(1e-6);
        let lam2 = (0.5 * (tr - disc)).max(1e-6);
        let sigma_a = lam1.sqrt() * 2.0;
        let sigma_b = lam2.sqrt() * 2.0;
        let fwhm = 2.35482 * (sigma_a * sigma_b).sqrt();
        let roundness = (sigma_b / sigma_a).clamp(0.0, 1.0);
        if !(1.0..=25.0).contains(&fwhm) || roundness < 0.25 {
            continue;
        }
        if candidate_index < measurement_candidates && stars.len() < max_stars {
            stars.push(Star {
                x: cx * 2.0 + 0.5,
                y: cy * 2.0 + 0.5,
                flux: sum_w,
                phot,
                fwhm,
                roundness,
            });
        }
        quality_star_count += 1;
        if quality_star_count >= count_limit {
            break;
        }
    }

    let nbstars = stars.len();
    let mut fwhms: Vec<f32> = stars.iter().map(|s| s.fwhm as f32).collect();
    let mut rounds: Vec<f32> = stars.iter().map(|s| s.roundness as f32).collect();
    let fwhm = if fwhms.is_empty() { 99.0 } else { median_f32(&mut fwhms) as f64 };
    let roundness = if rounds.is_empty() { 0.0 } else { median_f32(&mut rounds) as f64 };

    FrameMetrics {
        stars,
        nbstars,
        quality_star_count,
        fwhm,
        wfwhm: fwhm,
        roundness,
        bkg,
        rgb_median,
        rgb_mad,
        noise: [0.0; 3],
        sky: None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn synthetic_luminance(stars: usize, hot_pixels: usize) -> (Vec<f32>, usize, usize) {
        let columns = 45;
        let w = (columns + 1) * 8;
        let h = ((stars + hot_pixels).div_ceil(columns) + 1) * 8;
        let mut lum = vec![0.05; w * h];
        for i in 0..stars + hot_pixels {
            let center = (i / columns * 8 + 5) * w + (i % columns * 8 + 5);
            if i < hot_pixels {
                lum[center] = 0.8;
            } else {
                lum[center] = 0.6;
                for neighbor in [center - 1, center + 1, center - w, center + w] {
                    lum[neighbor] = 0.17;
                }
            }
        }
        (lum, w, h)
    }

    #[test]
    fn quality_count_preserves_registration_measurements() {
        for (stars, hot_pixels, measured, counted) in [
            (11, 0, 11, 11),
            (640, 0, 200, 640),
            (240, 399, 1, 240),
            (2050, 0, 200, 2000),
        ] {
            let (lum, w, h) = synthetic_luminance(stars, hot_pixels);
            let med = [0.05; 3];
            let mad = [0.0; 3];
            let original = analyze_lum(&lum, w, h, med, mad, REGISTRATION_STAR_LIMIT);
            let extended = analyze_lum_with_count(
                &lum, w, h, med, mad, REGISTRATION_STAR_LIMIT, QUALITY_STAR_LIMIT,
            );
            assert_eq!(original.nbstars, measured);
            assert_eq!(original.quality_star_count, measured);
            assert_eq!(extended.nbstars, measured);
            assert_eq!(extended.quality_star_count, counted);
            assert_eq!(extended.fwhm, original.fwhm);
            assert_eq!(extended.roundness, original.roundness);
            for (a, b) in extended.stars.iter().zip(&original.stars) {
                assert_eq!((a.x, a.y, a.flux, a.fwhm, a.roundness), (b.x, b.y, b.flux, b.fwhm, b.roundness));
            }
        }
    }
}
