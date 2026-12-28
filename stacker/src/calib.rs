//! Calibration (dark/bias/flat), pure-Rust master frame stacking from raw folders,
//! hot/cold pixel cosmetic correction, 2-pass RCD debayering, and IEEE 754 binary16 (f16) packing.

use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::time::UNIX_EPOCH;

use chrono::NaiveDate;
use rayon::prelude::*;
use sha1::{Digest, Sha1};

use crate::darks::{self, Survey, WARN_TEMP_DIFF};
use crate::error::{Result, StageError};
use crate::fits::{read_fits, write_mono_f32_fits};
use crate::image_io::median_f32;
use crate::paths::{logs_dir, resolve_path};

pub const MASTERS_DIR: &str = "masters";

#[derive(Debug, Clone, Default)]
pub struct Calibration {
    pub dark: Option<PathBuf>,
    pub bias: Option<PathBuf>,
    pub flats: Option<PathBuf>,
    pub rebuilt: bool,
}

pub fn masters_dir(work: &Path) -> PathBuf {
    resolve_path(work).join(MASTERS_DIR)
}

pub fn master_path(work: &Path, kind: &str) -> PathBuf {
    let name = match kind {
        "bias" => "master_bias.fit",
        "dark" => "master_dark.fit",
        "flats" => "master_flat.fit",
        _ => "master.fit",
    };
    masters_dir(work).join(name)
}

pub fn what_kind(kind: &str) -> &'static str {
    match kind {
        "bias" => "bias frames",
        "dark" => "darks",
        "flats" => "flats",
        _ => "calibration frames",
    }
}

pub fn frame_files(folder: &Path) -> Vec<PathBuf> {
    darks::list_subs(folder, "*.fit")
}

pub fn survey_of(src: &Path) -> Result<Survey> {
    if src.is_dir() {
        survey_folder(src, &frame_files(src))
    } else {
        darks::survey(&[src.to_path_buf()])
    }
}

fn survey_folder(src: &Path, files: &[PathBuf]) -> Result<Survey> {
    if files.is_empty() {
        return Err(StageError::new(format!(
            "no FITS files (*.fit, *.fits, *.fts) in {}",
            src.display()
        )));
    }
    darks::survey(files)
}

fn parse_day(text: &str) -> Option<NaiveDate> {
    let t = text.trim();
    let fmts = ["%Y-%m-%d", "%Y/%m/%d", "%d/%m/%Y", "%d/%m/%y", "%Y.%m.%d", "%d.%m.%Y", "%Y%m%d"];
    let cand1 = if t.len() >= 10 { &t[..10] } else { t };
    for cand in [cand1, t] {
        for fmt in fmts {
            if let Ok(d) = NaiveDate::parse_from_str(cand, fmt) {
                return Some(d);
            }
        }
    }
    None
}

pub fn check_calib(kind: &str, lights: &Survey, frames: &Survey) -> (Vec<String>, Vec<String>) {
    let what = what_kind(kind);
    let mut errors = Vec::new();
    let mut warnings = Vec::new();
    let fmt_sizes = |s: &Survey| {
        s.sizes
            .iter()
            .map(|(w, h)| format!("{w}x{h}"))
            .collect::<Vec<_>>()
            .join(" and ")
    };

    if frames.sizes.len() > 1 {
        errors.push(format!(
            "the {what} do not all have the same size ({} pixels)",
            fmt_sizes(frames)
        ));
    } else if let (Some(ls), Some(fs)) = (lights.size(), frames.size()) {
        if ls != fs {
            errors.push(format!(
                "the {what} are {} pixels and the lights {}: calibration frames must come from the same camera, with the same binning and region of interest",
                fmt_sizes(frames),
                fmt_sizes(lights)
            ));
        }
    }
    if let (Some(lb), Some(fb)) = (&lights.bayer, &frames.bayer) {
        if !lb.eq_ignore_ascii_case(fb) {
            errors.push(format!(
                "the {what} have Bayer pattern {fb} and the lights {lb}: they do not come from the same camera, or one of them was flipped or cropped"
            ));
        }
    }
    if let Some(lg) = lights.gain() {
        if !frames.gains.is_empty() && frames.gains.iter().any(|&g| (g - lg).abs() >= 0.01) {
            let gs = frames.gains.iter().map(|g| format!("{g}")).collect::<Vec<_>>().join(", ");
            warnings.push(format!(
                "the {what} were taken at gain {gs} and the lights at gain {lg}; the bias level and noise differ between gains"
            ));
        }
    }
    if let Some(lo) = lights.offset() {
        if !frames.offsets.is_empty() && frames.offsets.iter().any(|&o| (o - lo).abs() >= 0.01) {
            let os = frames.offsets.iter().map(|o| format!("{o}")).collect::<Vec<_>>().join(", ");
            warnings.push(format!(
                "the {what} were taken at offset {os} and the lights at offset {lo}; the bias level will not match"
            ));
        }
    }
    if kind == "dark" {
        if let Some(le) = lights.exposure() {
            if !frames.exposures.is_empty() && frames.exposures.iter().any(|&e| (e - le).abs() >= 0.01) {
                let es = frames.exposures.iter().map(|e| format!("{e} s")).collect::<Vec<_>>().join(", ");
                warnings.push(format!(
                    "the darks are {es} and the lights {le} s; dark current grows with exposure, so hot pixels and amp glow will be over- or under-subtracted"
                ));
            }
        }
        if let (Some(lt), Some(ft)) = (lights.temp_median, frames.temp_median) {
            let diff = (ft - lt).abs();
            if diff > WARN_TEMP_DIFF {
                warnings.push(format!(
                    "the darks are {diff:.1} C from the lights' median temperature (more than {WARN_TEMP_DIFF} C); dark current and hot pixels may not match"
                ));
            }
        }
    }
    if kind == "flats" && !lights.filters.is_empty() && !frames.filters.is_empty() && frames.filters != lights.filters {
        warnings.push(format!(
            "the flats were taken through filter {} and the lights through {}; flats must be taken through the same filter",
            frames.filters.join(", "),
            lights.filters.join(", ")
        ));
    }
    if kind == "flats" && !lights.dates.is_empty() && !frames.dates.is_empty() {
        let fdays: Vec<NaiveDate> = frames.dates.iter().filter_map(|d| parse_day(d)).collect();
        let ldays: Vec<NaiveDate> = lights.dates.iter().filter_map(|d| parse_day(d)).collect();
        if !fdays.is_empty() && !ldays.is_empty() {
            let gap = fdays
                .iter()
                .flat_map(|f| ldays.iter().map(move |l| (*f - *l).num_days().abs()))
                .min()
                .unwrap_or(0);
            if gap > 1 {
                warnings.push(format!(
                    "the flats were taken {gap} days from the lights; dust moves and the camera may have been turned in between"
                ));
            }
        }
    }
    (errors, warnings)
}

pub fn describe_calib(src: &Path, sv: &Survey, lights: Option<&Survey>) -> String {
    let head = if src.is_dir() {
        format!("{} frames in {}", sv.count, src.display())
    } else {
        format!("master {}", src.display())
    };
    let mut parts = Vec::new();
    if !sv.exposures.is_empty() {
        let s = sv
            .exposures
            .iter()
            .map(|&e| if e < 1.0 { format!("{} ms", e * 1000.0) } else { format!("{e} s") })
            .collect::<Vec<_>>()
            .join(", ");
        parts.push(s);
    }
    if !sv.gains.is_empty() {
        parts.push(format!(
            "gain {}",
            sv.gains.iter().map(|g| format!("{g}")).collect::<Vec<_>>().join(", ")
        ));
    }
    if !sv.offsets.is_empty() {
        parts.push(format!(
            "offset {}",
            sv.offsets.iter().map(|o| format!("{o}")).collect::<Vec<_>>().join(", ")
        ));
    }
    if !sv.filters.is_empty() {
        parts.push(format!("filter {}", sv.filters.join(", ")));
    }
    if let Some(tm) = sv.temp_median {
        let mut t = if sv.temp_min == sv.temp_max {
            format!("{tm:.1} C")
        } else {
            format!("{:.1} to {:.1} C", sv.temp_min.unwrap(), sv.temp_max.unwrap())
        };
        if let Some(lt) = lights.and_then(|l| l.temp_median) {
            t.push_str(&format!(" ({:+.1} C from the lights)", tm - lt));
        }
        parts.push(t);
    }
    if !sv.dates.is_empty() {
        if sv.dates.len() == 1 {
            parts.push(sv.dates[0].clone());
        } else {
            parts.push(format!("{} to {}", sv.dates[0], sv.dates.last().unwrap()));
        }
    }
    if parts.is_empty() {
        head
    } else {
        format!("{head}: {}", parts.join(", "))
    }
}

/// Pure-Rust Winsorized sigma-clipped master stacking for bias, dark, or flat frames.
/// For flats, subtracts `master_bias` (if given) and applies multiplicative normalization per frame.
pub fn stack_master_frames(
    kind: &str,
    files: &[PathBuf],
    out_path: &Path,
    master_bias: Option<&Path>,
) -> Result<()> {
    if files.is_empty() {
        return Err(StageError::new(format!("no {kind} frames to stack")));
    }
    let bias_data: Option<Vec<f32>> = if kind == "flats" {
        if let Some(bp) = master_bias {
            Some(read_fits(bp)?.data)
        } else {
            None
        }
    } else {
        None
    };

    let first = read_fits(&files[0])?;
    let w = first.header.width;
    let h = first.header.height;
    let npix = w * h;
    if first.header.channels != 1 {
        return Err(StageError::new(format!(
            "{}: expected 2D monochrome/CFA calibration frame, got {} channels",
            files[0].display(),
            first.header.channels
        )));
    }
    let ref_hdr = first.header.clone();

    let mut frames: Vec<Vec<f32>> = files
        .par_iter()
        .map(|p| -> Result<Vec<f32>> {
            let mut img = read_fits(p)?;
            if img.header.width != w || img.header.height != h || img.header.channels != 1 {
                return Err(StageError::new(format!(
                    "{}: calibration frame dimensions {}x{}x{} do not match {}x{}x1",
                    p.display(),
                    img.header.width,
                    img.header.height,
                    img.header.channels,
                    w,
                    h
                )));
            }
            if let Some(ref b) = bias_data {
                for (v, &bv) in img.data.iter_mut().zip(b.iter()) {
                    *v = (*v - bv).max(0.0);
                }
            }
            Ok(img.data)
        })
        .collect::<Result<Vec<_>>>()?;

    // For flats: multiplicative normalization to match first frame's median (like Siril -norm=mul)
    if kind == "flats" {
        let mut ref_med = {
            let mut s: Vec<f32> = frames[0].iter().step_by(8).copied().collect();
            median_f32(&mut s)
        };
        if ref_med <= 1e-6 {
            ref_med = 1.0;
        }
        frames.par_iter_mut().for_each(|f| {
            let mut s: Vec<f32> = f.iter().step_by(8).copied().collect();
            let m = median_f32(&mut s);
            if m > 1e-6 {
                let scale = ref_med / m;
                for v in f.iter_mut() {
                    *v *= scale;
                }
            }
        });
    }

    let n = frames.len();
    let mut out = vec![0.0f32; npix];
    out.par_iter_mut().enumerate().for_each(|(i, dst)| {
        if n <= 2 {
            let sum: f32 = frames.iter().map(|f| f[i]).sum();
            *dst = sum / n as f32;
            return;
        }
        // Winsorized sigma clipping (sigma_low = 3, sigma_high = 3)
        let mut center = 0.0f32;
        let mut m2 = 0.0f32;
        for (k, f) in frames.iter().enumerate() {
            let v = f[i];
            let d = v - center;
            center += d / (k + 1) as f32;
            m2 += d * (v - center);
        }
        let inv_n = 1.0 / n as f32;
        let mut sigma = (m2 * inv_n).max(0.0).sqrt();
        for _ in 0..8 {
            if sigma < 1e-7 {
                break;
            }
            let lo = center - 1.5 * sigma;
            let hi = center + 1.5 * sigma;
            let mut nc = 0.0f32;
            let mut nm2 = 0.0f32;
            for (k, f) in frames.iter().enumerate() {
                let vc = f[i].clamp(lo, hi);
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
            *dst = center;
            return;
        }
        let lo = center - 3.0 * sigma;
        let hi = center + 3.0 * sigma;
        let mut sum = 0.0f32;
        let mut cnt = 0usize;
        for f in &frames {
            let v = f[i];
            if v >= lo && v <= hi {
                sum += v;
                cnt += 1;
            }
        }
        *dst = if cnt > 0 { sum / cnt as f32 } else { center };
    });

    write_mono_f32_fits(
        out_path,
        w,
        h,
        &out,
        Some(&ref_hdr),
        Some(n),
        &[format!("eirin-stack master_{kind} Winsorized stack ({n} frames)")],
    )
}

pub(crate) fn hash_frame_identity(h: &mut Sha1, path: &Path, name: &Path) -> Result<()> {
    let metadata = fs::metadata(path)
        .map_err(|e| StageError::new(format!("cannot inspect {}: {e}", path.display())))?;
    let name = name.as_os_str().as_encoded_bytes();
    h.update((name.len() as u64).to_le_bytes());
    h.update(name);
    h.update(metadata.len().to_le_bytes());
    let mtime = metadata.modified()?.duration_since(UNIX_EPOCH);
    h.update([u8::from(mtime.is_ok())]);
    let elapsed = mtime.unwrap_or_else(|e| e.duration());
    h.update(elapsed.as_nanos().to_le_bytes());

    // On Unix, ctime also catches in-place writes when a copy restores the old mtime.
    #[cfg(unix)]
    {
        use std::os::unix::fs::MetadataExt;
        h.update(metadata.dev().to_le_bytes());
        h.update(metadata.ino().to_le_bytes());
        h.update(metadata.ctime().to_le_bytes());
        h.update(metadata.ctime_nsec().to_le_bytes());
    }
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        h.update(metadata.creation_time().to_le_bytes());
    }
    Ok(())
}

fn master_params_json(
    kind: &str,
    folder: &Path,
    files: &[PathBuf],
    bias: Option<&Path>,
) -> Result<serde_json::Value> {
    let mut h = Sha1::new();
    for p in files {
        hash_frame_identity(&mut h, p, p.strip_prefix(folder).unwrap_or(p))?;
    }
    if let Some(b) = bias {
        hash_frame_identity(&mut h, b, b)?;
    }
    let digest = hex::encode(h.finalize());
    let mut map = serde_json::Map::new();
    map.insert("frames".into(), serde_json::Value::String(folder.display().to_string()));
    map.insert("count".into(), serde_json::Value::Number((files.len() as u64).into()));
    map.insert("digest".into(), serde_json::Value::String(digest));
    if kind == "flats" {
        map.insert(
            "bias".into(),
            serde_json::Value::String(
                bias.map(|b| b.display().to_string())
                    .unwrap_or_else(|| "none".into()),
            ),
        );
    }
    Ok(serde_json::Value::Object(map))
}

fn master_record_path(work: &Path, kind: &str) -> Result<PathBuf> {
    let name = match kind {
        "bias" => "master_bias",
        "dark" => "master_dark",
        "flats" => "master_flat",
        _ => "master",
    };
    Ok(logs_dir(work)?.join(format!("{name}.params.json")))
}

fn read_master_record(work: &Path, kind: &str) -> Option<serde_json::Value> {
    let p = master_record_path(work, kind).ok()?;
    let text = fs::read_to_string(p).ok()?;
    let v: serde_json::Value = serde_json::from_str(&text).ok()?;
    v.get("params").cloned()
}

fn write_master_record(work: &Path, kind: &str, params: &serde_json::Value) -> Result<()> {
    let p = master_record_path(work, kind)?;
    let rec = serde_json::json!({
        "stage": format!("master_{kind}"),
        "darkroom": env!("CARGO_PKG_VERSION"),
        "params": params,
    });
    crate::paths::write_bytes_atomic(
        &p,
        (serde_json::to_string_pretty(&rec).unwrap() + "\n").as_bytes(),
    )
}

pub fn was_folder(work: Option<&Path>, kind: &str, src: &Path) -> bool {
    if src.is_dir() {
        return true;
    }
    if src.exists() {
        return false;
    }
    let Some(w) = work else { return false };
    read_master_record(w, kind)
        .and_then(|v| v.get("frames").and_then(|s| s.as_str()).map(|s| s == src.to_string_lossy()))
        .unwrap_or(false)
}

pub fn prepare<F: FnMut(&str)>(
    work: Option<&Path>,
    lights: Option<&Survey>,
    dark: Option<&Path>,
    bias: Option<&Path>,
    flats: Option<&Path>,
    dark_matched: bool,
    force: bool,
    mut log: F,
) -> Result<Calibration> {
    let mut sources: BTreeMap<&str, PathBuf> = BTreeMap::new();
    if let Some(p) = bias { sources.insert("bias", resolve_path(p)); }
    if let Some(p) = dark { sources.insert("dark", resolve_path(p)); }
    if let Some(p) = flats { sources.insert("flats", resolve_path(p)); }

    let flat_folder = sources
        .get("flats")
        .map(|p| was_folder(work, "flats", p))
        .unwrap_or(false);
    let bias_unused = sources.contains_key("bias") && sources.contains_key("dark") && !flat_folder;

    let mut errors = Vec::new();
    let mut masters: BTreeMap<&str, PathBuf> = BTreeMap::new();
    let mut todo = Vec::new();

    for kind in ["bias", "dark", "flats"] {
        let Some(src) = sources.get(kind) else { continue };
        if kind == "bias" && bias_unused {
            log("bias: not used; the lights get the dark subtracted, which contains the bias, and there are no raw flats to calibrate with it");
            continue;
        }
        if !src.exists() {
            if let Some(w) = work {
                let out = master_path(w, kind);
                let old = read_master_record(w, kind);
                if out.is_file()
                    && old
                        .as_ref()
                        .and_then(|v| v.get("frames"))
                        .and_then(|s| s.as_str())
                        == Some(src.to_string_lossy().as_ref())
                {
                    log(&format!(
                        "{kind}: {} is not available; using {}, built from it earlier",
                        src.display(),
                        out.display()
                    ));
                    masters.insert(kind, out);
                    continue;
                }
            }
            errors.push(format!(
                "{} not found: {} (is the drive connected?)",
                what_kind(kind),
                src.display()
            ));
            continue;
        }
        let files = src.is_dir().then(|| frame_files(src));
        let survey = match &files {
            Some(files) => survey_folder(src, files),
            None => survey_of(src),
        };
        let sv = match survey {
            Ok(s) => Some(s),
            Err(e) => {
                if files.is_some() {
                    errors.push(e.to_string());
                    continue;
                }
                log(&format!("WARNING: cannot check the {} against the lights: {e}", what_kind(kind)));
                None
            }
        };
        if let (Some(ref s), Some(ls)) = (sv, lights) {
            let (err, mut warn) = check_calib(kind, ls, s);
            if kind == "dark" && dark_matched {
                warn.retain(|w| !w.starts_with("the darks are"));
            }
            errors.extend(err);
            for w in warn {
                log(&format!("WARNING: {w}"));
            }
        }
        let Some(files) = files else {
            masters.insert(kind, src.clone());
            continue;
        };
        let Some(w) = work else {
            return Err(StageError::new(format!(
                "cannot build a master from {} without a work directory",
                src.display()
            )));
        };
        let out = master_path(w, kind);
        let flat_bias = if kind == "flats" {
            masters.get("bias").map(PathBuf::as_path)
        } else {
            None
        };
        // Fingerprint the new bias when it is ready, before using it to build the flat.
        let params = if kind == "flats" && todo.iter().any(|(k, _, _, _)| *k == "bias") {
            None
        } else {
            Some(master_params_json(kind, src, &files, flat_bias)?)
        };
        let up_to_date = !force
            && out.is_file()
            && params.as_ref().is_some_and(|p| read_master_record(w, kind).as_ref() == Some(p));
        if up_to_date {
            log(&format!(
                "{kind}: {} is up to date ({} frames from {})",
                out.display(),
                files.len(),
                src.display()
            ));
        } else {
            log(&format!(
                "{kind}: stacking {} frames from {} into {}",
                files.len(),
                src.display(),
                out.file_name().unwrap_or_default().to_string_lossy()
            ));
            todo.push((kind, src.clone(), files, params));
        }
        masters.insert(kind, out);
    }

    if !errors.is_empty() {
        return Err(StageError::new(format!(
            "calibration: {}",
            errors.join("\ncalibration: ")
        )));
    }
    if todo.iter().any(|(k, _, _, _)| *k == "flats") && !masters.contains_key("bias") {
        log("WARNING: the flats are stacked without a bias, so the master flat keeps the camera's bias level and corrects vignetting and dust too weakly");
    }

    let rebuilt = !todo.is_empty();
    if rebuilt {
        let w = work.unwrap();
        fs::create_dir_all(masters_dir(w))?;
        for (kind, src, files, params) in todo {
            let out = master_path(w, kind);
            let bias_for_flat = if kind == "flats" {
                masters.get("bias").map(|p| p.as_path())
            } else {
                None
            };
            let params = match params {
                Some(p) => p,
                None => master_params_json(kind, &src, &files, bias_for_flat)?,
            };
            stack_master_frames(kind, &files, &out, bias_for_flat)?;
            write_master_record(w, kind, &params)?;
            log(&format!("masters: built {}", out.display()));
        }
    }

    Ok(Calibration {
        rebuilt,
        dark: masters.get("dark").cloned(),
        flats: masters.get("flats").cloned(),
        bias: if masters.contains_key("dark") {
            None
        } else {
            masters.get("bias").cloned()
        },
    })
}

// ---------------------------------------------------------------- CFA f16, RCD debayer, CalibrationContext

#[inline]
pub fn f32_to_f16(v: f32) -> u16 {
    half::f16::from_f32(v.clamp(-65504.0, 65504.0)).to_bits()
}

#[inline]
pub fn f16_to_f32(h: u16) -> f32 {
    half::f16::from_bits(h).to_f32()
}

#[cfg(target_arch = "aarch64")]
#[target_feature(enable = "fp16")]
unsafe fn pack_cfa_f16_neon(src: &[f32], dst: &mut [u16]) {
    let n = src.len();
    let mut i = 0usize;
    let lo_v = [-65504.0f32; 4];
    let hi_v = [65504.0f32; 4];
    let sp = src.as_ptr();
    let dp = dst.as_mut_ptr();
    let chunks = n / 8;
    if chunks > 0 {
        let rem = chunks;
        core::arch::asm!(
            "ldr q2, [{lo}]",
            "ldr q3, [{hi}]",
            "2:",
            "ldp q0, q1, [{sp}], #32",
            "fmaxnm v0.4s, v0.4s, v2.4s",
            "fminnm v0.4s, v0.4s, v3.4s",
            "fmaxnm v1.4s, v1.4s, v2.4s",
            "fminnm v1.4s, v1.4s, v3.4s",
            "fcvtn  v0.4h, v0.4s",
            "fcvtn2 v0.8h, v1.4s",
            "str q0, [{dp}], #16",
            "subs {rem}, {rem}, #1",
            "b.ne 2b",
            lo = in(reg) lo_v.as_ptr(),
            hi = in(reg) hi_v.as_ptr(),
            sp = inout(reg) sp => _,
            dp = inout(reg) dp => _,
            rem = inout(reg) rem => _,
            out("v0") _,
            out("v1") _,
            out("v2") _,
            out("v3") _,
            options(nostack),
        );
        i = chunks * 8;
    }
    while i < n {
        dst[i] = f32_to_f16(src[i]);
        i += 1;
    }
}

/// x86 version of `f32_to_f16` for whole slices, with the F16C instruction (8 values at a time).
/// Clamps to the f16 range first, as `f32_to_f16` does, and rounds to nearest even.
#[cfg(target_arch = "x86_64")]
#[target_feature(enable = "avx,f16c")]
unsafe fn pack_cfa_f16_f16c(src: &[f32], dst: &mut [u16]) {
    use std::arch::x86_64::*;
    let n = src.len().min(dst.len());
    let chunks = n / 8;
    let lo = _mm256_set1_ps(-65504.0);
    let hi = _mm256_set1_ps(65504.0);
    for i in 0..chunks {
        let v = _mm256_loadu_ps(src.as_ptr().add(i * 8));
        // max/min return their second operand when one is NaN, so a NaN stays NaN.
        let c = _mm256_min_ps(hi, _mm256_max_ps(lo, v));
        let h = _mm256_cvtps_ph::<{ _MM_FROUND_TO_NEAREST_INT }>(c);
        _mm_storeu_si128(dst.as_mut_ptr().add(i * 8) as *mut __m128i, h);
    }
    for i in chunks * 8..n {
        dst[i] = f32_to_f16(src[i]);
    }
}

/// `f32_to_f16` on every value of `src` into `dst` (same length), with the CPU's
/// conversion instruction when it has one.
pub fn pack_cfa_f16_into(src: &[f32], dst: &mut [u16]) {
    debug_assert_eq!(src.len(), dst.len());
    #[cfg(target_arch = "aarch64")]
    {
        if std::arch::is_aarch64_feature_detected!("fp16") {
            // SAFETY: fp16 checked above; the NEON loop writes src.len() values and
            // dst.len() == src.len().
            unsafe { pack_cfa_f16_neon(src, dst) };
            return;
        }
    }
    #[cfg(target_arch = "x86_64")]
    {
        if std::arch::is_x86_feature_detected!("avx") && std::arch::is_x86_feature_detected!("f16c") {
            // SAFETY: avx and f16c checked above.
            unsafe { pack_cfa_f16_f16c(src, dst) };
            return;
        }
    }
    for (d, &v) in dst.iter_mut().zip(src) {
        *d = f32_to_f16(v);
    }
}

pub fn pack_cfa_f16(cfa: &[f32]) -> Vec<u16> {
    let mut out = vec![0u16; cfa.len()];
    pack_cfa_f16_into(cfa, &mut out);
    out
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BayerPattern {
    Rggb = 0,
    Grbg = 1,
    Gbrg = 2,
    Bggr = 3,
}

impl BayerPattern {
    pub fn parse(s: &str) -> Option<Self> {
        match s.trim().to_ascii_uppercase().as_str() {
            "RGGB" => Some(Self::Rggb),
            "GRBG" => Some(Self::Grbg),
            "GBRG" => Some(Self::Gbrg),
            "BGGR" => Some(Self::Bggr),
            _ => None,
        }
    }

    #[inline]
    pub fn color(self, x: usize, y: usize) -> u8 {
        let px = x & 1;
        let py = y & 1;
        match self {
            Self::Rggb => match (py, px) { (0, 0) => 0, (1, 1) => 2, _ => 1 },
            Self::Grbg => match (py, px) { (0, 1) => 0, (1, 0) => 2, _ => 1 },
            Self::Gbrg => match (py, px) { (1, 0) => 0, (0, 1) => 2, _ => 1 },
            Self::Bggr => match (py, px) { (1, 1) => 0, (0, 0) => 2, _ => 1 },
        }
    }

    pub fn as_u32(self) -> u32 {
        self as u32
    }
}

/// 2-pass RCD (directional color-difference) demosaicing on a source row band `[band_y0 .. band_y0 + band_h)`.
pub fn debayer_rcd_band_f16(
    cfa: &[u16],
    w: usize,
    h: usize,
    band_y0: usize,
    band_h: usize,
    bayer: BayerPattern,
) -> Vec<[f32; 3]> {
    debayer_rcd_rows_f16(cfa, 0, w, h, band_y0, band_h, bayer)
}

/// The same as [`debayer_rcd_band_f16`], but `rows` holds only frame rows
/// `[rows_y0 .. rows_y0 + rows.len() / w)`. Reads are clamped to the frame first, as for a full
/// frame, then to the rows held; with a margin of a few rows around the band the result is
/// identical to debayering the full frame.
pub fn debayer_rcd_rows_f16(
    rows: &[u16],
    rows_y0: usize,
    w: usize,
    h: usize,
    band_y0: usize,
    band_h: usize,
    bayer: BayerPattern,
) -> Vec<[f32; 3]> {
    let rows_h = (rows.len() / w).max(1) as isize;
    let at = |ix: isize, iy: isize| -> f32 {
        let cx = ix.clamp(0, (w - 1) as isize) as usize;
        let cy = iy.clamp(0, (h - 1) as isize);
        let ly = (cy - rows_y0 as isize).clamp(0, rows_h - 1) as usize;
        f16_to_f32(rows[ly * w + cx])
    };
    let mut green = vec![0.0f32; band_h * w];
    let eps = 1e-6f32;

    for dy in 0..band_h {
        let y = band_y0 + dy;
        let iy = y as isize;
        for x in 0..w {
            let ix = x as isize;
            let c = at(ix, iy);
            if bayer.color(x, y) == 1 {
                green[dy * w + x] = c;
                continue;
            }
            let n1 = at(ix, iy - 1);
            let s1 = at(ix, iy + 1);
            let w1 = at(ix - 1, iy);
            let e1 = at(ix + 1, iy);
            let n2 = at(ix, iy - 2);
            let s2 = at(ix, iy + 2);
            let w2 = at(ix - 2, iy);
            let e2 = at(ix + 2, iy);
            let nw = at(ix - 1, iy - 1);
            let ne = at(ix + 1, iy - 1);
            let sw = at(ix - 1, iy + 1);
            let se = at(ix + 1, iy + 1);

            let dv = (n1 - s1) * (n1 - s1)
                + (2.0 * c - n2 - s2) * (2.0 * c - n2 - s2) * 0.5
                + 0.5 * ((nw - sw) * (nw - sw) + (ne - se) * (ne - se));
            let dh = (w1 - e1) * (w1 - e1)
                + (2.0 * c - w2 - e2) * (2.0 * c - w2 - e2) * 0.5
                + 0.5 * ((nw - ne) * (nw - ne) + (sw - se) * (sw - se));

            let g_v = 0.5 * (n1 + s1) + 0.25 * (2.0 * c - n2 - s2);
            let g_h = 0.5 * (w1 + e1) + 0.25 * (2.0 * c - w2 - e2);
            let wv = 1.0 / (dv + eps);
            let wh = 1.0 / (dh + eps);
            let g = (wv * g_v + wh * g_h) / (wv + wh);
            let g_min = n1.min(s1).min(w1.min(e1));
            let g_max = n1.max(s1).max(w1.max(e1));
            green[dy * w + x] = g.clamp(g_min * 0.5, (g_max * 1.5).max(g_max + 1e-5));
        }
    }

    let at_g = |ix: isize, iy: isize| -> f32 {
        let cx = ix.clamp(0, (w - 1) as isize) as usize;
        let cy = (iy - band_y0 as isize).clamp(0, (band_h - 1) as isize) as usize;
        green[cy * w + cx]
    };

    let mut rgb = vec![[0.0f32; 3]; band_h * w];
    for dy in 0..band_h {
        let y = band_y0 + dy;
        let iy = y as isize;
        for x in 0..w {
            let ix = x as isize;
            let g = green[dy * w + x];
            let c = at(ix, iy);
            let col = bayer.color(x, y);
            let (r, b) = if col == 0 || col == 2 {
                let d_nw = at(ix - 1, iy - 1) - at_g(ix - 1, iy - 1);
                let d_ne = at(ix + 1, iy - 1) - at_g(ix + 1, iy - 1);
                let d_sw = at(ix - 1, iy + 1) - at_g(ix - 1, iy + 1);
                let d_se = at(ix + 1, iy + 1) - at_g(ix + 1, iy + 1);
                let dp = (d_nw - d_se) * (d_nw - d_se);
                let dq = (d_ne - d_sw) * (d_ne - d_sw);
                let wp = 1.0 / (dp + eps);
                let wq = 1.0 / (dq + eps);
                let opp_diff = (wp * 0.5 * (d_nw + d_se) + wq * 0.5 * (d_ne + d_sw)) / (wp + wq);
                let opp = (g + opp_diff).max(0.0);
                if col == 0 { (c, opp) } else { (opp, c) }
            } else {
                let d_w = at(ix - 1, iy) - at_g(ix - 1, iy);
                let d_e = at(ix + 1, iy) - at_g(ix + 1, iy);
                let d_n = at(ix, iy - 1) - at_g(ix, iy - 1);
                let d_s = at(ix, iy + 1) - at_g(ix, iy + 1);
                let h_val = (g + 0.5 * (d_w + d_e)).max(0.0);
                let v_val = (g + 0.5 * (d_n + d_s)).max(0.0);
                if bayer.color(x + 1, y) == 0 {
                    (h_val, v_val)
                } else {
                    (v_val, h_val)
                }
            };
            rgb[dy * w + x] = [r, g, b];
        }
    }
    rgb
}

pub struct CalibrationContext {
    pub width: usize,
    pub height: usize,
    pub bayer: BayerPattern,
    pub dark: Option<Vec<f32>>,
    pub bias: Option<Vec<f32>>,
    pub flat_norm: Option<Vec<f32>>,
    pub bad_pixels: Vec<usize>,
}

#[inline(always)]
fn median_small(nb: &[f32; 4], n: usize) -> f32 {
    match n {
        4 => {
            let a0 = nb[0].min(nb[1]);
            let b0 = nb[0].max(nb[1]);
            let c0 = nb[2].min(nb[3]);
            let d0 = nb[2].max(nb[3]);
            0.5 * (a0.max(c0) + b0.min(d0))
        }
        3 => nb[0].max(nb[1]).min(nb[1].max(nb[2])).min(nb[0].max(nb[2])),
        2 => 0.5 * (nb[0] + nb[1]),
        1 => nb[0],
        _ => 0.0,
    }
}

impl CalibrationContext {
    pub fn new(
        width: usize,
        height: usize,
        bayer: BayerPattern,
        dark: Option<Vec<f32>>,
        bias: Option<Vec<f32>>,
        flat: Option<Vec<f32>>,
        cc_sigma: f32,
    ) -> Result<Self> {
        let npix = width * height;
        if let Some(ref d) = dark {
            if d.len() != npix {
                return Err(StageError::new(format!(
                    "master dark size {} does not match lights {width}x{height}",
                    d.len()
                )));
            }
        }
        if let Some(ref b) = bias {
            if b.len() != npix {
                return Err(StageError::new(format!(
                    "master bias size {} does not match lights {width}x{height}",
                    b.len()
                )));
            }
        }
        let flat_norm = if let Some(fl) = flat {
            if fl.len() != npix {
                return Err(StageError::new(format!(
                    "master flat size {} does not match lights {width}x{height}",
                    fl.len()
                )));
            }
            let mut plane_meds = [1.0f32; 4];
            for sub in 0..4 {
                let sy = sub / 2;
                let sx = sub % 2;
                let mut sample = Vec::with_capacity(npix / 16);
                for y in (sy..height).step_by(4) {
                    for x in (sx..width).step_by(4) {
                        let v = fl[y * width + x];
                        if v.is_finite() && v > 1e-6 {
                            sample.push(v);
                        }
                    }
                }
                let m = median_f32(&mut sample);
                plane_meds[sub] = if m > 1e-6 { m } else { 1.0 };
            }
            let mut norm = vec![1.0f32; npix];
            for y in 0..height {
                for x in 0..width {
                    let sub = (y & 1) * 2 + (x & 1);
                    let v = fl[y * width + x] / plane_meds[sub];
                    norm[y * width + x] = if v.is_finite() && v > 0.05 { v } else { 1.0 };
                }
            }
            Some(norm)
        } else {
            None
        };

        let mut bad_pixels = Vec::new();
        if let Some(ref d) = dark {
            if cc_sigma > 0.0 {
                for sub in 0..4 {
                    let sy = sub / 2;
                    let sx = sub % 2;
                    let mut sample = Vec::with_capacity(npix / 16);
                    for y in (sy..height).step_by(4) {
                        for x in (sx..width).step_by(4) {
                            let v = d[y * width + x];
                            if v.is_finite() {
                                sample.push(v);
                            }
                        }
                    }
                    let med = median_f32(&mut sample);
                    let mut devs: Vec<f32> = sample.iter().map(|&v| (v - med).abs()).collect();
                    let sigma = 1.4826 * median_f32(&mut devs);
                    if sigma > 1e-7 {
                        let hi = med + cc_sigma * sigma;
                        let lo = med - cc_sigma * sigma;
                        for y in (sy..height).step_by(2) {
                            for x in (sx..width).step_by(2) {
                                let idx = y * width + x;
                                let v = d[idx];
                                if v > hi || v < lo {
                                    bad_pixels.push(idx);
                                }
                            }
                        }
                    }
                }
            }
        }

        bad_pixels.sort_unstable();

        Ok(Self {
            width,
            height,
            bayer,
            dark,
            bias,
            flat_norm,
            bad_pixels,
        })
    }

    pub fn calibrate_cfa(&self, cfa: &mut [f32]) {
        if let Some(ref d) = self.dark {
            for (v, &dv) in cfa.iter_mut().zip(d.iter()) {
                *v = (*v - dv).max(0.0);
            }
        } else if let Some(ref b) = self.bias {
            for (v, &bv) in cfa.iter_mut().zip(b.iter()) {
                *v = (*v - bv).max(0.0);
            }
        }
        if let Some(ref fl) = self.flat_norm {
            for (v, &fv) in cfa.iter_mut().zip(fl.iter()) {
                *v /= fv;
            }
        }
        let w = self.width;
        let h = self.height;
        if !self.bad_pixels.is_empty() && w >= 4 && h >= 4 {
            let mut replacements = Vec::with_capacity(self.bad_pixels.len());
            for &idx in &self.bad_pixels {
                let y = idx / w;
                let x = idx % w;
                let rep = if x >= 2 && x + 2 < w && y >= 2 && y + 2 < h {
                    let nb = [cfa[idx - 2], cfa[idx + 2], cfa[idx - 2 * w], cfa[idx + 2 * w]];
                    median_small(&nb, 4)
                } else {
                    let mut nb = [0.0f32; 4];
                    let mut n = 0;
                    if x >= 2 { nb[n] = cfa[idx - 2]; n += 1; }
                    if x + 2 < w { nb[n] = cfa[idx + 2]; n += 1; }
                    if y >= 2 { nb[n] = cfa[idx - 2 * w]; n += 1; }
                    if y + 2 < h { nb[n] = cfa[idx + 2 * w]; n += 1; }
                    median_small(&nb, n)
                };
                replacements.push(rep);
            }
            for (&idx, rep) in self.bad_pixels.iter().zip(replacements) {
                cfa[idx] = rep;
            }
        }
    }

    /// Calibrate a row window `[src_y0 .. src_y0 + src_rows)` in place, fixing bad pixels
    /// inside `[valid_y0 .. valid_y0 + valid_rows)`. When `src_y0 = valid_y0.saturating_sub(2)`
    /// and `src_y0 + src_rows = (valid_y0 + valid_rows + 2).min(self.height)`, the calibrated
    /// pixels in `[valid_y0 .. valid_y0 + valid_rows)` are bit-for-bit identical to
    /// [`Self::calibrate_cfa`] on the full frame.
    pub fn calibrate_cfa_rows(
        &self,
        cfa: &mut [f32],
        src_y0: usize,
        src_rows: usize,
        valid_y0: usize,
        valid_rows: usize,
    ) {
        let w = self.width;
        let h = self.height;
        let off = src_y0 * w;
        let len = src_rows * w;
        debug_assert_eq!(cfa.len(), len);

        if let Some(ref d) = self.dark {
            for (v, &dv) in cfa.iter_mut().zip(&d[off..off + len]) {
                *v = (*v - dv).max(0.0);
            }
        } else if let Some(ref b) = self.bias {
            for (v, &bv) in cfa.iter_mut().zip(&b[off..off + len]) {
                *v = (*v - bv).max(0.0);
            }
        }
        if let Some(ref fl) = self.flat_norm {
            for (v, &fv) in cfa.iter_mut().zip(&fl[off..off + len]) {
                *v /= fv;
            }
        }
        if !self.bad_pixels.is_empty() && w >= 4 && h >= 4 && valid_rows > 0 {
            let lo_idx = valid_y0 * w;
            let hi_idx = (valid_y0 + valid_rows) * w;
            let start = self.bad_pixels.partition_point(|&idx| idx < lo_idx);
            let end = self.bad_pixels.partition_point(|&idx| idx < hi_idx);
            if start < end {
                let mut replacements = Vec::with_capacity(end - start);
                for &idx in &self.bad_pixels[start..end] {
                    let y = idx / w;
                    let x = idx % w;
                    let local = idx - off;
                    let mut nb = [0.0f32; 4];
                    let mut n = 0;
                    if x >= 2 { nb[n] = cfa[local - 2]; n += 1; }
                    if x + 2 < w { nb[n] = cfa[local + 2]; n += 1; }
                    if y >= 2 { nb[n] = cfa[local - 2 * w]; n += 1; }
                    if y + 2 < h { nb[n] = cfa[local + 2 * w]; n += 1; }
                    let rep = median_small(&nb, n);
                    replacements.push((local, rep));
                }
                for (local, rep) in replacements {
                    cfa[local] = rep;
                }
            }
        }
    }
}

pub fn cfa_channel_stats(cfa: &[f32], w: usize, h: usize, bayer: BayerPattern) -> ([f32; 3], [f32; 3]) {
    // Subsample large frames on a 16-pixel grid (~32k–65k samples per channel: standard
    // error of the median < 0.005 sigma) while keeping a 4-pixel grid on small test frames.
    let step = cfa_stats_step(w, h);
    let est = (w / step + 1) * (h / step + 1);
    let mut chans = [
        Vec::with_capacity(est),
        Vec::with_capacity(est * 2),
        Vec::with_capacity(est),
    ];
    let c00 = bayer.color(0, 0) as usize;
    let c10 = bayer.color(1, 0) as usize;
    let c01 = bayer.color(0, 1) as usize;
    let c11 = bayer.color(1, 1) as usize;
    for y in (0..h).step_by(step) {
        let row0 = &cfa[y * w..(y + 1) * w];
        let has_y1 = y + 1 < h;
        let row1 = if has_y1 { &cfa[(y + 1) * w..(y + 2) * w] } else { row0 };
        for x in (0..w).step_by(step) {
            let v00 = row0[x];
            if v00.is_finite() { chans[c00].push(v00); }
            if x + 1 < w {
                let v10 = row0[x + 1];
                if v10.is_finite() { chans[c10].push(v10); }
            }
            if has_y1 {
                let v01 = row1[x];
                if v01.is_finite() { chans[c01].push(v01); }
                if x + 1 < w {
                    let v11 = row1[x + 1];
                    if v11.is_finite() { chans[c11].push(v11); }
                }
            }
        }
    }
    channel_stats_from_samples(&mut chans)
}

/// The step between the pixels that `cfa_channel_stats` samples, in both directions.
pub fn cfa_stats_step(w: usize, h: usize) -> usize {
    if w * h >= 2_000_000 { 16 } else { 4 }
}

/// Median and MAD of each colour from the samples of `cfa_channel_stats`. The samples are
/// overwritten. The result does not depend on the order of the samples.
pub fn channel_stats_from_samples(chans: &mut [Vec<f32>; 3]) -> ([f32; 3], [f32; 3]) {
    let mut meds = [0.0f32; 3];
    let mut mads = [1e-5f32; 3];
    for c in 0..3 {
        let m = median_f32(&mut chans[c]);
        meds[c] = m;
        for v in &mut chans[c] {
            *v = (*v - m).abs();
        }
        let d = median_f32(&mut chans[c]);
        mads[c] = if d > 1e-6 { d } else { 1e-6 };
    }
    (meds, mads)
}
