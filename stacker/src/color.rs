//! Native local TAN-WCS plate solver + Spectrophotometric Color Calibration (SPCC).

use std::collections::HashMap;
use std::fs;
use std::path::Path;
use std::time::Instant;

use rayon::prelude::*;

use crate::config::parse_narrowband;
use crate::error::{Result, StageError};
use crate::fits::{read_fits, write_rgb_f32_fits};
use crate::gaia_xp::{field_of_fits, GaiaXpStar, Store};
use crate::image_io::{check_finite, maximum_filter_box, median_f32, median_f64};
use crate::models::ensure_spcc_db;
use crate::register::solve_linear;

pub const N_WL: usize = 343;
pub const WL_MIN: f64 = 336.0;
pub const WL_STEP: f64 = 2.0;
const MAD_NORM: f64 = 1.4826;

#[inline]
pub fn xpsampled_wl(i: usize) -> f64 {
    WL_MIN + (i as f64) * WL_STEP
}

// ---------------------------------------------------------------- Akima 1D spline

fn akima_eval(xs: &[f64], ys: &[f64], xq: f64) -> f64 {
    let n = xs.len();
    if n == 0 {
        return 0.0;
    }
    if n == 1 || xq <= xs[0] {
        return ys[0];
    }
    if xq >= xs[n - 1] {
        return ys[n - 1];
    }
    if n == 2 {
        let t = (xq - xs[0]) / (xs[1] - xs[0]);
        return ys[0] + t * (ys[1] - ys[0]);
    }
    // Secant slopes m[0..n-1] padded with 2 extrapolated slopes on each end (Akima 1970)
    let mut m = vec![0.0f64; n + 3];
    for i in 0..(n - 1) {
        m[i + 2] = (ys[i + 1] - ys[i]) / (xs[i + 1] - xs[i]);
    }
    m[1] = 2.0 * m[2] - m[3];
    m[0] = 2.0 * m[1] - m[2];
    m[n + 1] = 2.0 * m[n] - m[n - 1];
    m[n + 2] = 2.0 * m[n + 1] - m[n];

    let slope_at = |i: usize| -> f64 {
        let w1 = (m[i + 3] - m[i + 2]).abs();
        let w2 = (m[i + 1] - m[i]).abs();
        let denom = w1 + w2;
        if denom > 1e-15 {
            (w1 * m[i + 1] + w2 * m[i + 2]) / denom
        } else {
            0.5 * (m[i + 1] + m[i + 2])
        }
    };

    let idx = xs.partition_point(|&x| x <= xq).saturating_sub(1).min(n - 2);
    let h = xs[idx + 1] - xs[idx];
    let dx = xq - xs[idx];
    let t0 = slope_at(idx);
    let t1 = slope_at(idx + 1);
    let sec = m[idx + 2];
    let c2 = (3.0 * sec - 2.0 * t0 - t1) / h;
    let c3 = (t0 + t1 - 2.0 * sec) / (h * h);
    ys[idx] + dx * (t0 + dx * (c2 + dx * c3))
}

fn parse_spcc_curve(obj: &serde_json::Value) -> Result<[f64; N_WL]> {
    let wl_obj = obj
        .get("wavelength")
        .ok_or_else(|| StageError::new("SPCC JSON missing wavelength"))?;
    let val_obj = obj
        .get("values")
        .ok_or_else(|| StageError::new("SPCC JSON missing values"))?;
    let unit = wl_obj
        .get("units")
        .and_then(|v| v.as_str())
        .unwrap_or("nm")
        .trim()
        .to_ascii_lowercase();
    let scale = match unit.as_str() {
        "nm" => 1.0,
        "micrometer" | "um" => 1000.0,
        "angstrom" => 0.1,
        "m" => 1e9,
        _ => {
            return Err(StageError::new(format!(
                "SPCC curve unsupported wavelength unit {unit:?}"
            )));
        }
    };
    let range = val_obj
        .get("range")
        .and_then(|v| v.as_f64())
        .unwrap_or(1.0);
    let xs_raw = wl_obj
        .get("value")
        .and_then(|v| v.as_array())
        .ok_or_else(|| StageError::new("SPCC wavelength.value not array"))?;
    let ys_raw = val_obj
        .get("value")
        .and_then(|v| v.as_array())
        .ok_or_else(|| StageError::new("SPCC values.value not array"))?;

    let mut pts: Vec<(f64, f64)> = xs_raw
        .iter()
        .zip(ys_raw.iter())
        .filter_map(|(x, y)| Some((x.as_f64()? * scale, y.as_f64()? / range)))
        .collect();
    pts.sort_by(|a, b| a.0.total_cmp(&b.0));
    let mut xs = Vec::with_capacity(pts.len());
    let mut ys = Vec::with_capacity(pts.len());
    for (x, y) in pts {
        if xs.last().map(|&lx| x - lx > 1e-9).unwrap_or(true) {
            xs.push(x);
            ys.push(y);
        }
    }
    let mut out = [0.0f64; N_WL];
    if xs.is_empty() {
        return Ok(out);
    }
    let x_lo = xs[0];
    let x_hi = *xs.last().unwrap();
    for i in 0..N_WL {
        let wl = xpsampled_wl(i);
        if wl >= x_lo && wl <= x_hi {
            out[i] = akima_eval(&xs, &ys, wl).max(0.0);
        }
    }
    Ok(out)
}

fn iter_spcc_json(folder: &Path) -> Vec<Vec<serde_json::Value>> {
    let Ok(rd) = fs::read_dir(folder) else {
        return Vec::new();
    };
    let mut paths: Vec<_> = rd
        .flatten()
        .map(|e| e.path())
        .filter(|p| {
            p.extension().and_then(|s| s.to_str()) == Some("json")
                && !p
                    .file_name()
                    .unwrap_or_default()
                    .to_string_lossy()
                    .to_ascii_lowercase()
                    .contains("schema")
        })
        .collect();
    paths.sort();
    let mut out = Vec::new();
    for p in paths {
        let Ok(text) = fs::read_to_string(&p) else { continue };
        let Ok(v) = serde_json::from_str::<serde_json::Value>(&text) else { continue };
        match v {
            serde_json::Value::Array(arr) => out.push(arr),
            obj @ serde_json::Value::Object(_) => out.push(vec![obj]),
            _ => {}
        }
    }
    out
}

fn load_osc_sensor(db: &Path, name: &str) -> Result<[[f64; N_WL]; 3]> {
    let target = name.trim().to_ascii_lowercase();
    for items in iter_spcc_json(&db.join("osc_sensors")) {
        let matched = items.iter().any(|o| {
            o.get("model")
                .and_then(|v| v.as_str())
                .map(|s| s.trim().to_ascii_lowercase() == target)
                .unwrap_or(false)
                || o.get("name")
                    .and_then(|v| v.as_str())
                    .map(|s| s.trim().to_ascii_lowercase() == target)
                    .unwrap_or(false)
        });
        if matched {
            let mut r = None;
            let mut g = None;
            let mut b = None;
            for o in &items {
                let ch = o
                    .get("channel")
                    .and_then(|v| v.as_str())
                    .unwrap_or("")
                    .trim()
                    .to_ascii_uppercase();
                match ch.as_str() {
                    "RED" => r = Some(parse_spcc_curve(o)?),
                    "GREEN" => g = Some(parse_spcc_curve(o)?),
                    "BLUE" => b = Some(parse_spcc_curve(o)?),
                    _ => {}
                }
            }
            if let (Some(r), Some(g), Some(b)) = (r, g, b) {
                return Ok([r, g, b]);
            }
        }
    }
    Err(StageError::new(format!(
        "SPCC OSC sensor {name:?} not found in {}",
        db.join("osc_sensors").display()
    )))
}

fn load_osc_filter(db: &Path, name: &str) -> Result<[[f64; N_WL]; 3]> {
    let target = name.trim().to_ascii_lowercase();
    if matches!(target.as_str(), "" | "none" | "no filter" | "no filter (ideal)") {
        return Ok([[1.0; N_WL]; 3]);
    }
    for sub in ["osc_filters", "osc_lpf"] {
        let folder = db.join(sub);
        if !folder.is_dir() {
            continue;
        }
        for items in iter_spcc_json(&folder) {
            for o in &items {
                let n = o.get("name").and_then(|v| v.as_str()).unwrap_or("").trim().to_ascii_lowercase();
                let m = o.get("model").and_then(|v| v.as_str()).unwrap_or("").trim().to_ascii_lowercase();
                if n == target || m == target {
                    let c = parse_spcc_curve(o)?;
                    return Ok([c, c, c]);
                }
            }
        }
    }
    Err(StageError::new(format!(
        "SPCC OSC filter {name:?} not found in {}",
        db.join("osc_filters").display()
    )))
}

fn load_white_ref(db: &Path, name: &str) -> Result<[f64; N_WL]> {
    let target = name.trim().to_ascii_lowercase();
    for items in iter_spcc_json(&db.join("wb_refs")) {
        for o in &items {
            let n = o.get("name").and_then(|v| v.as_str()).unwrap_or("").trim().to_ascii_lowercase();
            let m = o.get("model").and_then(|v| v.as_str()).unwrap_or("").trim().to_ascii_lowercase();
            if n == target || m == target {
                let mut c = parse_spcc_curve(o)?;
                // Convert energy flux F_lambda to relative photon count via * lambda (Siril spcc_json.c:704)
                for i in 0..N_WL {
                    c[i] *= xpsampled_wl(i);
                }
                return Ok(c);
            }
        }
    }
    Err(StageError::new(format!(
        "SPCC white reference {name:?} not found in {}",
        db.join("wb_refs").display()
    )))
}

fn integrate_band(y: &[f64; N_WL], min_wl: f64, max_wl: f64) -> f64 {
    if min_wl <= WL_MIN && max_wl >= xpsampled_wl(N_WL - 1) {
        let mut s = 0.5 * (y[0] + y[N_WL - 1]);
        for i in 1..(N_WL - 1) {
            s += y[i];
        }
        return s * WL_STEP;
    }
    let lo = min_wl.max(WL_MIN);
    let hi = max_wl.min(xpsampled_wl(N_WL - 1));
    if hi <= lo {
        return 0.0;
    }
    let xs_grid: Vec<f64> = (0..N_WL).map(xpsampled_wl).collect();
    let steps = (((hi - lo) * 2.0).ceil() as usize).max(16);
    let dx = (hi - lo) / steps as f64;
    let mut sum = 0.0;
    for k in 0..=steps {
        let wl = lo + k as f64 * dx;
        let v = akima_eval(&xs_grid, y, wl).max(0.0);
        let w = if k == 0 || k == steps { 0.5 } else { 1.0 };
        sum += w * v;
    }
    sum * dx
}

// ---------------------------------------------------------------- TAN WCS & local plate solver

#[derive(Debug, Clone, Copy)]
pub struct TanWcs {
    pub crval1: f64,
    pub crval2: f64,
    pub crpix1: f64,
    pub crpix2: f64,
    pub cd: [[f64; 2]; 2],
}

impl TanWcs {
    pub fn sky_to_pixel(&self, ra_deg: f64, dec_deg: f64) -> Option<(f64, f64)> {
        let (xi, eta) = tan_project_deg(ra_deg, dec_deg, self.crval1, self.crval2)?;
        let det = self.cd[0][0] * self.cd[1][1] - self.cd[0][1] * self.cd[1][0];
        if det.abs() < 1e-18 {
            return None;
        }
        let inv = 1.0 / det;
        let dx = (self.cd[1][1] * xi - self.cd[0][1] * eta) * inv;
        let dy = (-self.cd[1][0] * xi + self.cd[0][0] * eta) * inv;
        Some((dx + (self.crpix1 - 1.0), dy + (self.crpix2 - 1.0)))
    }

    pub fn pixel_to_sky(&self, x: f64, y: f64) -> (f64, f64) {
        let dx = x - (self.crpix1 - 1.0);
        let dy = y - (self.crpix2 - 1.0);
        let xi = (self.cd[0][0] * dx + self.cd[0][1] * dy).to_radians();
        let eta = (self.cd[1][0] * dx + self.cd[1][1] * dy).to_radians();
        let ra0 = self.crval1.to_radians();
        let dec0 = self.crval2.to_radians();
        let rho = xi.hypot(eta);
        if rho < 1e-15 {
            return (self.crval1.rem_euclid(360.0), self.crval2);
        }
        let c = rho.atan();
        let (sin_c, cos_c) = c.sin_cos();
        let (sin_d0, cos_d0) = dec0.sin_cos();
        let dec = (cos_c * sin_d0 + (eta * sin_c * cos_d0) / rho)
            .clamp(-1.0, 1.0)
            .asin();
        let ra = ra0 + (xi * sin_c).atan2(rho * cos_d0 * cos_c - eta * sin_d0 * sin_c);
        (ra.to_degrees().rem_euclid(360.0), dec.to_degrees())
    }

    pub fn pixel_scale_arcsec(&self) -> f64 {
        let det = (self.cd[0][0] * self.cd[1][1] - self.cd[0][1] * self.cd[1][0]).abs();
        det.sqrt() * 3600.0
    }
}

pub fn tan_project_deg(ra_deg: f64, dec_deg: f64, ra0: f64, dec0: f64) -> Option<(f64, f64)> {
    let ra = ra_deg.to_radians();
    let dec = dec_deg.to_radians();
    let r0 = ra0.to_radians();
    let d0 = dec0.to_radians();
    let (sin_d0, cos_d0) = d0.sin_cos();
    let (sin_d, cos_d) = dec.sin_cos();
    let dra = ra - r0;
    let cos_dra = dra.cos();
    let denom = sin_d0 * sin_d + cos_d0 * cos_d * cos_dra;
    if denom <= 1e-12 {
        return None;
    }
    let xi = (cos_d * dra.sin() / denom).to_degrees();
    let eta = ((cos_d0 * sin_d - sin_d0 * cos_d * cos_dra) / denom).to_degrees();
    Some((xi, eta))
}

pub fn detect_stars_lum(lum: &[f32], w: usize, h: usize, max_stars: usize) -> (Vec<(f64, f64)>, f64) {
    let mut sample = Vec::with_capacity((w / 2) * (h / 2));
    for y in (0..h).step_by(2) {
        for x in (0..w).step_by(2) {
            let v = lum[y * w + x];
            if v.is_finite() && v > 0.0 {
                sample.push(v);
            }
        }
    }
    let med = median_f32(&mut sample) as f64;
    let mut devs: Vec<f32> = sample.iter().map(|&v| (v - med as f32).abs()).collect();
    let mad = MAD_NORM * median_f32(&mut devs) as f64;
    let thresh = (med + (10.0 * mad).max(1e-5)) as f32;

    let lmax = maximum_filter_box(lum, w, h, 4);
    let border = 12usize;
    let mut cands: Vec<(f32, usize, usize)> = Vec::new();
    if w > 2 * border && h > 2 * border {
        for y in border..(h - border) {
            for x in border..(w - border) {
                let v = lum[y * w + x];
                if v > thresh && v == lmax[y * w + x] {
                    cands.push((v, x, y));
                }
            }
        }
    }
    cands.sort_by(|a, b| b.0.total_cmp(&a.0));

    let r = 6isize;
    let mut pts = Vec::new();
    let mut fwhms = Vec::new();
    for &(_pk, x, y) in &cands {
        if pts.len() >= max_stars * 2 {
            break;
        }
        let mut ring = Vec::with_capacity(48);
        for d in -r..=r {
            ring.push(lum[(y as isize - r) as usize * w + (x as isize + d) as usize]);
            ring.push(lum[(y as isize + r) as usize * w + (x as isize + d) as usize]);
        }
        for d in (-r + 1)..r {
            ring.push(lum[(y as isize + d) as usize * w + (x as isize - r) as usize]);
            ring.push(lum[(y as isize + d) as usize * w + (x as isize + r) as usize]);
        }
        let bg = median_f32(&mut ring) as f64;
        let peak = (lum[y * w + x] as f64 - bg).max(0.0);
        if peak <= 5.0 * mad.max(1e-6) {
            continue;
        }
        let cut = 0.15 * peak;
        let (mut fl, mut sx, mut sy) = (0.0, 0.0, 0.0);
        for dy in -r..=r {
            let py = (y as isize + dy) as usize;
            for dx in -r..=r {
                let px = (x as isize + dx) as usize;
                let wv = (lum[py * w + px] as f64 - bg).max(0.0);
                if wv >= cut {
                    fl += wv;
                    sx += wv * dx as f64;
                    sy += wv * dy as f64;
                }
            }
        }
        if fl <= 0.0 {
            continue;
        }
        let cx = sx / fl;
        let cy = sy / fl;
        if cx.abs() > 2.5 || cy.abs() > 2.5 {
            continue;
        }
        let (mut mxx, mut myy, mut mxy) = (0.0, 0.0, 0.0);
        for dy in -r..=r {
            let py = (y as isize + dy) as usize;
            for dx in -r..=r {
                let px = (x as isize + dx) as usize;
                let wv = (lum[py * w + px] as f64 - bg).max(0.0);
                if wv >= cut {
                    let rx = dx as f64 - cx;
                    let ry = dy as f64 - cy;
                    mxx += wv * rx * rx;
                    myy += wv * ry * ry;
                    mxy += wv * rx * ry;
                }
            }
        }
        mxx /= fl;
        myy /= fl;
        mxy /= fl;
        let tr = mxx + myy;
        let disc = ((mxx - myy).powi(2) + 4.0 * mxy * mxy).max(0.0);
        let lam1 = 0.5 * (tr + disc.sqrt());
        let lam2 = 0.5 * (tr - disc.sqrt());
        if lam1 <= 0.05 || lam2 <= 0.05 {
            continue;
        }
        let fwhm = 2.3548 * (0.5 * (lam1 + lam2)).sqrt() / 0.87;
        let rnd = (lam2 / lam1).sqrt();
        if (1.0..=16.0).contains(&fwhm) && rnd >= 0.55 {
            pts.push((x as f64 + cx, y as f64 + cy));
            fwhms.push(fwhm);
        }
    }
    if pts.is_empty() {
        return (Vec::new(), 3.0);
    }
    let mut fcopy = fwhms.clone();
    let med_fwhm = median_f64(&mut fcopy);
    let max_fw = (med_fwhm * 2.2).max(6.0);
    let mut kept: Vec<(f64, f64)> = pts
        .iter()
        .zip(fwhms.iter())
        .filter(|(_, &fw)| fw <= max_fw)
        .map(|(&p, _)| p)
        .take(max_stars)
        .collect();
    if kept.is_empty() {
        kept = pts.into_iter().take(max_stars).collect();
    }
    (kept, med_fwhm)
}

#[derive(Clone, Copy)]
struct Tri {
    ba: f64,
    ca: f64,
    a: f64,
    v: [usize; 3],
}

fn build_tris(pts: &[(f64, f64)], max_n: usize, min_side: f64) -> Vec<Tri> {
    let n = pts.len().min(max_n);
    let mut out = Vec::new();
    for k in 2..n {
        for j in 1..k {
            let djk = (pts[j].0 - pts[k].0).hypot(pts[j].1 - pts[k].1);
            if djk < min_side {
                continue;
            }
            for i in 0..j {
                let dij = (pts[i].0 - pts[j].0).hypot(pts[i].1 - pts[j].1);
                let dik = (pts[i].0 - pts[k].0).hypot(pts[i].1 - pts[k].1);
                if dij < min_side || dik < min_side {
                    continue;
                }
                let mut p = [(djk, i), (dik, j), (dij, k)];
                p.sort_by(|a, b| b.0.total_cmp(&a.0));
                let (a, b, c) = (p[0].0, p[1].0, p[2].0);
                if b / a > 0.99 || c / a < 0.15 {
                    continue;
                }
                out.push(Tri {
                    ba: b / a,
                    ca: c / a,
                    a,
                    v: [p[0].1, p[1].1, p[2].1],
                });
            }
        }
    }
    out
}

fn fit_affine_3(src: [(f64, f64); 3], dst: [(f64, f64); 3]) -> Option<[[f64; 3]; 2]> {
    let a = [
        [src[0].0, src[0].1, 1.0],
        [src[1].0, src[1].1, 1.0],
        [src[2].0, src[2].1, 1.0],
    ];
    let mx = solve_linear::<3>(a, [dst[0].0, dst[1].0, dst[2].0])?;
    let my = solve_linear::<3>(a, [dst[0].1, dst[1].1, dst[2].1])?;
    Some([mx, my])
}

fn fit_affine_lsq(pts: &[(f64, f64, f64, f64)]) -> Option<([f64; 3], [f64; 3])> {
    if pts.len() < 3 {
        return None;
    }
    let mut ata = [[0.0; 3]; 3];
    let mut atx = [0.0; 3];
    let mut aty = [0.0; 3];
    for &(dx, dy, xi, eta) in pts {
        let r = [dx, dy, 1.0];
        for i in 0..3 {
            for j in 0..3 {
                ata[i][j] += r[i] * r[j];
            }
            atx[i] += r[i] * xi;
            aty[i] += r[i] * eta;
        }
    }
    let cx = solve_linear::<3>(ata, atx)?;
    let cy = solve_linear::<3>(ata, aty)?;
    Some((cx, cy))
}

pub fn plate_solve(
    img_xy: &[(f64, f64)],
    cat: &[GaiaXpStar],
    ra0: f64,
    dec0: f64,
    width: usize,
    height: usize,
    focal_mm: f64,
    pixel_um: f64,
) -> Result<(TanWcs, usize, f64)> {
    if img_xy.len() < 6 || cat.len() < 6 {
        return Err(StageError::new(format!(
            "plate solve: too few stars ({} image, {} catalogue)",
            img_xy.len(),
            cat.len()
        )));
    }
    let scale_deg = ((pixel_um * 1e-3) / focal_mm).to_degrees();
    let diag = (width as f64).hypot(height as f64);
    let max_r = diag * 0.65;

    let mut cat_ra = Vec::new();
    let mut cat_dec = Vec::new();
    let mut cat_px = Vec::new();
    for st in cat {
        if let Some((xi, eta)) = tan_project_deg(st.ra, st.dec, ra0, dec0) {
            let x = xi / scale_deg;
            let y = eta / scale_deg;
            if x.hypot(y) <= max_r {
                cat_ra.push(st.ra);
                cat_dec.push(st.dec);
                cat_px.push((x, y));
            }
        }
    }
    if cat_px.len() < 6 {
        return Err(StageError::new(
            "plate solve: too few catalogue stars inside search radius",
        ));
    }

    let img_tris = build_tris(img_xy, 40, 30.0);
    let cat_tris = build_tris(&cat_px, 75, 30.0);
    if img_tris.is_empty() || cat_tris.is_empty() {
        return Err(StageError::new("plate solve: could not build star triangles"));
    }

    // Spatial hash on (ba, ca) with cell = 0.008
    let cell = 0.008;
    let mut grid: HashMap<(i32, i32), Vec<usize>> = HashMap::new();
    for (idx, t) in cat_tris.iter().enumerate() {
        let gx = (t.ba / cell).floor() as i32;
        let gy = (t.ca / cell).floor() as i32;
        grid.entry((gx, gy)).or_default().push(idx);
    }

    let cat_eval_n = cat_px.len().min(350);
    let mut best_m: Option<[[f64; 3]; 2]> = None;
    let mut best_inliers = 0usize;
    let mut checked = 0usize;
    let stop_inliers = (img_xy.len() / 2).min(45);

    'outer: for it in &img_tris {
        let gx = (it.ba / cell).floor() as i32;
        let gy = (it.ca / cell).floor() as i32;
        let p_img = [img_xy[it.v[0]], img_xy[it.v[1]], img_xy[it.v[2]]];
        for dy in -1..=1 {
            for dx in -1..=1 {
                let Some(bucket) = grid.get(&(gx + dx, gy + dy)) else { continue };
                for &ci in bucket {
                    let ct = &cat_tris[ci];
                    if (it.ba - ct.ba).hypot(it.ca - ct.ca) > cell {
                        continue;
                    }
                    let ratio = it.a / ct.a;
                    if !(0.94..=1.06).contains(&ratio) {
                        continue;
                    }
                    let p_cat = [cat_px[ct.v[0]], cat_px[ct.v[1]], cat_px[ct.v[2]]];
                    let Some(m) = fit_affine_3(p_cat, p_img) else { continue };
                    let s1 = m[0][0].hypot(m[1][0]);
                    let s2 = m[0][1].hypot(m[1][1]);
                    if !(0.94..=1.06).contains(&s1) || !(0.94..=1.06).contains(&s2) {
                        continue;
                    }
                    let ortho = (m[0][0] * m[0][1] + m[1][0] * m[1][1]).abs() / (s1 * s2).max(1e-9);
                    if ortho > 0.04 {
                        continue;
                    }
                    checked += 1;
                    let mut n_ok = 0usize;
                    let wf = width as f64;
                    let hf = height as f64;
                    for &(cx, cy) in &cat_px[..cat_eval_n] {
                        let px = m[0][0] * cx + m[0][1] * cy + m[0][2];
                        let py = m[1][0] * cx + m[1][1] * cy + m[1][2];
                        if px < 0.0 || px >= wf || py < 0.0 || py >= hf {
                            continue;
                        }
                        if img_xy.iter().any(|&(ix, iy)| (ix - px).hypot(iy - py) <= 4.0) {
                            n_ok += 1;
                        }
                    }
                    if n_ok > best_inliers {
                        best_inliers = n_ok;
                        best_m = Some(m);
                        if best_inliers >= stop_inliers {
                            break 'outer;
                        }
                    }
                    if checked >= 25_000 {
                        break 'outer;
                    }
                }
            }
        }
    }

    let Some(m) = best_m else {
        return Err(StageError::new(format!(
            "local plate solve failed (best {best_inliers} matched stars around RA {ra0:.3}, Dec {dec0:+.3})"
        )));
    };
    if best_inliers < 6 {
        return Err(StageError::new(format!(
            "local plate solve failed (best {best_inliers} matched stars around RA {ra0:.3}, Dec {dec0:+.3})"
        )));
    }

    // Build initial TAN WCS centered at image center
    let crpix1 = width as f64 * 0.5 + 0.5;
    let crpix2 = height as f64 * 0.5 + 0.5;
    let det = m[0][0] * m[1][1] - m[0][1] * m[1][0];
    if det.abs() < 1e-12 {
        return Err(StageError::new("plate solve: singular affine matrix"));
    }
    let inv_m = [
        [m[1][1] / det, -m[0][1] / det],
        [-m[1][0] / det, m[0][0] / det],
    ];
    let cd = [
        [inv_m[0][0] * scale_deg, inv_m[0][1] * scale_deg],
        [inv_m[1][0] * scale_deg, inv_m[1][1] * scale_deg],
    ];
    let rx = (crpix1 - 1.0) - m[0][2];
    let ry = (crpix2 - 1.0) - m[1][2];
    let c_tan_x = inv_m[0][0] * rx + inv_m[0][1] * ry;
    let c_tan_y = inv_m[1][0] * rx + inv_m[1][1] * ry;
    let tmp_wcs = TanWcs {
        crval1: ra0,
        crval2: dec0,
        crpix1: 1.0,
        crpix2: 1.0,
        cd: [[scale_deg, 0.0], [0.0, scale_deg]],
    };
    let (crval1, crval2) = tmp_wcs.pixel_to_sky(c_tan_x, c_tan_y);
    let mut wcs = TanWcs { crval1, crval2, crpix1, crpix2, cd };

    let mut rms = 0.0;
    let mut n_final = best_inliers;
    for tol in [5.0, 2.5, 1.5] {
        let mut pairs = Vec::new();
        let mut matched_idx = Vec::new();
        for ci in 0..cat_ra.len() {
            let Some((px, py)) = wcs.sky_to_pixel(cat_ra[ci], cat_dec[ci]) else { continue };
            if px < 4.0 || px >= (width as f64 - 4.0) || py < 4.0 || py >= (height as f64 - 4.0) {
                continue;
            }
            let mut best_d = tol;
            let mut best_ii = None;
            for (ii, &(ix, iy)) in img_xy.iter().enumerate() {
                let d = (ix - px).hypot(iy - py);
                if d < best_d {
                    best_d = d;
                    best_ii = Some(ii);
                }
            }
            if let Some(ii) = best_ii {
                if let Some((xi, eta)) = tan_project_deg(cat_ra[ci], cat_dec[ci], wcs.crval1, wcs.crval2) {
                    let dx = img_xy[ii].0 - (crpix1 - 1.0);
                    let dy = img_xy[ii].1 - (crpix2 - 1.0);
                    pairs.push((dx, dy, xi, eta));
                    matched_idx.push((ci, ii));
                }
            }
        }
        if pairs.len() < 6 {
            break;
        }
        let Some((cx, cy)) = fit_affine_lsq(&pairs) else { break };
        let new_cd = [[cx[0], cx[1]], [cy[0], cy[1]]];
        let shift_wcs = TanWcs {
            crval1: wcs.crval1,
            crval2: wcs.crval2,
            crpix1: 1.0,
            crpix2: 1.0,
            cd: [[1.0, 0.0], [0.0, 1.0]],
        };
        let (new_ra, new_dec) = shift_wcs.pixel_to_sky(cx[2], cy[2]);
        wcs = TanWcs {
            crval1: new_ra,
            crval2: new_dec,
            crpix1,
            crpix2,
            cd: new_cd,
        };
        let mut sum_sq = 0.0;
        for &(ci, ii) in &matched_idx {
            if let Some((px2, py2)) = wcs.sky_to_pixel(cat_ra[ci], cat_dec[ci]) {
                let dx = px2 - img_xy[ii].0;
                let dy = py2 - img_xy[ii].1;
                sum_sq += dx * dx + dy * dy;
            }
        }
        rms = (sum_sq / matched_idx.len() as f64).sqrt();
        n_final = matched_idx.len();
    }

    Ok((wcs, n_final, rms))
}

// ---------------------------------------------------------------- Photometry & Siegel SPCC

fn aperture_flux(
    r: &[f32],
    g: &[f32],
    b: &[f32],
    w: usize,
    h: usize,
    x: f64,
    y: f64,
    r_ap: f64,
    r_in: f64,
    r_out: f64,
) -> Option<[f64; 3]> {
    let ix = x.round() as isize;
    let iy = y.round() as isize;
    let pad = r_out.ceil() as isize + 2;
    if ix < pad || ix >= w as isize - pad || iy < pad || iy >= h as isize - pad {
        return None;
    }
    let r_in2 = r_in * r_in;
    let r_out2 = r_out * r_out;

    // Annulus median luminance & local centroid within ±3 px
    let mut ann_lum = Vec::with_capacity(256);
    for dy in -pad..=pad {
        let py = (iy + dy) as usize;
        for dx in -pad..=pad {
            let d2 = (dx * dx + dy * dy) as f64;
            if d2 >= r_in2 && d2 <= r_out2 {
                let idx = py * w + (ix + dx) as usize;
                ann_lum.push(0.2126 * r[idx] + 0.7152 * g[idx] + 0.0722 * b[idx]);
            }
        }
    }
    let bg_lum = median_f32(&mut ann_lum) as f64;
    let (mut w_sum, mut sx, mut sy) = (0.0, 0.0, 0.0);
    for dy in -3isize..=3 {
        let py = (iy + dy) as usize;
        for dx in -3isize..=3 {
            let idx = py * w + (ix + dx) as usize;
            let lum = 0.2126 * r[idx] as f64 + 0.7152 * g[idx] as f64 + 0.0722 * b[idx] as f64;
            let wv = (lum - bg_lum).max(0.0);
            w_sum += wv;
            sx += wv * dx as f64;
            sy += wv * dy as f64;
        }
    }
    if w_sum <= 0.0 {
        return None;
    }
    let dx_c = sx / w_sum;
    let dy_c = sy / w_sum;
    if dx_c.abs() > 2.5 || dy_c.abs() > 2.5 {
        return None;
    }

    let r_ap2 = r_ap * r_ap;
    let planes = [r, g, b];
    let mut ann_vals = [Vec::new(), Vec::new(), Vec::new()];
    let mut ap_sums = [0.0f64; 3];
    let mut ap_cnt = 0usize;

    for dy in -pad..=pad {
        let py = (iy + dy) as usize;
        let fy = dy as f64 - dy_c;
        for dx in -pad..=pad {
            let fx = dx as f64 - dx_c;
            let d2 = fx * fx + fy * fy;
            let idx = py * w + (ix + dx) as usize;
            if d2 <= r_ap2 {
                if r[idx] > 0.85 || g[idx] > 0.85 || b[idx] > 0.85 {
                    return None;
                }
                ap_sums[0] += r[idx] as f64;
                ap_sums[1] += g[idx] as f64;
                ap_sums[2] += b[idx] as f64;
                ap_cnt += 1;
            } else if d2 >= r_in2 && d2 <= r_out2 {
                for c in 0..3 {
                    ann_vals[c].push(planes[c][idx]);
                }
            }
        }
    }
    if ap_cnt == 0 {
        return None;
    }
    let mut fluxes = [0.0f64; 3];
    let sqrt_ap = (ap_cnt as f64).sqrt();
    for c in 0..3 {
        let bg = median_f32(&mut ann_vals[c]) as f64;
        let mut devs: Vec<f32> = ann_vals[c].iter().map(|&v| (v - bg as f32).abs()).collect();
        let bg_sig = MAD_NORM * median_f32(&mut devs) as f64;
        let fl = ap_sums[c] - bg * ap_cnt as f64;
        if fl <= (10.0 * bg_sig * sqrt_ap).max(1e-6) {
            return None;
        }
        fluxes[c] = fl;
    }
    Some(fluxes)
}

/// Siegel's repeated-median linear regression `(slope, intercept)` for `y = intercept + slope * x`.
pub fn siegel_slopes(y: &[f64], x: &[f64]) -> (f64, f64) {
    let n = x.len();
    let mut med_slopes: Vec<f64> = (0..n)
        .into_par_iter()
        .filter_map(|i| {
            let mut s = Vec::with_capacity(n);
            for j in 0..n {
                if i == j {
                    continue;
                }
                let dx = x[j] - x[i];
                if dx.abs() > 1e-12 {
                    s.push((y[j] - y[i]) / dx);
                }
            }
            if s.is_empty() {
                None
            } else {
                Some(median_f64(&mut s))
            }
        })
        .collect();
    let slope = median_f64(&mut med_slopes);
    let mut intercepts: Vec<f64> = y.iter().zip(x.iter()).map(|(&yi, &xi)| yi - slope * xi).collect();
    let intercept = median_f64(&mut intercepts);
    (slope, intercept)
}

fn robust_channel_bg(plane: &[f32], w: usize, h: usize) -> f64 {
    let mut s = Vec::with_capacity((w / 2) * (h / 2));
    for y in (0..h).step_by(2) {
        for x in (0..w).step_by(2) {
            let v = plane[y * w + x];
            if v.is_finite() && v > 0.0 {
                s.push(v);
            }
        }
    }
    if s.is_empty() {
        return 0.0;
    }
    let med = median_f32(&mut s) as f64;
    let mut devs: Vec<f32> = s.iter().map(|&v| (v - med as f32).abs()).collect();
    let sig = MAD_NORM * median_f32(&mut devs) as f64;
    let lo = (med - 2.8 * sig) as f32;
    let hi = (med + 2.0 * sig) as f32;
    let mut sel: Vec<f32> = s.into_iter().filter(|&v| v >= lo && v <= hi).collect();
    if sel.is_empty() {
        med
    } else {
        median_f32(&mut sel) as f64
    }
}

pub struct ColorParams {
    pub sensor: String,
    pub filter: String,
    pub focal: f64,
    pub pixel: f64,
    pub whiteref: String,
    pub narrowband: String,
}

pub fn run_color<F: FnMut(&str)>(
    src: &Path,
    dst: &Path,
    p: &ColorParams,
    mut log: F,
) -> Result<()> {
    let t0 = Instant::now();
    let img = read_fits(src)?;
    if img.header.channels != 3 {
        return Err(StageError::new(format!(
            "{}: expected 3-channel RGB FITS, got {} channels",
            src.display(),
            img.header.channels
        )));
    }
    let w = img.header.width;
    let h = img.header.height;
    let npix = w * h;
    let r = &img.data[0..npix];
    let g = &img.data[npix..2 * npix];
    let b = &img.data[2 * npix..3 * npix];

    let Some((ra0, dec0, radius_raw)) = field_of_fits(src, p.focal, p.pixel) else {
        return Err(StageError::new(format!(
            "{} has no RA/DEC sky position in its FITS header; cannot plate-solve locally",
            src.file_name().unwrap_or_default().to_string_lossy()
        )));
    };
    let radius = radius_raw.max(1.0);
    let store = Store::new(None);
    store.ensure(ra0, dec0, radius, &mut log)?;
    let mut cat = store.query_disc(ra0, dec0, radius)?;
    if cat.len() < 6 {
        return Err(StageError::new(format!(
            "local Gaia XP catalogue returned only {} stars around RA {ra0:.3}, Dec {dec0:+.3}",
            cat.len()
        )));
    }

    // 1. Local TAN-WCS plate solve
    let t_ps = Instant::now();
    let mut lum = vec![0.0f32; npix];
    for i in 0..npix {
        lum[i] = 0.2126 * r[i] + 0.7152 * g[i] + 0.0722 * b[i];
    }
    let (img_xy, med_fwhm) = detect_stars_lum(&lum, w, h, 160);
    let (wcs, n_match, rms_px) =
        plate_solve(&img_xy, &cat, ra0, dec0, w, h, p.focal, p.pixel)?;
    log(&format!(
        "color: local plate solve matched {n_match} Gaia stars (RMS {rms_px:.2} px, scale {:.2}\"/px, center RA {:.4}, Dec {:+.4}) in {:.2}s",
        wcs.pixel_scale_arcsec(),
        wcs.crval1,
        wcs.crval2,
        t_ps.elapsed().as_secs_f64()
    ));

    if !store.covers(wcs.crval1, wcs.crval2, radius * 0.65)? {
        store.ensure(wcs.crval1, wcs.crval2, radius, &mut log)?;
        cat = store.query_disc(wcs.crval1, wcs.crval2, radius)?;
    }

    // 2. SPCC sensor, filter/narrowband, and white-reference curves
    let db = ensure_spcc_db(&mut log)?;
    let sens = load_osc_sensor(&db, &p.sensor)?;
    let nb = parse_narrowband(&p.narrowband)?;
    let (resp, wl_ranges): ([[f64; N_WL]; 3], [(f64, f64); 3]) = if let Some(bands) = nb {
        (
            sens,
            [
                (bands[0].0 - bands[0].1 * 0.5, bands[0].0 + bands[0].1 * 0.5),
                (bands[1].0 - bands[1].1 * 0.5, bands[1].0 + bands[1].1 * 0.5),
                (bands[2].0 - bands[2].1 * 0.5, bands[2].0 + bands[2].1 * 0.5),
            ],
        )
    } else {
        let filt = load_osc_filter(&db, &p.filter)?;
        let mut comb = [[0.0f64; N_WL]; 3];
        for c in 0..3 {
            for i in 0..N_WL {
                comb[c][i] = sens[c][i] * filt[c][i];
            }
        }
        (comb, [(WL_MIN, xpsampled_wl(N_WL - 1)); 3])
    };

    let white_spec = load_white_ref(&db, &p.whiteref)?;
    let mut white_flux = [0.0f64; 3];
    for c in 0..3 {
        let mut prod = [0.0f64; N_WL];
        for i in 0..N_WL {
            prod[i] = resp[c][i] * white_spec[i];
        }
        white_flux[c] = integrate_band(&prod, wl_ranges[c].0, wl_ranges[c].1);
        if white_flux[c] <= 0.0 {
            return Err(StageError::new(
                "SPCC white-reference integration returned zero flux; check sensor/filter",
            ));
        }
    }
    let wrg = white_flux[0] / white_flux[1];
    let wbg = white_flux[2] / white_flux[1];

    // 3. Aperture photometry on up to 1500 brightest Gaia XP stars inside the image
    let margin = 20.0;
    let mut in_stars: Vec<(&GaiaXpStar, f64, f64)> = Vec::new();
    for st in &cat {
        if let Some((px, py)) = wcs.sky_to_pixel(st.ra, st.dec) {
            if px >= margin && px < w as f64 - margin && py >= margin && py < h as f64 - margin {
                in_stars.push((st, px, py));
                if in_stars.len() >= 1500 {
                    break;
                }
            }
        }
    }

    let r_ap = (2.0 * med_fwhm).max(4.0);
    let r_in = (3.0 * med_fwhm).max(7.0);
    let r_out = r_in + 10.0;

    let mut ch_weights = [[0.0f64; N_WL]; 3];
    if nb.is_none() {
        for c in 0..3 {
            for i in 0..N_WL {
                let wt = if i == 0 || i == N_WL - 1 { 1.0 } else { 2.0 };
                ch_weights[c][i] = resp[c][i] * xpsampled_wl(i) * wt;
            }
        }
    }

    let ratios: Vec<(f64, f64, f64, f64)> = in_stars
        .par_iter()
        .filter_map(|&(st, px, py)| {
            let fl_img = aperture_flux(r, g, b, w, h, px, py, r_ap, r_in, r_out)?;
            if !st.flux.iter().all(|v| v.is_finite()) {
                return None;
            }
            let max_s = st.flux.iter().copied().fold(0.0f32, f32::max);
            if max_s <= 0.0 {
                return None;
            }
            let mut ref_fl = [0.0f64; 3];
            if nb.is_some() {
                for c in 0..3 {
                    let mut prod = [0.0f64; N_WL];
                    for i in 0..N_WL {
                        prod[i] = resp[c][i] * (st.flux[i] as f64) * xpsampled_wl(i);
                    }
                    ref_fl[c] = integrate_band(&prod, wl_ranges[c].0, wl_ranges[c].1);
                }
            } else {
                for c in 0..3 {
                    let mut s = 0.0;
                    for i in 0..N_WL {
                        s += ch_weights[c][i] * (st.flux[i] as f64);
                    }
                    ref_fl[c] = s;
                }
            }
            if ref_fl[0] <= 0.0 || ref_fl[1] <= 0.0 || ref_fl[2] <= 0.0 {
                return None;
            }
            Some((
                fl_img[0] / fl_img[1],
                fl_img[2] / fl_img[1],
                ref_fl[0] / ref_fl[1],
                ref_fl[2] / ref_fl[1],
            ))
        })
        .collect();

    let n_good = ratios.len();
    if n_good < 5 {
        return Err(StageError::new(format!(
            "SPCC: only {n_good} photometrically valid Gaia XP stars found (need >= 5)"
        )));
    }
    let irg: Vec<f64> = ratios.iter().map(|v| v.0).collect();
    let ibg: Vec<f64> = ratios.iter().map(|v| v.1).collect();
    let crg: Vec<f64> = ratios.iter().map(|v| v.2).collect();
    let cbg: Vec<f64> = ratios.iter().map(|v| v.3).collect();

    let (brg, arg) = siegel_slopes(&irg, &crg);
    let (bbg, abg) = siegel_slopes(&ibg, &cbg);
    let denom_r = arg + brg * wrg;
    let denom_b = abg + bbg * wbg;
    if !denom_r.is_finite() || !denom_b.is_finite() || denom_r <= 0.0 || denom_b <= 0.0 {
        return Err(StageError::new(
            "SPCC linear fit produced invalid white-balance slope",
        ));
    }
    let kr = 1.0 / denom_r;
    let kg = 1.0;
    let kb = 1.0 / denom_b;
    let maxk = kr.max(kg).max(kb);
    let kw = [kr / maxk, kg / maxk, kb / maxk];

    // 4. Robust background neutralization & WB application
    let bg = [
        robust_channel_bg(r, w, h),
        robust_channel_bg(g, w, h),
        robust_channel_bg(b, w, h),
    ];
    let bg_mean = (bg[0] + bg[1] + bg[2]) / 3.0;
    let offset = [
        -bg[0] * kw[0] + bg_mean,
        -bg[1] * kw[1] + bg_mean,
        -bg[2] * kw[2] + bg_mean,
    ];

    let out_r: Vec<f32> = r
        .par_iter()
        .map(|&v| v * kw[0] as f32 + offset[0] as f32)
        .collect();
    let out_g: Vec<f32> = g
        .par_iter()
        .map(|&v| v * kw[1] as f32 + offset[1] as f32)
        .collect();
    let out_b: Vec<f32> = b
        .par_iter()
        .map(|&v| v * kw[2] as f32 + offset[2] as f32)
        .collect();
    check_finite(&out_r, "color")?;
    check_finite(&out_g, "color")?;
    check_finite(&out_b, "color")?;

    // Keep the input's row order (and its ROWORDER card, if any): tagging an untagged image
    // TOP-DOWN without flipping it would make Siril show it upside down next to the stack.
    // The WCS is in stored pixel order, as FITS defines it.
    let mut hdr = img.header.clone();
    hdr.set_str("CTYPE1", "RA---TAN");
    hdr.set_str("CTYPE2", "DEC--TAN");
    hdr.set_f64("EQUINOX", 2000.0);
    hdr.set_f64("CRVAL1", wcs.crval1);
    hdr.set_f64("CRVAL2", wcs.crval2);
    hdr.set_f64("CRPIX1", wcs.crpix1);
    hdr.set_f64("CRPIX2", wcs.crpix2);
    hdr.set_f64("CD1_1", wcs.cd[0][0]);
    hdr.set_f64("CD1_2", wcs.cd[0][1]);
    hdr.set_f64("CD2_1", wcs.cd[1][0]);
    hdr.set_f64("CD2_2", wcs.cd[1][1]);
    hdr.set_f64("RA", wcs.crval1);
    hdr.set_f64("DEC", wcs.crval2);
    hdr.set_f64(
        "FOCALLEN",
        (p.pixel * 1e-3) / (wcs.pixel_scale_arcsec() / 3600.0).to_radians(),
    );
    hdr.set_f64("XPIXSZ", p.pixel);
    hdr.set_f64("YPIXSZ", p.pixel);
    hdr.add_history(format!(
        "eirin-stack SPCC ({n_good} Gaia XP stars, sensor={}, filter={}, whiteref={})",
        p.sensor,
        if nb.is_some() { &p.narrowband } else { &p.filter },
        p.whiteref
    ));

    write_rgb_f32_fits(dst, w, h, &out_r, &out_g, &out_b, Some(&hdr), None, &[])?;
    log(&format!(
        "color: native SPCC ({n_good} stars) K=[{:.3}, {:.3}, {:.3}] B=[{:+.4e}, {:+.4e}, {:+.4e}] in {:.2}s",
        kw[0],
        kw[1],
        kw[2],
        offset[0],
        offset[1],
        offset[2],
        t0.elapsed().as_secs_f64()
    ));
    Ok(())
}
