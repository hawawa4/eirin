//! 2-pass star registration: scale/rotation-invariant triangle hashing + RANSAC similarity
//! seeding + iterative nearest-neighbor 3x3 homography refinement, frame quality filtering,
//! canvas framing (min / cog / max), and per-channel add+scale normalization.

use std::collections::HashMap;

use crate::stars::{FrameMetrics, Star};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Framing {
    Min,
    Cog,
    Max,
}

impl Framing {
    pub fn parse(s: &str) -> Option<Self> {
        match s.trim().to_ascii_lowercase().as_str() {
            "min" => Some(Self::Min),
            "cog" => Some(Self::Cog),
            "max" => Some(Self::Max),
            _ => None,
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub struct Homography {
    pub m: [f64; 9],
}

impl Homography {
    pub fn identity() -> Self {
        Self {
            m: [1.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 1.0],
        }
    }

    #[inline]
    pub fn apply(&self, x: f64, y: f64) -> Option<(f64, f64)> {
        let m = &self.m;
        let w = m[6] * x + m[7] * y + m[8];
        if w.abs() < 1e-12 {
            return None;
        }
        Some(((m[0] * x + m[1] * y + m[2]) / w, (m[3] * x + m[4] * y + m[5]) / w))
    }

    pub fn invert(&self) -> Option<Self> {
        let a = &self.m;
        let c00 = a[4] * a[8] - a[5] * a[7];
        let c01 = -(a[3] * a[8] - a[5] * a[6]);
        let c02 = a[3] * a[7] - a[4] * a[6];
        let c10 = -(a[1] * a[8] - a[2] * a[7]);
        let c11 = a[0] * a[8] - a[2] * a[6];
        let c12 = -(a[0] * a[7] - a[1] * a[6]);
        let c20 = a[1] * a[5] - a[2] * a[4];
        let c21 = -(a[0] * a[5] - a[2] * a[3]);
        let c22 = a[0] * a[4] - a[1] * a[3];
        let det = a[0] * c00 + a[1] * c01 + a[2] * c02;
        if det.abs() < 1e-15 {
            return None;
        }
        let inv = 1.0 / det;
        let mut out = [
            c00 * inv, c10 * inv, c20 * inv,
            c01 * inv, c11 * inv, c21 * inv,
            c02 * inv, c12 * inv, c22 * inv,
        ];
        if out[8].abs() > 1e-12 {
            let s = 1.0 / out[8];
            for v in &mut out {
                *v *= s;
            }
        }
        Some(Self { m: out })
    }

    /// The rotation it applies, in degrees (-180 to 180).
    pub fn rotation_deg(&self) -> f64 {
        self.m[3].atan2(self.m[0]).to_degrees()
    }
}

#[derive(Debug, Clone)]
pub struct Registration {
    pub ref_to_src: Homography,
    pub src_to_ref: Homography,
    pub inliers: usize,
    pub rms_px: f64,
}

#[derive(Debug, Clone, Copy)]
struct Triangle {
    verts: [usize; 3],
    ba: f64,
    ca: f64,
    a: f64,
    ccw: bool,
}

fn build_triangles(stars: &[Star], limit: usize) -> Vec<Triangle> {
    let n = stars.len().min(limit);
    let mut tris = Vec::new();
    for i in 0..n {
        for j in (i + 1)..n {
            let d_ij = (stars[i].x - stars[j].x).hypot(stars[i].y - stars[j].y);
            if d_ij < 12.0 {
                continue;
            }
            for k in (j + 1)..n {
                let d_jk = (stars[j].x - stars[k].x).hypot(stars[j].y - stars[k].y);
                let d_ki = (stars[k].x - stars[i].x).hypot(stars[k].y - stars[i].y);
                if d_jk < 12.0 || d_ki < 12.0 {
                    continue;
                }
                let mut pairs = [(d_jk, i), (d_ki, j), (d_ij, k)];
                pairs.sort_by(|x, y| y.0.total_cmp(&x.0));
                let (a, v0) = pairs[0];
                let (b, v1) = pairs[1];
                let (c, v2) = pairs[2];
                let ba = b / a;
                let ca = c / a;
                if ca < 0.15 || (1.0 - ba) < 0.03 || (ba - ca) < 0.03 {
                    continue;
                }
                let ux = stars[v1].x - stars[v0].x;
                let uy = stars[v1].y - stars[v0].y;
                let vx = stars[v2].x - stars[v0].x;
                let vy = stars[v2].y - stars[v0].y;
                let area2 = ux * vy - uy * vx;
                if area2.abs() < 0.05 * a * a {
                    continue;
                }
                tris.push(Triangle {
                    verts: [v0, v1, v2],
                    ba,
                    ca,
                    a,
                    ccw: area2 > 0.0,
                });
            }
        }
    }
    tris
}

pub struct RefIndex {
    stars: Vec<Star>,
    tris: Vec<Triangle>,
    grid: HashMap<(i32, i32), Vec<usize>>,
    cell: f64,
}

impl RefIndex {
    pub fn new(ref_stars: &[Star]) -> Self {
        let cell = 0.015;
        let tris = build_triangles(ref_stars, 42);
        let mut grid: HashMap<(i32, i32), Vec<usize>> = HashMap::new();
        for (idx, t) in tris.iter().enumerate() {
            let gx = (t.ba / cell).floor() as i32;
            let gy = (t.ca / cell).floor() as i32;
            grid.entry((gx, gy)).or_default().push(idx);
        }
        Self {
            stars: ref_stars.to_vec(),
            tris,
            grid,
            cell,
        }
    }
}

fn fit_similarity(pairs: &[(f64, f64, f64, f64)]) -> Option<Homography> {
    let n = pairs.len() as f64;
    if pairs.len() < 2 {
        return None;
    }
    let (mut mx, mut my, mut mu, mut mv) = (0.0, 0.0, 0.0, 0.0);
    for &(x, y, u, v) in pairs {
        mx += x; my += y; mu += u; mv += v;
    }
    mx /= n; my /= n; mu /= n; mv /= n;

    let (mut num_a, mut num_b, mut den) = (0.0, 0.0, 0.0);
    for &(x, y, u, v) in pairs {
        let dx = x - mx;
        let dy = y - my;
        let du = u - mu;
        let dv = v - mv;
        num_a += dx * du + dy * dv;
        num_b += dx * dv - dy * du;
        den += dx * dx + dy * dy;
    }
    if den < 1e-12 {
        return None;
    }
    let a = num_a / den;
    let b = num_b / den;
    let scale = a.hypot(b);
    if !(0.92..=1.08).contains(&scale) {
        return None;
    }
    let tx = mu - (a * mx - b * my);
    let ty = mv - (b * mx + a * my);
    Some(Homography {
        m: [a, -b, tx, b, a, ty, 0.0, 0.0, 1.0],
    })
}

pub fn solve_linear<const N: usize>(mut a: [[f64; N]; N], mut b: [f64; N]) -> Option<[f64; N]> {
    for col in 0..N {
        let mut piv = col;
        let mut best = a[col][col].abs();
        for row in (col + 1)..N {
            let v = a[row][col].abs();
            if v > best {
                best = v;
                piv = row;
            }
        }
        if best < 1e-14 {
            return None;
        }
        if piv != col {
            a.swap(col, piv);
            b.swap(col, piv);
        }
        let diag = a[col][col];
        for row in (col + 1)..N {
            let factor = a[row][col] / diag;
            a[row][col] = 0.0;
            for c in (col + 1)..N {
                a[row][c] -= factor * a[col][c];
            }
            b[row] -= factor * b[col];
        }
    }
    let mut x = [0.0; N];
    for row in (0..N).rev() {
        let mut s = b[row];
        for c in (row + 1)..N {
            s -= a[row][c] * x[c];
        }
        x[row] = s / a[row][row];
    }
    Some(x)
}

fn fit_affine(pairs: &[(f64, f64, f64, f64)]) -> Option<Homography> {
    if pairs.len() < 4 {
        return None;
    }
    let mut ata = [[0.0; 3]; 3];
    let mut atu = [0.0; 3];
    let mut atv = [0.0; 3];
    for &(x, y, u, v) in pairs {
        let row = [x, y, 1.0];
        for i in 0..3 {
            for j in 0..3 {
                ata[i][j] += row[i] * row[j];
            }
            atu[i] += row[i] * u;
            atv[i] += row[i] * v;
        }
    }
    let p = solve_linear::<3>(ata, atu)?;
    let q = solve_linear::<3>(ata, atv)?;
    Some(Homography {
        m: [p[0], p[1], p[2], q[0], q[1], q[2], 0.0, 0.0, 1.0],
    })
}

pub fn fit_homography(pairs: &[(f64, f64, f64, f64)]) -> Option<Homography> {
    if pairs.len() < 8 {
        return fit_affine(pairs);
    }
    let norm = |pts: &[(f64, f64)]| -> (f64, f64, f64) {
        let n = pts.len() as f64;
        let mx = pts.iter().map(|p| p.0).sum::<f64>() / n;
        let my = pts.iter().map(|p| p.1).sum::<f64>() / n;
        let mean_d = pts.iter().map(|p| (p.0 - mx).hypot(p.1 - my)).sum::<f64>() / n;
        let s = if mean_d > 1e-9 { std::f64::consts::SQRT_2 / mean_d } else { 1.0 };
        (mx, my, s)
    };
    let src_pts: Vec<(f64, f64)> = pairs.iter().map(|p| (p.0, p.1)).collect();
    let dst_pts: Vec<(f64, f64)> = pairs.iter().map(|p| (p.2, p.3)).collect();
    let (mx, my, sx) = norm(&src_pts);
    let (mu, mv, su) = norm(&dst_pts);

    let mut ata = [[0.0; 8]; 8];
    let mut atb = [0.0; 8];
    for &(x0, y0, u0, v0) in pairs {
        let x = (x0 - mx) * sx;
        let y = (y0 - my) * sx;
        let u = (u0 - mu) * su;
        let v = (v0 - mv) * su;
        let r1 = [x, y, 1.0, 0.0, 0.0, 0.0, -u * x, -u * y];
        let r2 = [0.0, 0.0, 0.0, x, y, 1.0, -v * x, -v * y];
        for i in 0..8 {
            for j in 0..8 {
                ata[i][j] += r1[i] * r1[j] + r2[i] * r2[j];
            }
            atb[i] += r1[i] * u + r2[i] * v;
        }
    }
    let h = solve_linear::<8>(ata, atb)?;
    let hn = [h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7], 1.0];
    let ts = [sx, 0.0, -sx * mx, 0.0, sx, -sx * my, 0.0, 0.0, 1.0];
    let td_inv = [1.0 / su, 0.0, mu, 0.0, 1.0 / su, mv, 0.0, 0.0, 1.0];
    let mul = |a: &[f64; 9], b: &[f64; 9]| -> [f64; 9] {
        let mut c = [0.0; 9];
        for i in 0..3 {
            for j in 0..3 {
                c[i * 3 + j] = a[i * 3] * b[j] + a[i * 3 + 1] * b[3 + j] + a[i * 3 + 2] * b[6 + j];
            }
        }
        c
    };
    let mut m = mul(&td_inv, &mul(&hn, &ts));
    if m[8].abs() < 1e-12 {
        return fit_affine(pairs);
    }
    let s = 1.0 / m[8];
    for v in &mut m {
        *v *= s;
    }
    Some(Homography { m })
}

struct StarGrid<'a> {
    stars: &'a [Star],
    cells: HashMap<(i32, i32), usize>,
    previous: Vec<usize>,
}

impl<'a> StarGrid<'a> {
    const CELL_SIZE: f64 = 10.0; // largest search radius

    fn cell(x: f64, y: f64) -> (i32, i32) {
        ((x / Self::CELL_SIZE).floor() as i32, (y / Self::CELL_SIZE).floor() as i32)
    }

    fn new(stars: &'a [Star]) -> Self {
        let mut cells = HashMap::with_capacity(stars.len());
        let mut previous = Vec::with_capacity(stars.len());
        for (idx, star) in stars.iter().enumerate() {
            let old_head = cells.insert(Self::cell(star.x, star.y), idx);
            previous.push(old_head.unwrap_or(stars.len()));
        }
        Self { stars, cells, previous }
    }

    fn match_inliers(
        &self,
        h: &Homography,
        ref_stars: &[Star],
        src_limit: usize,
        tol: f64,
    ) -> Vec<(f64, f64, f64, f64)> {
        let tol2 = tol * tol;
        let mut matches = Vec::new();
        for rs in ref_stars {
            let Some((px, py)) = h.apply(rs.x, rs.y) else {
                continue;
            };
            let (x0, y0) = Self::cell(px - tol, py - tol);
            let (x1, y1) = Self::cell(px + tol, py + tol);
            let mut best_d2 = tol2;
            let mut best_idx = src_limit;
            for y in y0..=y1 {
                for x in x0..=x1 {
                    let Some(&head) = self.cells.get(&(x, y)) else {
                        continue;
                    };
                    let mut idx = head;
                    while idx < self.stars.len() && idx >= src_limit {
                        idx = self.previous[idx];
                    }
                    while idx < src_limit {
                        let ss = &self.stars[idx];
                        let dx = ss.x - px;
                        let dy = ss.y - py;
                        let d2 = dx * dx + dy * dy;
                        // Earlier source stars win ties, as in the original linear scan.
                        if d2 < best_d2 || (d2 == best_d2 && d2 < tol2 && idx < best_idx) {
                            best_d2 = d2;
                            best_idx = idx;
                        }
                        idx = self.previous[idx];
                    }
                }
            }
            if best_idx < src_limit {
                let ss = &self.stars[best_idx];
                matches.push((rs.x, rs.y, ss.x, ss.y));
            }
        }
        matches
    }
}

pub fn register_frame(ref_idx: &RefIndex, src_stars: &[Star]) -> Option<Registration> {
    register_frame_with_seed(ref_idx, src_stars, None)
}

/// Register `src_stars` against `ref_idx`, optionally trying a `seed` homography (e.g., from a
/// neighboring sub in the same session) before falling back to full triangle hashing.
pub fn register_frame_with_seed(
    ref_idx: &RefIndex,
    src_stars: &[Star],
    seed: Option<&Homography>,
) -> Option<Registration> {
    if ref_idx.stars.len() < 6 || src_stars.len() < 6 {
        return None;
    }

    let ref_top = &ref_idx.stars[..ref_idx.stars.len().min(80)];
    let src_top = src_stars.len().min(80);
    let src_grid = StarGrid::new(src_stars);

    // Fast path: try the temporal seed (or identity) first. If enough stars match directly,
    // skip building 11,480 triangles and go straight to the exact 3-pass homography refinement.
    let mut fast_h: Option<Homography> = None;
    let mut fast_count = 0usize;
    let try_seed = |h0: &Homography, best_c: &mut usize, best_h: &mut Option<Homography>| {
        let inl = src_grid.match_inliers(h0, ref_top, src_top, 10.0);
        if inl.len() >= 18 && inl.len() > *best_c {
            if let Some(hf) = fit_affine(&inl) {
                let inl2 = src_grid.match_inliers(&hf, ref_top, src_top, 4.0);
                if inl2.len() >= 16 && inl2.len() > *best_c {
                    *best_c = inl2.len();
                    *best_h = Some(hf);
                }
            }
        }
    };
    if let Some(sh) = seed {
        try_seed(sh, &mut fast_count, &mut fast_h);
    }
    if fast_h.is_none() {
        try_seed(&Homography::identity(), &mut fast_count, &mut fast_h);
    }

    let mut best_h: Option<Homography> = fast_h;
    let mut best_count = fast_count;

    if best_h.is_none() {
        let src_tris = build_triangles(src_stars, 42);
        let mut votes: HashMap<(usize, usize), u32> = HashMap::new();
        for st in &src_tris {
            let gx = (st.ba / ref_idx.cell).floor() as i32;
            let gy = (st.ca / ref_idx.cell).floor() as i32;
            for dy in -1..=1 {
                for dx in -1..=1 {
                    let Some(bucket) = ref_idx.grid.get(&(gx + dx, gy + dy)) else {
                        continue;
                    };
                    for &ri in bucket {
                        let rt = &ref_idx.tris[ri];
                        if rt.ccw != st.ccw {
                            continue;
                        }
                        if (rt.ba - st.ba).abs() > 0.012 || (rt.ca - st.ca).abs() > 0.012 {
                            continue;
                        }
                        let scale = st.a / rt.a;
                        if !(0.95..=1.05).contains(&scale) {
                            continue;
                        }
                        for v in 0..3 {
                            *votes.entry((rt.verts[v], st.verts[v])).or_insert(0) += 1;
                        }
                    }
                }
            }
        }

        let mut ranked: Vec<((usize, usize), u32)> = votes.into_iter().collect();
        ranked.sort_by(|a, b| b.1.cmp(&a.1));
        ranked.truncate(30);

        let seed_n = ranked.len().min(18);
        for i in 0..seed_n {
            let (r0, s0) = ranked[i].0;
            let p0 = (ref_idx.stars[r0].x, ref_idx.stars[r0].y, src_stars[s0].x, src_stars[s0].y);
            for j in (i + 1)..seed_n {
                let (r1, s1) = ranked[j].0;
                if r0 == r1 || s0 == s1 {
                    continue;
                }
                let p1 = (ref_idx.stars[r1].x, ref_idx.stars[r1].y, src_stars[s1].x, src_stars[s1].y);
                let Some(h) = fit_similarity(&[p0, p1]) else {
                    continue;
                };
                let inl = src_grid.match_inliers(&h, ref_top, src_top, 3.0);
                if inl.len() > best_count {
                    best_count = inl.len();
                    best_h = Some(h);
                }
            }
        }

        let id_inl = src_grid.match_inliers(&Homography::identity(), ref_top, src_top, 5.0);
        if id_inl.len() > best_count {
            best_count = id_inl.len();
            best_h = Some(Homography::identity());
        }
    }

    let mut h = best_h?;
    if best_count < 6 {
        return None;
    }

    for &(tol, use_homog) in &[(3.5, false), (2.2, true), (1.5, true)] {
        let pairs = src_grid.match_inliers(&h, &ref_idx.stars, src_stars.len(), tol);
        if pairs.len() < 6 {
            return None;
        }
        let refined = if use_homog {
            fit_homography(&pairs)
        } else {
            fit_affine(&pairs).or_else(|| fit_similarity(&pairs))
        };
        if let Some(next_h) = refined {
            h = next_h;
        }
    }

    let final_pairs = src_grid.match_inliers(&h, &ref_idx.stars, src_stars.len(), 1.8);
    if final_pairs.len() < 6 {
        return None;
    }
    let mut sum_sq = 0.0;
    for &(rx, ry, sx, sy) in &final_pairs {
        let (px, py) = h.apply(rx, ry)?;
        let dx = px - sx;
        let dy = py - sy;
        sum_sq += dx * dx + dy * dy;
    }
    let rms = (sum_sq / final_pairs.len() as f64).sqrt();
    if rms > 2.0 {
        return None;
    }
    let src_to_ref = h.invert()?;
    Some(Registration {
        ref_to_src: h,
        src_to_ref,
        inliers: final_pairs.len(),
        rms_px: rms,
    })
}

/// Fewest matched stars `star_scale` trusts.
const MIN_SCALE_STARS: usize = 6;

/// How much a frame must be multiplied by for its stars to be as bright as the reference's: the
/// median flux ratio of the stars they share. Unlike the background's dispersion, a cloud's
/// gradient doesn't fool it: a frame dimmed by cloud is scaled up. None with too few stars.
pub fn star_scale(ref_stars: &[Star], src_stars: &[Star], ref_to_src: &Homography) -> Option<f32> {
    let mut ratios: Vec<f32> = Vec::new();
    for rs in ref_stars.iter().filter(|s| s.phot > 0.0) {
        let Some((px, py)) = ref_to_src.apply(rs.x, rs.y) else { continue };
        let near = src_stars
            .iter()
            .map(|s| ((s.x - px).powi(2) + (s.y - py).powi(2), s))
            .filter(|(d2, s)| *d2 < 4.0 && s.phot > 0.0)
            .min_by(|a, b| a.0.total_cmp(&b.0));
        if let Some((_, s)) = near {
            ratios.push((rs.phot / s.phot) as f32);
        }
    }
    if ratios.len() < MIN_SCALE_STARS {
        return None;
    }
    ratios.sort_by(f32::total_cmp);
    let mid = ratios.len() / 2;
    Some(if ratios.len() % 2 == 1 { ratios[mid] } else { 0.5 * (ratios[mid - 1] + ratios[mid]) })
}

pub fn compute_wfwhm(metrics: &mut [FrameMetrics]) {
    let max_stars = metrics.iter().map(|m| m.nbstars).max().unwrap_or(1).max(1) as f64;
    for m in metrics.iter_mut() {
        let frac = (m.nbstars as f64 / max_stars).clamp(0.05, 1.0);
        m.wfwhm = m.fwhm * (2.0 - frac);
    }
}

pub fn choose_reference(metrics: &[FrameMetrics]) -> usize {
    let max_stars = metrics.iter().map(|m| m.nbstars).max().unwrap_or(0);
    let min_ok = (max_stars / 2).max(6);
    metrics
        .iter()
        .enumerate()
        .filter(|(_, m)| m.nbstars >= min_ok)
        .min_by(|(_, a), (_, b)| a.wfwhm.total_cmp(&b.wfwhm))
        .map(|(i, _)| i)
        .unwrap_or(0)
}

#[derive(Debug, Clone, Copy)]
pub struct Canvas {
    pub ox: i32,
    pub oy: i32,
    pub width: usize,
    pub height: usize,
}

/// Share of the frames that must cover every pixel of the `Min` framing. Asking for all of them
/// lets a few stray frames decide: one alt-az night of 321 frames kept 28% of a frame's area, and
/// 64% at 90%. Where a tenth of the frames is missing, the noise is 5% higher.
const COMMON_SHARE: f64 = 0.9;
/// Cells along the longer side of the area searched for the common rectangle.
const COMMON_CELLS: f64 = 400.0;

/// The largest upright rectangle that at least `COMMON_SHARE` of the frames cover everywhere.
/// None when there is none worth having.
fn common_canvas(w: usize, h: usize, regs: &[&Registration]) -> Option<Canvas> {
    use rayon::prelude::*;
    let (wf, hf) = ((w - 1) as f64, (h - 1) as f64);
    let all = compute_canvas(w, h, regs, Framing::Max);
    let step = (all.width.max(all.height) as f64 / COMMON_CELLS).max(1.0);
    let (nx, ny) = ((all.width as f64 / step) as usize + 1, (all.height as f64 / step) as usize + 1);
    let need = (COMMON_SHARE * regs.len() as f64).ceil() as usize;
    // Half a pixel of tolerance: a frame registered to itself must cover its own edge.
    let inside = |x: f64, y: f64| (-0.5..=wf + 0.5).contains(&x) && (-0.5..=hf + 0.5).contains(&y);
    let at = |i: usize, o: i32| o as f64 + i as f64 * step;
    let covered: Vec<bool> = (0..nx * ny)
        .into_par_iter()
        .map(|i| {
            let (x, y) = (at(i % nx, all.ox), at(i / nx, all.oy));
            let on = |r: &&Registration| r.ref_to_src.apply(x, y).is_some_and(|(sx, sy)| inside(sx, sy));
            regs.iter().filter(|r| on(r)).count() >= need
        })
        .collect();
    let (y, x, rows, cols) = crate::mosaic::largest_rectangle(&covered, nx, ny);
    if rows < 2 || cols < 2 {
        return None;
    }
    // The corners are points that were checked, so the edges between them are covered too.
    let (x0, y0) = (at(x, all.ox).ceil() as i32, at(y, all.oy).ceil() as i32);
    let (x1, y1) = (at(x + cols - 1, all.ox).floor() as i32, at(y + rows - 1, all.oy).floor() as i32);
    (x1 > x0 + 8 && y1 > y0 + 8).then(|| Canvas {
        ox: x0,
        oy: y0,
        width: (x1 - x0 + 1) as usize,
        height: (y1 - y0 + 1) as usize,
    })
}

pub fn compute_canvas(w: usize, h: usize, regs: &[&Registration], framing: Framing) -> Canvas {
    let wf = (w - 1) as f64;
    let hf = (h - 1) as f64;
    match framing {
        // As Siril: the reference frame's size, centred on the mean centre of all frames, so a
        // session that drifted keeps the area most frames cover instead of the reference's.
        Framing::Cog => {
            let (mut sx, mut sy, mut n) = (0.0_f64, 0.0_f64, 0usize);
            for reg in regs {
                if let Some((cx, cy)) = reg.src_to_ref.apply(wf / 2.0, hf / 2.0) {
                    sx += cx;
                    sy += cy;
                    n += 1;
                }
            }
            if n == 0 {
                return Canvas { ox: 0, oy: 0, width: w, height: h };
            }
            Canvas {
                ox: (sx / n as f64 - wf / 2.0).round() as i32,
                oy: (sy / n as f64 - hf / 2.0).round() as i32,
                width: w,
                height: h,
            }
        }
        Framing::Min => common_canvas(w, h, regs).unwrap_or(Canvas { ox: 0, oy: 0, width: w, height: h }),
        Framing::Max => {
            let mut min_x = f64::INFINITY;
            let mut min_y = f64::INFINITY;
            let mut max_x = f64::NEG_INFINITY;
            let mut max_y = f64::NEG_INFINITY;
            for reg in regs {
                for &(x, y) in &[(0.0, 0.0), (wf, 0.0), (0.0, hf), (wf, hf)] {
                    if let Some((rx, ry)) = reg.src_to_ref.apply(x, y) {
                        min_x = min_x.min(rx);
                        max_x = max_x.max(rx);
                        min_y = min_y.min(ry);
                        max_y = max_y.max(ry);
                    }
                }
            }
            if !min_x.is_finite() {
                return Canvas { ox: 0, oy: 0, width: w, height: h };
            }
            let x0 = min_x.floor() as i32;
            let y0 = min_y.floor() as i32;
            let x1 = max_x.ceil() as i32;
            let y1 = max_y.ceil() as i32;
            Canvas {
                ox: x0,
                oy: y0,
                width: (x1 - x0 + 1).max(1) as usize,
                height: (y1 - y0 + 1).max(1) as usize,
            }
        }
    }
}

/// The quality limits of a session: each keeps the best N% of `indices` by one measure
/// (`None` = that filter is off). See [`filter_frames`].
#[derive(Debug, Clone, Copy, Default)]
pub struct QualityCuts {
    pub fwhm: Option<f64>,
    pub round: Option<f64>,
    pub bkg: Option<f64>,
    pub stars: Option<f64>,
}

impl QualityCuts {
    /// Why a frame fails the limits ("fwhm", "roundness", "background", "stars"); empty = kept.
    pub fn reasons(&self, m: &FrameMetrics) -> Vec<&'static str> {
        let mut r = Vec::new();
        if self.fwhm.is_some_and(|c| m.wfwhm > c) {
            r.push("fwhm");
        }
        if self.round.is_some_and(|c| m.roundness < c) {
            r.push("roundness");
        }
        if self.bkg.is_some_and(|c| m.bkg > c) {
            r.push("background");
        }
        if self.stars.is_some_and(|c| (m.quality_star_count as f64) < c) {
            r.push("stars");
        }
        r
    }
}

pub fn quality_cuts(
    indices: &[usize],
    metrics: &[FrameMetrics],
    keep_fwhm: f64,
    keep_round: f64,
    keep_bkg: f64,
    keep_stars: f64,
) -> QualityCuts {
    if indices.is_empty() {
        return QualityCuts::default();
    }
    let threshold = |vals: &mut Vec<f64>, pct: f64, high_is_good: bool| -> f64 {
        vals.sort_by(|a, b| a.total_cmp(b));
        if high_is_good {
            vals.reverse();
        }
        let k = ((vals.len() as f64) * (pct / 100.0)).ceil() as usize;
        let idx = k.clamp(1, vals.len()) - 1;
        vals[idx]
    };
    let cut = |pct: f64, high_is_good: bool, f: &dyn Fn(&FrameMetrics) -> f64| -> Option<f64> {
        (pct < 100.0).then(|| {
            let mut v: Vec<f64> = indices.iter().map(|&i| f(&metrics[i])).collect();
            threshold(&mut v, pct, high_is_good)
        })
    };
    QualityCuts {
        fwhm: cut(keep_fwhm, false, &|m| m.wfwhm),
        round: cut(keep_round, true, &|m| m.roundness),
        bkg: cut(keep_bkg, false, &|m| m.bkg),
        stars: cut(keep_stars, true, &|m| m.quality_star_count as f64),
    }
}

/// The frames of `indices` that pass every quality filter: each `keep_*` keeps the best N%
/// of the frames by that measure (100 = filter off).
pub fn filter_frames(
    indices: &[usize],
    metrics: &[FrameMetrics],
    keep_fwhm: f64,
    keep_round: f64,
    keep_bkg: f64,
    keep_stars: f64,
) -> Vec<usize> {
    let cuts = quality_cuts(indices, metrics, keep_fwhm, keep_round, keep_bkg, keep_stars);
    indices
        .iter()
        .copied()
        .filter(|&i| cuts.reasons(&metrics[i]).is_empty())
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn star_count_rejection_ranks_dense_fields_and_keeps_ties() {
        let mut metrics: Vec<_> = [280, 460, 460, 610, 35]
            .into_iter()
            .map(|quality_star_count: usize| FrameMetrics {
                stars: Vec::new(),
                nbstars: quality_star_count.min(200),
                quality_star_count,
                fwhm: 3.0,
                wfwhm: 3.0,
                roundness: 0.9,
                bkg: 0.01,
                rgb_median: [0.01; 3],
                rgb_mad: [0.001; 3],
                noise: [0.001; 3],
                sky: None,
            })
            .collect();
        let indices = [0, 1, 2, 3, 4];
        assert_eq!(
            filter_frames(&indices, &metrics, 100.0, 100.0, 100.0, 40.0),
            [1, 2, 3]
        );
        assert_eq!(
            filter_frames(&indices, &metrics, 100.0, 100.0, 100.0, 100.0),
            indices
        );
        compute_wfwhm(&mut metrics);
        assert_eq!(choose_reference(&metrics), 0);
        assert_eq!(metrics[0].wfwhm, metrics[3].wfwhm);
        assert!(metrics[4].wfwhm > metrics[3].wfwhm);
    }

    #[test]
    fn star_grid_preserves_radius_and_source_order() {
        let star = |x, y| Star { x, y, flux: 1.0, phot: 1.0, fwhm: 2.0, roundness: 1.0 };
        let src = [star(11.0, 0.0), star(9.0, 0.0), star(10.0, 0.0), star(-1.0, -1.0)];
        let refs = [star(10.0, 0.0), star(-2.0, -2.0), star(19.0, 0.0)];
        let grid = StarGrid::new(&src);
        let identity = Homography::identity();
        assert_eq!(grid.match_inliers(&identity, &refs, 2, 2.0), vec![(10.0, 0.0, 11.0, 0.0)]);
        assert_eq!(
            grid.match_inliers(&identity, &refs, src.len(), 2.0),
            vec![(10.0, 0.0, 10.0, 0.0), (-2.0, -2.0, -1.0, -1.0)]
        );
        assert!(grid.match_inliers(&identity, &refs, 2, 1.0).is_empty());
    }

    fn shifted(dx: f64, dy: f64) -> Registration {
        let h = Homography { m: [1.0, 0.0, dx, 0.0, 1.0, dy, 0.0, 0.0, 1.0] };
        Registration { ref_to_src: h.invert().unwrap(), src_to_ref: h, inliers: 50, rms_px: 0.1 }
    }

    #[test]
    fn cog_framing_follows_the_mean_frame_centre() {
        // reference at 0, two frames drifted 30 px right and 12 px down
        let regs = [shifted(0.0, 0.0), shifted(30.0, 12.0), shifted(30.0, 12.0)];
        let refs: Vec<&Registration> = regs.iter().collect();
        let c = compute_canvas(400, 300, &refs, Framing::Cog);
        assert_eq!((c.ox, c.oy, c.width, c.height), (20, 8, 400, 300));
    }

    /// A frame turned by `deg` about its centre and moved by (dx, dy).
    fn placed(w: usize, h: usize, deg: f64, dx: f64, dy: f64) -> Registration {
        let (s, c) = deg.to_radians().sin_cos();
        let (cx, cy) = ((w - 1) as f64 / 2.0, (h - 1) as f64 / 2.0);
        let src_to_ref = Homography {
            m: [c, -s, cx + dx - c * cx + s * cy, s, c, cy + dy - s * cx - c * cy, 0.0, 0.0, 1.0],
        };
        Registration { ref_to_src: src_to_ref.invert().unwrap(), src_to_ref, inliers: 20, rms_px: 0.1 }
    }

    #[test]
    fn min_framing_is_full_of_data_and_ignores_a_few_strays() {
        let (w, h) = (1080usize, 1920usize);
        let area = |regs: &[Registration]| {
            let c = compute_canvas(w, h, &regs.iter().collect::<Vec<_>>(), Framing::Min);
            // 90% of the frames cover every corner, so every point between them too.
            for x in [c.ox, c.ox + c.width as i32 - 1] {
                for y in [c.oy, c.oy + c.height as i32 - 1] {
                    let n = regs.iter().filter(|r| {
                        let (sx, sy) = r.ref_to_src.apply(x as f64, y as f64).unwrap();
                        (-0.6..=w as f64 - 0.4).contains(&sx) && (-0.6..=h as f64 - 0.4).contains(&sy)
                    }).count();
                    assert!(n * 10 >= regs.len() * 9, "{n} of {} at {x}, {y}", regs.len());
                }
            }
            (c.width * c.height) as f64 / (w * h) as f64
        };
        let still: Vec<_> = (0..40).map(|_| placed(w, h, 0.0, 0.0, 0.0)).collect();
        assert!(area(&still) > 0.98);
        // Two strays of 42 change nothing; without the tolerance they would halve the frame.
        let mut strays = still.clone();
        strays.extend([placed(w, h, 0.0, 500.0, 0.0), placed(w, h, 90.0, 0.0, 0.0)]);
        assert!(area(&strays) > 0.98);
        // With few frames, all of them count.
        assert!(area(&[placed(w, h, 0.0, 0.0, 0.0), placed(w, h, 0.0, 540.0, 0.0)]) < 0.51);
        // Field rotation: never the reference's whole frame, whose corners would be empty. An
        // upright rectangle in a frame turned by t is at most (w/2)^2 / (sin t cos t). A corner
        // may miss 4 of the 40 frames, so t is 16 degrees in the first case (53%) and 35 in the
        // second (30%).
        let turning = |from: i32| (from..from + 40).map(|i| placed(w, h, i as f64, 0.0, 0.0)).collect::<Vec<_>>();
        assert!((0.48..0.54).contains(&area(&turning(-20))));
        assert!((0.25..0.31).contains(&area(&turning(0))));
    }
}
