//! Image I/O (16-bit RGB TIFF including LZW, quality-95 JPEG) and reusable 2D image processing ops.

use std::fs::{self, File};
use std::io::{BufReader, BufWriter};
use std::path::Path;

use rayon::prelude::*;
use tiff::decoder::{Decoder, DecodingResult};
use tiff::encoder::colortype::RGB16;
use tiff::encoder::TiffEncoder;

use crate::error::{Result, StageError};
use crate::paths::temp_beside;

#[derive(Debug, Clone)]
pub struct RgbImage {
    pub width: usize,
    pub height: usize,
    /// Interleaved H x W x 3 float32 in [0, 1].
    pub data: Vec<f32>,
}

impl RgbImage {
    pub fn new(width: usize, height: usize, data: Vec<f32>) -> Self {
        debug_assert_eq!(data.len(), width * height * 3);
        Self { width, height, data }
    }

    pub fn from_planes(width: usize, height: usize, r: &[f32], g: &[f32], b: &[f32]) -> Self {
        let npix = width * height;
        let mut data = vec![0.0f32; npix * 3];
        for i in 0..npix {
            data[i * 3] = r[i];
            data[i * 3 + 1] = g[i];
            data[i * 3 + 2] = b[i];
        }
        Self { width, height, data }
    }

    pub fn flip_vertical(&self) -> Self {
        let row_len = self.width * 3;
        let mut out = vec![0.0f32; self.data.len()];
        for y in 0..self.height {
            let src = &self.data[y * row_len..(y + 1) * row_len];
            let dst = &mut out[(self.height - 1 - y) * row_len..(self.height - y) * row_len];
            dst.copy_from_slice(src);
        }
        Self {
            width: self.width,
            height: self.height,
            data: out,
        }
    }

    pub fn mean_luminance(&self) -> Vec<f32> {
        let npix = self.width * self.height;
        let mut lum = vec![0.0f32; npix];
        lum.par_iter_mut().enumerate().for_each(|(i, v)| {
            *v = (self.data[i * 3] + self.data[i * 3 + 1] + self.data[i * 3 + 2]) * (1.0 / 3.0);
        });
        lum
    }
}

pub fn check_finite(data: &[f32], stage: &str) -> Result<()> {
    let bad = data.iter().filter(|v| !v.is_finite()).count();
    if bad > 0 {
        let pct = 100.0 * (bad as f64) / (data.len().max(1) as f64);
        return Err(StageError::new(format!(
            "{stage}: the result has {bad} NaN or infinite value(s) ({pct:.1}%); nothing was written"
        )));
    }
    Ok(())
}

/// Read an RGB TIFF (8-bit, 16-bit, or 32-bit float; uncompressed, LZW, or Deflate) into `[0, 1]` f32.
pub fn read_tiff_rgb(path: &Path) -> Result<RgbImage> {
    let f = File::open(path)
        .map_err(|e| StageError::new(format!("cannot open {}: {e}", path.display())))?;
    let mut dec = Decoder::new(BufReader::new(f))
        .map_err(|e| StageError::new(format!("cannot read TIFF {}: {e}", path.display())))?;
    dec = dec.with_limits(tiff::decoder::Limits::unlimited());
    let (w, h) = dec
        .dimensions()
        .map_err(|e| StageError::new(format!("cannot read TIFF dimensions {}: {e}", path.display())))?;
    let (w, h) = (w as usize, h as usize);
    if w == 0 || h == 0 {
        return Err(StageError::new(format!("cannot read {}: image is empty", path.display())));
    }
    let img = dec
        .read_image()
        .map_err(|e| StageError::new(format!("cannot decode TIFF {}: {e}", path.display())))?;
    let data: Vec<f32> = match img {
        DecodingResult::U16(v) => v.into_iter().map(|x| x as f32 / 65535.0).collect(),
        DecodingResult::U8(v) => v.into_iter().map(|x| x as f32 / 255.0).collect(),
        DecodingResult::F32(v) => v,
        DecodingResult::F64(v) => v.into_iter().map(|x| x as f32).collect(),
        DecodingResult::U32(v) => v.into_iter().map(|x| (x as f64 / u32::MAX as f64) as f32).collect(),
        _ => {
            return Err(StageError::new(format!(
                "{}: unsupported TIFF sample format",
                path.display()
            )));
        }
    };
    if data.len() != w * h * 3 {
        return Err(StageError::new(format!(
            "{}: expected an RGB image ({w}x{h}x3), got {} samples",
            path.display(),
            data.len()
        )));
    }
    Ok(RgbImage::new(w, h, data))
}

/// Write a 16-bit RGB TIFF atomically.
pub fn write_tiff_u16_rgb(path: &Path, img: &RgbImage) -> Result<()> {
    check_finite(&img.data, "write_tiff")?;
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)?;
        }
    }
    let mut u16_data = vec![0u16; img.data.len()];
    u16_data
        .par_iter_mut()
        .zip(img.data.par_iter())
        .for_each(|(dst, &v)| {
            *dst = (v.clamp(0.0, 1.0) * 65535.0 + 0.5) as u16;
        });

    let tmp = temp_beside(path);
    let res = (|| -> Result<()> {
        let f = File::create(&tmp)?;
        let mut enc = TiffEncoder::new(BufWriter::new(f))
            .map_err(|e| StageError::new(format!("TIFF encoder init failed: {e}")))?;
        enc.write_image::<RGB16>(img.width as u32, img.height as u32, &u16_data)
            .map_err(|e| StageError::new(format!("TIFF encode failed: {e}")))?;
        Ok(())
    })();
    if let Err(e) = res {
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    if let Err(e) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(StageError::new(format!(
            "rename {} -> {}: {e}",
            tmp.display(),
            path.display()
        )));
    }
    Ok(())
}

/// Write an 8-bit RGB JPEG (with zero EXIF/XMP/ICC metadata) atomically.
pub fn write_jpeg_rgb(path: &Path, img: &RgbImage, quality: u8) -> Result<()> {
    check_finite(&img.data, "write_jpeg")?;
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)?;
        }
    }
    let mut u8_data = vec![0u8; img.data.len()];
    u8_data
        .par_iter_mut()
        .zip(img.data.par_iter())
        .for_each(|(dst, &v)| {
            *dst = (v.clamp(0.0, 1.0) * 255.0 + 0.5) as u8;
        });
    let tmp = temp_beside(path);
    let res = (|| -> Result<()> {
        let f = File::create(&tmp)?;
        let enc = jpeg_encoder::Encoder::new(BufWriter::new(f), quality);
        enc.encode(
            &u8_data,
            img.width as u16,
            img.height as u16,
            jpeg_encoder::ColorType::Rgb,
        )
        .map_err(|e| StageError::new(format!("JPEG encode failed: {e}")))?;
        Ok(())
    })();
    if let Err(e) = res {
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    if let Err(e) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(StageError::new(format!(
            "rename {} -> {}: {e}",
            tmp.display(),
            path.display()
        )));
    }
    Ok(())
}

/// Write an 8-bit grayscale JPEG (e.g. mask preview) atomically.
pub fn write_jpeg_gray(path: &Path, width: usize, height: usize, gray: &[f32], quality: u8) -> Result<()> {
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)?;
        }
    }
    let u8_data: Vec<u8> = gray
        .iter()
        .map(|&v| (v.clamp(0.0, 1.0) * 255.0 + 0.5) as u8)
        .collect();
    let tmp = temp_beside(path);
    let res = (|| -> Result<()> {
        let f = File::create(&tmp)?;
        let enc = jpeg_encoder::Encoder::new(BufWriter::new(f), quality);
        enc.encode(&u8_data, width as u16, height as u16, jpeg_encoder::ColorType::Luma)
            .map_err(|e| StageError::new(format!("JPEG encode failed: {e}")))?;
        Ok(())
    })();
    if let Err(e) = res {
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    if let Err(e) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(StageError::new(format!(
            "rename {} -> {}: {e}",
            tmp.display(),
            path.display()
        )));
    }
    Ok(())
}

// ---------------------------------------------------------------- stats helpers

pub fn median_f32(vals: &mut [f32]) -> f32 {
    if vals.is_empty() {
        return 0.0;
    }
    let n = vals.len();
    let mid = n / 2;
    let cmp = |a: &f32, b: &f32| a.total_cmp(b);
    if n % 2 == 1 {
        *vals.select_nth_unstable_by(mid, cmp).1
    } else {
        let hi = *vals.select_nth_unstable_by(mid, cmp).1;
        let lo = vals[..mid]
            .iter()
            .copied()
            .fold(f32::NEG_INFINITY, f32::max);
        0.5 * (lo + hi)
    }
}

pub fn median_f64(vals: &mut [f64]) -> f64 {
    if vals.is_empty() {
        return 0.0;
    }
    let n = vals.len();
    let mid = n / 2;
    let cmp = |a: &f64, b: &f64| a.total_cmp(b);
    if n % 2 == 1 {
        *vals.select_nth_unstable_by(mid, cmp).1
    } else {
        let hi = *vals.select_nth_unstable_by(mid, cmp).1;
        let lo = vals[..mid]
            .iter()
            .copied()
            .fold(f64::NEG_INFINITY, f64::max);
        0.5 * (lo + hi)
    }
}

/// Linear-interpolation percentile (matching `numpy.percentile`), `p` in `0.0..=100.0`.
pub fn percentile_f32(vals: &mut [f32], p: f64) -> f32 {
    if vals.is_empty() {
        return 0.0;
    }
    let n = vals.len();
    if n == 1 {
        return vals[0];
    }
    let pos = (p.clamp(0.0, 100.0) / 100.0) * ((n - 1) as f64);
    let lo_idx = pos.floor() as usize;
    let hi_idx = (lo_idx + 1).min(n - 1);
    let frac = (pos - lo_idx as f64) as f32;
    let cmp = |a: &f32, b: &f32| a.total_cmp(b);
    let lo = *vals.select_nth_unstable_by(lo_idx, cmp).1;
    if hi_idx == lo_idx {
        return lo;
    }
    let hi = vals[hi_idx..].iter().copied().fold(f32::INFINITY, f32::min);
    lo + frac * (hi - lo)
}

// ---------------------------------------------------------------- resize & blur

/// Separable bilinear resize of an H x W x C float32 image, matching OpenCV `INTER_LINEAR`.
pub fn bilinear_resize_hwc(
    src: &[f32],
    in_w: usize,
    in_h: usize,
    channels: usize,
    out_w: usize,
    out_h: usize,
) -> Vec<f32> {
    if in_w == out_w && in_h == out_h {
        return src.to_vec();
    }
    // Pass 1: vertical (in_h -> out_h)
    let mut tmp = vec![0.0f32; out_h * in_w * channels];
    let scale_y = (in_h as f64) / (out_h as f64);
    tmp.par_chunks_mut(in_w * channels)
        .enumerate()
        .for_each(|(oy, row_out)| {
            let cy = ((oy as f64 + 0.5) * scale_y - 0.5).clamp(0.0, (in_h - 1) as f64);
            let y0 = cy.floor() as usize;
            let y1 = (y0 + 1).min(in_h - 1);
            let wy = (cy - y0 as f64) as f32;
            let wy0 = 1.0 - wy;
            let r0 = &src[y0 * in_w * channels..(y0 + 1) * in_w * channels];
            let r1 = &src[y1 * in_w * channels..(y1 + 1) * in_w * channels];
            for i in 0..in_w * channels {
                row_out[i] = r0[i] * wy0 + r1[i] * wy;
            }
        });

    // Pass 2: horizontal (in_w -> out_w)
    let mut out = vec![0.0f32; out_h * out_w * channels];
    let scale_x = (in_w as f64) / (out_w as f64);
    let x_map: Vec<(usize, usize, f32)> = (0..out_w)
        .map(|ox| {
            let cx = ((ox as f64 + 0.5) * scale_x - 0.5).clamp(0.0, (in_w - 1) as f64);
            let x0 = cx.floor() as usize;
            let x1 = (x0 + 1).min(in_w - 1);
            (x0, x1, (cx - x0 as f64) as f32)
        })
        .collect();

    out.par_chunks_mut(out_w * channels)
        .enumerate()
        .for_each(|(oy, row_out)| {
            let row_in = &tmp[oy * in_w * channels..(oy + 1) * in_w * channels];
            for (ox, &(x0, x1, wx)) in x_map.iter().enumerate() {
                let wx0 = 1.0 - wx;
                for c in 0..channels {
                    row_out[ox * channels + c] =
                        row_in[x0 * channels + c] * wx0 + row_in[x1 * channels + c] * wx;
                }
            }
        });
    out
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BorderMode {
    /// SciPy `reflect` (d c b a | a b c d | d c b a) — default for `scipy.ndimage.gaussian_filter`.
    Reflect,
    /// SciPy `mirror` / OpenCV `BORDER_REFLECT_101` (d c b | a b c d | c b a).
    Mirror,
    /// Clamp to edge (`nearest`).
    Nearest,
}

#[inline]
fn border_index(mut idx: isize, len: usize, mode: BorderMode) -> usize {
    if len <= 1 {
        return 0;
    }
    let n = len as isize;
    match mode {
        BorderMode::Nearest => idx.clamp(0, n - 1) as usize,
        BorderMode::Reflect => {
            while idx < 0 || idx >= n {
                if idx < 0 {
                    idx = -idx - 1;
                } else {
                    idx = 2 * n - 1 - idx;
                }
            }
            idx as usize
        }
        BorderMode::Mirror => {
            while idx < 0 || idx >= n {
                if idx < 0 {
                    idx = -idx;
                } else {
                    idx = 2 * n - 2 - idx;
                }
            }
            idx as usize
        }
    }
}

fn gaussian_kernel_1d(sigma: f64, radius: usize) -> Vec<f32> {
    let mut k = vec![0.0f64; 2 * radius + 1];
    let inv2s2 = 1.0 / (2.0 * sigma * sigma);
    let mut sum = 0.0;
    for i in 0..=radius {
        let v = (-(i as f64 * i as f64) * inv2s2).exp();
        k[radius + i] = v;
        k[radius - i] = v;
    }
    for &v in &k {
        sum += v;
    }
    k.into_iter().map(|v| (v / sum) as f32).collect()
}

/// Separable 2D Gaussian blur on a single-channel `height x width` buffer.
pub fn gaussian_blur_2d(
    src: &[f32],
    width: usize,
    height: usize,
    sigma: f64,
    mode: BorderMode,
    radius_override: Option<usize>,
) -> Vec<f32> {
    if sigma <= 0.0 {
        return src.to_vec();
    }
    let radius = radius_override.unwrap_or_else(|| (4.0 * sigma + 0.5).floor() as usize);
    if radius == 0 {
        return src.to_vec();
    }
    let kernel = gaussian_kernel_1d(sigma, radius);
    let r = radius as isize;

    // Horizontal pass
    let mut tmp = vec![0.0f32; width * height];
    tmp.par_chunks_mut(width).enumerate().for_each(|(y, row_out)| {
        let row_in = &src[y * width..(y + 1) * width];
        for x in 0..width {
            let mut acc = 0.0f32;
            let xi = x as isize;
            if xi >= r && xi + r < width as isize {
                let start = (xi - r) as usize;
                for (ki, &kv) in kernel.iter().enumerate() {
                    acc += row_in[start + ki] * kv;
                }
            } else {
                for (ki, &kv) in kernel.iter().enumerate() {
                    let sx = border_index(xi + ki as isize - r, width, mode);
                    acc += row_in[sx] * kv;
                }
            }
            row_out[x] = acc;
        }
    });

    // Vertical pass
    let mut out = vec![0.0f32; width * height];
    out.par_chunks_mut(width).enumerate().for_each(|(y, row_out)| {
        let yi = y as isize;
        let rows: Vec<usize> = (0..kernel.len())
            .map(|ki| border_index(yi + ki as isize - r, height, mode))
            .collect();
        for x in 0..width {
            let mut acc = 0.0f32;
            for (ki, &kv) in kernel.iter().enumerate() {
                acc += tmp[rows[ki] * width + x] * kv;
            }
            row_out[x] = acc;
        }
    });
    out
}

/// Separable 2D Gaussian blur on an interleaved `H x W x 3` image.
pub fn gaussian_blur_hwc3(
    src: &[f32],
    width: usize,
    height: usize,
    sigma: f64,
    mode: BorderMode,
    radius_override: Option<usize>,
) -> Vec<f32> {
    if sigma <= 0.0 {
        return src.to_vec();
    }
    let npix = width * height;
    let mut out = vec![0.0f32; npix * 3];
    for c in 0..3 {
        let mut plane = vec![0.0f32; npix];
        for i in 0..npix {
            plane[i] = src[i * 3 + c];
        }
        let blurred = gaussian_blur_2d(&plane, width, height, sigma, mode, radius_override);
        for i in 0..npix {
            out[i * 3 + c] = blurred[i];
        }
    }
    out
}

// ---------------------------------------------------------------- morphology

pub fn disk_offsets(r: isize) -> Vec<(isize, isize)> {
    let mut out = Vec::new();
    for dy in -r..=r {
        for dx in -r..=r {
            if dx * dx + dy * dy <= r * r {
                out.push((dx, dy));
            }
        }
    }
    out
}

pub fn grey_erosion_offsets(
    src: &[f32],
    width: usize,
    height: usize,
    offsets: &[(isize, isize)],
) -> Vec<f32> {
    let mut out = vec![0.0f32; width * height];
    let w = width as isize;
    let h = height as isize;
    out.par_chunks_mut(width).enumerate().for_each(|(y, row)| {
        let yi = y as isize;
        for x in 0..width {
            let xi = x as isize;
            let mut m = f32::INFINITY;
            for &(dx, dy) in offsets {
                let sx = (xi + dx).clamp(0, w - 1) as usize;
                let sy = (yi + dy).clamp(0, h - 1) as usize;
                let v = src[sy * width + sx];
                if v < m {
                    m = v;
                }
            }
            row[x] = m;
        }
    });
    out
}

pub fn grey_dilation_offsets(
    src: &[f32],
    width: usize,
    height: usize,
    offsets: &[(isize, isize)],
) -> Vec<f32> {
    let mut out = vec![0.0f32; width * height];
    let w = width as isize;
    let h = height as isize;
    out.par_chunks_mut(width).enumerate().for_each(|(y, row)| {
        let yi = y as isize;
        for x in 0..width {
            let xi = x as isize;
            let mut m = f32::NEG_INFINITY;
            for &(dx, dy) in offsets {
                let sx = (xi + dx).clamp(0, w - 1) as usize;
                let sy = (yi + dy).clamp(0, h - 1) as usize;
                let v = src[sy * width + sx];
                if v > m {
                    m = v;
                }
            }
            row[x] = m;
        }
    });
    out
}

pub fn grey_erosion_box3(src: &[f32], width: usize, height: usize) -> Vec<f32> {
    // Separable 3x3 minimum filter
    let mut tmp = vec![0.0f32; width * height];
    tmp.par_chunks_mut(width).enumerate().for_each(|(y, row)| {
        let r = &src[y * width..(y + 1) * width];
        for x in 0..width {
            let xl = x.saturating_sub(1);
            let xr = (x + 1).min(width - 1);
            row[x] = r[xl].min(r[x]).min(r[xr]);
        }
    });
    let mut out = vec![0.0f32; width * height];
    out.par_chunks_mut(width).enumerate().for_each(|(y, row)| {
        let yt = y.saturating_sub(1);
        let yb = (y + 1).min(height - 1);
        let rt = &tmp[yt * width..(yt + 1) * width];
        let rc = &tmp[y * width..(y + 1) * width];
        let rb = &tmp[yb * width..(yb + 1) * width];
        for x in 0..width {
            row[x] = rt[x].min(rc[x]).min(rb[x]);
        }
    });
    out
}

pub fn maximum_filter_box(src: &[f32], width: usize, height: usize, half: usize) -> Vec<f32> {
    let mut tmp = vec![0.0f32; width * height];
    tmp.par_chunks_mut(width).enumerate().for_each(|(y, row)| {
        let r = &src[y * width..(y + 1) * width];
        for x in 0..width {
            let x0 = x.saturating_sub(half);
            let x1 = (x + half).min(width - 1);
            let mut m = f32::NEG_INFINITY;
            for v in &r[x0..=x1] {
                if *v > m {
                    m = *v;
                }
            }
            row[x] = m;
        }
    });
    let mut out = vec![0.0f32; width * height];
    out.par_chunks_mut(width).enumerate().for_each(|(y, row)| {
        let y0 = y.saturating_sub(half);
        let y1 = (y + half).min(height - 1);
        for x in 0..width {
            let mut m = f32::NEG_INFINITY;
            for yy in y0..=y1 {
                let v = tmp[yy * width + x];
                if v > m {
                    m = v;
                }
            }
            row[x] = m;
        }
    });
    out
}

pub fn median_filter_3x3(src: &[f32], width: usize, height: usize) -> Vec<f32> {
    let mut out = vec![0.0f32; width * height];
    for y in 0..height {
        let y0 = y.saturating_sub(1);
        let y2 = (y + 1).min(height - 1);
        for x in 0..width {
            let x0 = x.saturating_sub(1);
            let x2 = (x + 1).min(width - 1);
            let mut v = [
                src[y0 * width + x0],
                src[y0 * width + x],
                src[y0 * width + x2],
                src[y * width + x0],
                src[y * width + x],
                src[y * width + x2],
                src[y2 * width + x0],
                src[y2 * width + x],
                src[y2 * width + x2],
            ];
            v.sort_unstable_by(|a, b| a.total_cmp(b));
            out[y * width + x] = v[4];
        }
    }
    out
}

pub fn binary_erosion_box3(mask: &[bool], width: usize, height: usize) -> Vec<bool> {
    let mut out = vec![false; width * height];
    for y in 0..height {
        for x in 0..width {
            if x == 0 || y == 0 || x + 1 == width || y + 1 == height {
                out[y * width + x] = false;
                continue;
            }
            let mut all = true;
            'outer: for dy in -1isize..=1 {
                for dx in -1isize..=1 {
                    if !mask[((y as isize + dy) as usize) * width + (x as isize + dx) as usize] {
                        all = false;
                        break 'outer;
                    }
                }
            }
            out[y * width + x] = all;
        }
    }
    out
}

/// 4-connected component labeling of `mask`; returns `(labels, num_labels)` with 0 = false.
pub fn connected_components_4(mask: &[bool], width: usize, height: usize) -> (Vec<u32>, usize) {
    let mut labels = vec![0u32; width * height];
    let mut next_label = 0u32;
    let mut stack = Vec::new();
    for y in 0..height {
        for x in 0..width {
            let idx = y * width + x;
            if !mask[idx] || labels[idx] != 0 {
                continue;
            }
            next_label += 1;
            labels[idx] = next_label;
            stack.push((x, y));
            while let Some((cx, cy)) = stack.pop() {
                if cx > 0 {
                    let ni = cy * width + (cx - 1);
                    if mask[ni] && labels[ni] == 0 {
                        labels[ni] = next_label;
                        stack.push((cx - 1, cy));
                    }
                }
                if cx + 1 < width {
                    let ni = cy * width + (cx + 1);
                    if mask[ni] && labels[ni] == 0 {
                        labels[ni] = next_label;
                        stack.push((cx + 1, cy));
                    }
                }
                if cy > 0 {
                    let ni = (cy - 1) * width + cx;
                    if mask[ni] && labels[ni] == 0 {
                        labels[ni] = next_label;
                        stack.push((cx, cy - 1));
                    }
                }
                if cy + 1 < height {
                    let ni = (cy + 1) * width + cx;
                    if mask[ni] && labels[ni] == 0 {
                        labels[ni] = next_label;
                        stack.push((cx, cy + 1));
                    }
                }
            }
        }
    }
    (labels, next_label as usize)
}
