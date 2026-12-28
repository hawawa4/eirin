//! Background noise of a frame, for noise weighting.
//!
//! The estimator follows the method of CFITSIO's FnNoise1 (also used by Siril for
//! `-weight=noise`): for each row, the standard deviation of the differences between
//! neighbouring pixels, with 5-sigma clipping (3 passes); the noise is the median of the row
//! values divided by sqrt(2). Differences of neighbours cancel smooth signal (sky gradients,
//! nebulosity), so what remains is the pixel-to-pixel noise.
//!
//! On a raw colour (CFA) frame, the neighbours of a pixel are the nearest pixels of the same
//! colour, two columns away, so each CFA row gives one value for each of its two colours.

const CLIP_SIGMA: f64 = 5.0;
const CLIP_PASSES: usize = 3;
/// Rows with fewer usable differences than this are skipped.
const MIN_DIFFS: usize = 9;

/// Clipped standard deviation of `diffs` (which it reorders), or None when too few are usable.
fn clipped_std(diffs: &mut Vec<f32>) -> Option<f64> {
    if diffs.len() < MIN_DIFFS {
        return None;
    }
    let stats = |d: &[f32]| -> (f64, f64) {
        let n = d.len() as f64;
        let mean = d.iter().map(|&v| v as f64).sum::<f64>() / n;
        let var = d.iter().map(|&v| (v as f64 - mean).powi(2)).sum::<f64>() / n;
        (mean, var.max(0.0).sqrt())
    };
    let (mut mean, mut std) = stats(diffs);
    for _ in 0..CLIP_PASSES {
        if std <= 0.0 {
            break;
        }
        let lim = CLIP_SIGMA * std;
        let before = diffs.len();
        diffs.retain(|&v| ((v as f64) - mean).abs() < lim);
        if diffs.len() == before {
            break;
        }
        if diffs.len() < MIN_DIFFS {
            return None;
        }
        (mean, std) = stats(diffs);
    }
    Some(std)
}

/// Collects per-row noise values of each colour and gives the frame's noise per colour.
#[derive(Default)]
pub struct CfaNoise {
    rows: [Vec<f32>; 3],
    scratch: Vec<f32>,
}

impl CfaNoise {
    /// Every `ROW_STEP` rows, a pair of CFA rows (both row types of the Bayer pattern) is used.
    pub const ROW_STEP: usize = 4;

    /// Whether row `y` is one of the rows the estimate uses.
    #[inline]
    pub fn wants_row(y: usize) -> bool {
        y % Self::ROW_STEP < 2
    }

    /// Add one calibrated CFA row: `c_even` / `c_odd` are the colours (0 R, 1 G, 2 B) of its
    /// even and odd columns. Non-finite pixels and zeros (no data) break the run of neighbours.
    pub fn add_row(&mut self, row: &[f32], c_even: usize, c_odd: usize) {
        for (start, c) in [(0usize, c_even), (1usize, c_odd)] {
            self.scratch.clear();
            let mut prev: Option<f32> = None;
            let mut x = start;
            while x < row.len() {
                let v = row[x];
                if v.is_finite() && v != 0.0 {
                    if let Some(p) = prev {
                        self.scratch.push(v - p);
                    }
                    prev = Some(v);
                } else {
                    prev = None;
                }
                x += 2;
            }
            if let Some(s) = clipped_std(&mut self.scratch) {
                self.rows[c].push(s as f32);
            }
        }
    }

    /// Noise of each colour (0 when no row of that colour was usable).
    pub fn finish(&mut self) -> [f32; 3] {
        let mut out = [0.0f32; 3];
        for c in 0..3 {
            let v = &mut self.rows[c];
            if v.is_empty() {
                continue;
            }
            v.sort_by(|a, b| a.total_cmp(b));
            let n = v.len();
            let med = if n % 2 == 1 { v[n / 2] } else { 0.5 * (v[n / 2 - 1] + v[n / 2]) };
            out[c] = med * std::f32::consts::FRAC_1_SQRT_2;
        }
        out
    }
}

/// Noise of a whole calibrated CFA frame (the same rows as the block-wise pass 1 uses).
pub fn cfa_noise(cfa: &[f32], w: usize, h: usize, bayer: crate::calib::BayerPattern) -> [f32; 3] {
    let mut acc = CfaNoise::default();
    for y in 0..h {
        if CfaNoise::wants_row(y) {
            acc.add_row(&cfa[y * w..(y + 1) * w], bayer.color(0, y) as usize, bayer.color(1, y) as usize);
        }
    }
    acc.finish()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Gaussian noise from a small deterministic generator (Box-Muller over an LCG).
    fn gauss(n: usize, seed: u64) -> Vec<f32> {
        let mut s = seed;
        let mut next = move || {
            s = s.wrapping_mul(6364136223846793005).wrapping_add(1442695040888963407);
            ((s >> 11) as f64 / (1u64 << 53) as f64).max(1e-12)
        };
        (0..n)
            .map(|_| {
                let (u1, u2) = (next(), next());
                ((-2.0 * u1.ln()).sqrt() * (2.0 * std::f64::consts::PI * u2).cos()) as f32
            })
            .collect()
    }

    #[test]
    fn measures_the_noise_and_ignores_a_gradient() {
        let (w, h) = (400usize, 200usize);
        let n = gauss(w * h, 7);
        let sigma = 0.01f32;
        // Sky with a strong gradient plus noise of `sigma`.
        let img: Vec<f32> = (0..w * h)
            .map(|i| {
                let (x, y) = ((i % w) as f32, (i / w) as f32);
                0.2 + 0.0005 * x + 0.0003 * y + sigma * n[i]
            })
            .collect();
        let noise = cfa_noise(&img, w, h, crate::calib::BayerPattern::parse("GRBG").unwrap());
        for c in 0..3 {
            let rel = (noise[c] - sigma).abs() / sigma;
            assert!(rel < 0.05, "colour {c}: {} vs {sigma}", noise[c]);
        }
    }

    #[test]
    fn clips_stars_and_hot_pixels() {
        let (w, h) = (400usize, 200usize);
        let n = gauss(w * h, 3);
        let mut img: Vec<f32> = n.iter().map(|v| 0.1 + 0.002 * v).collect();
        for k in 0..300 {
            img[(k * 7919) % (w * h)] = 0.9; // hot pixels / star cores
        }
        let noise = cfa_noise(&img, w, h, crate::calib::BayerPattern::parse("RGGB").unwrap());
        for c in 0..3 {
            assert!((noise[c] - 0.002).abs() / 0.002 < 0.08, "colour {c}: {}", noise[c]);
        }
    }

    #[test]
    fn twice_the_noise_reads_twice_as_high() {
        let (w, h) = (300usize, 120usize);
        let n = gauss(w * h, 11);
        let bayer = crate::calib::BayerPattern::parse("GRBG").unwrap();
        let a: Vec<f32> = n.iter().map(|v| 0.3 + 0.01 * v).collect();
        let b: Vec<f32> = n.iter().map(|v| 0.3 + 0.02 * v).collect();
        let (na, nb) = (cfa_noise(&a, w, h, bayer), cfa_noise(&b, w, h, bayer));
        for c in 0..3 {
            assert!((nb[c] / na[c] - 2.0).abs() < 1e-3);
        }
    }
}
