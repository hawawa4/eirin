//! Native ONNX Runtime (`ort`) AI background extraction (GraXpert BGE model 1.0.1) on the stack.
//!
//! Runs on the CPU, with ONNX Runtime linked into the binary (see `build_session`).

use std::path::Path;
use std::time::Instant;

use ort::session::builder::GraphOptimizationLevel;
use ort::session::Session;
use ort::value::TensorRef;
use rayon::prelude::*;

use crate::error::{Result, StageError};
use crate::fits::{read_fits, write_hwc_f32_fits};
use crate::image_io::{
    bilinear_resize_hwc, check_finite, gaussian_blur_hwc3,
    median_f32, BorderMode,
};
use crate::models::{fetch_bge_model, BGE_VERSION};

const MIN_MAD: f32 = 1e-6;

// ---------------------------------------------------------------- session builder

/// The model runs once, on a 256×256 picture: about 0.1 s on the CPU, which a GPU provider
/// cannot beat once its own start-up is counted (ROCm measured 1.2 s against the CPU's 0.5 s,
/// with the same result). So the CPU it is, with ONNX Runtime linked into the binary: nothing
/// to install, nothing to point at.
fn build_session(model_path: &Path) -> Result<Session> {
    Session::builder()
        .map_err(|e| StageError::new(format!("ort session builder: {e}")))?
        .with_optimization_level(GraphOptimizationLevel::Level3)
        .map_err(|e| StageError::new(format!("ort opt level: {e}")))?
        .commit_from_file(model_path)
        .map_err(|e| StageError::new(format!("ort load {}: {e}", model_path.display())))
}

fn channel_median_mad<F: FnMut(&str)>(
    hwc: &[f32],
    w: usize,
    h: usize,
    step: usize,
    stage: &str,
    mut log: F,
) -> ([f32; 3], [f32; 3]) {
    let mut med = [0.0f32; 3];
    let mut mad = [MIN_MAD; 3];
    for c in 0..3 {
        let mut vals = Vec::with_capacity((w / step + 1) * (h / step + 1));
        for y in (0..h).step_by(step) {
            for x in (0..w).step_by(step) {
                vals.push(hwc[(y * w + x) * 3 + c]);
            }
        }
        let m = median_f32(&mut vals);
        med[c] = m;
        let mut devs: Vec<f32> = vals.iter().map(|&v| (v - m).abs()).collect();
        let d = median_f32(&mut devs);
        if d.is_finite() && d > 0.0 {
            mad[c] = d;
        } else {
            mad[c] = MIN_MAD;
            log(&format!(
                "{stage}: WARNING: more than half of channel {c} is at one level ({m:.6}); using minimum spread"
            ));
        }
    }
    (med, mad)
}

// ---------------------------------------------------------------- BGE

const BGE_MODEL_SIZE: usize = 256;
const BGE_PAD: usize = 8;
const BGE_INNER: usize = BGE_MODEL_SIZE - 2 * BGE_PAD; // 240

fn bge_gaussian_blur(hwc: &[f32], w: usize, h: usize, sigma: f64) -> Vec<f32> {
    if sigma <= 0.0 {
        return hwc.to_vec();
    }
    let mut k = (sigma * 4.0).round() as isize;
    if k % 2 == 0 {
        k -= 1;
    }
    if k <= 1 {
        return hwc.to_vec();
    }
    gaussian_blur_hwc3(hwc, w, h, sigma, BorderMode::Mirror, Some((k / 2) as usize))
}

pub fn run_bge<F: FnMut(&str)>(
    src: &Path,
    dst: &Path,
    bg_dst: &Path,
    smoothing: f64,
    mut log: F,
) -> Result<()> {
    let model = fetch_bge_model(&mut log)?;
    let img_fits = read_fits(src)?;
    let w = img_fits.header.width;
    let h = img_fits.header.height;
    let img = img_fits.to_hwc()?;

    let t_load = Instant::now();
    let mut sess = build_session(&model)?;
    log(&format!("bge backend: CPU  (load {:.2}s)", t_load.elapsed().as_secs_f64()));

    let t0 = Instant::now();
    let shrunk = bilinear_resize_hwc(&img, w, h, 3, BGE_INNER, BGE_INNER);
    // Edge-pad by 8 px on each side -> 256x256
    let mut padded = vec![0.0f32; BGE_MODEL_SIZE * BGE_MODEL_SIZE * 3];
    for y in 0..BGE_MODEL_SIZE {
        let sy = (y as isize - BGE_PAD as isize).clamp(0, (BGE_INNER - 1) as isize) as usize;
        for x in 0..BGE_MODEL_SIZE {
            let sx = (x as isize - BGE_PAD as isize).clamp(0, (BGE_INNER - 1) as isize) as usize;
            let si = (sy * BGE_INNER + sx) * 3;
            let di = (y * BGE_MODEL_SIZE + x) * 3;
            padded[di..di + 3].copy_from_slice(&shrunk[si..si + 3]);
        }
    }

    let (med, mad) = channel_median_mad(&padded, BGE_MODEL_SIZE, BGE_MODEL_SIZE, 1, "bge", &mut log);
    let mut normed = vec![0.0f32; padded.len()];
    for i in 0..(BGE_MODEL_SIZE * BGE_MODEL_SIZE) {
        for c in 0..3 {
            normed[i * 3 + c] = ((padded[i * 3 + c] - med[c]) / mad[c] * 0.04).clamp(-1.0, 1.0);
        }
    }

    let input_tensor = TensorRef::from_array_view((
        [1usize, BGE_MODEL_SIZE, BGE_MODEL_SIZE, 3],
        normed.as_slice(),
    ))
    .map_err(|e| StageError::new(format!("bge tensor: {e}")))?;

    let outputs = sess
        .run(ort::inputs!["gen_input_image" => input_tensor])
        .map_err(|e| StageError::new(format!("bge inference: {e}")))?;
    let (_, out_slice) = outputs[0]
        .try_extract_tensor::<f32>()
        .map_err(|e| StageError::new(format!("bge output extract: {e}")))?;

    let mut bg_small: Vec<f32> = vec![0.0f32; BGE_MODEL_SIZE * BGE_MODEL_SIZE * 3];
    for i in 0..(BGE_MODEL_SIZE * BGE_MODEL_SIZE) {
        for c in 0..3 {
            bg_small[i * 3 + c] = out_slice[i * 3 + c] / 0.04 * mad[c] + med[c];
        }
    }

    if smoothing > 0.0 {
        bg_small = bge_gaussian_blur(&bg_small, BGE_MODEL_SIZE, BGE_MODEL_SIZE, smoothing * 20.0);
    }

    // Unpad 256 -> 240
    let mut unpadded = vec![0.0f32; BGE_INNER * BGE_INNER * 3];
    for y in 0..BGE_INNER {
        let src_off = ((y + BGE_PAD) * BGE_MODEL_SIZE + BGE_PAD) * 3;
        let dst_off = y * BGE_INNER * 3;
        unpadded[dst_off..dst_off + BGE_INNER * 3]
            .copy_from_slice(&bg_small[src_off..src_off + BGE_INNER * 3]);
    }
    let unpadded = bge_gaussian_blur(&unpadded, BGE_INNER, BGE_INNER, 3.0);
    let bg = bilinear_resize_hwc(&unpadded, BGE_INNER, BGE_INNER, 3, w, h);

    let mean: f64 = bg.par_iter().map(|&v| v as f64).sum::<f64>() / bg.len().max(1) as f64;
    let mean_f32 = mean as f32;
    let mut corrected = vec![0.0f32; img.len()];
    corrected
        .par_iter_mut()
        .zip(img.par_iter())
        .zip(bg.par_iter())
        .for_each(|((c, &iv), &bv)| {
            let v = iv - bv + mean_f32;
            *c = if v.is_finite() { v.clamp(0.0, 1.0) } else { v };
        });

    log(&format!(
        "bge done in {:.2}s (model {BGE_VERSION}, smoothing {smoothing})",
        t0.elapsed().as_secs_f64()
    ));
    check_finite(&corrected, "bge")?;
    check_finite(&bg, "bge")?;

    let (r1, r2) = rayon::join(
        || {
            write_hwc_f32_fits(
                dst,
                w,
                h,
                &corrected,
                Some(&img_fits.header),
                &[format!(
                    "GraXpert BGE {BGE_VERSION} smoothing {smoothing} via ort (CPU)"
                )],
            )
        },
        || {
            write_hwc_f32_fits(
                bg_dst,
                w,
                h,
                &bg,
                Some(&img_fits.header),
                &[format!(
                    "GraXpert BGE {BGE_VERSION} background model smoothing {smoothing}"
                )],
            )
        },
    );
    r1?;
    r2?;
    Ok(())
}
