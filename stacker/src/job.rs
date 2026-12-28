//! `eirin-stack job --spec job.json`: the interface Eirin drives.
//!
//! The spec (JSON, written by Eirin) lists the subs and says what to make: the stack, then
//! optionally a background-extracted copy (BGE) and a colour-calibrated copy (SPCC). Progress
//! comes back as JSON lines on stdout, one event per line:
//!
//! ```text
//! {"event":"start","version":"0.1.0","subs":981}
//! {"event":"framing","mode":"min","detail":"..."}
//! {"event":"step","step":"analyze","label":"Measuring frames","done":120,"total":981}
//! {"event":"log","msg":"..."}
//! {"event":"frames","total":981,"registered":975,"kept":826,"backend":"wgpu Vulkan (...)","frames":[...]}
//! {"event":"output","kind":"stack","path":"...","width":1905,"height":3579,"stackcnt":826}
//! {"event":"warning","step":"color","msg":"..."}
//! {"event":"error","step":"stack","msg":"..."}
//! {"event":"done","ok":true,"seconds":161.2}
//! ```
//!
//! Exit status 0 = the stack was made (a failed BGE or SPCC is a warning), 1 = it failed,
//! 2 = the spec is unusable. Each output is written under a temporary name in `work_dir` and
//! moved to its final path when its step is complete, so a killed job never leaves a partial
//! file there.

use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use serde::Deserialize;
use serde_json::{json, Value};

use crate::color::{run_color, ColorParams};
use crate::error::{Result, StageError};
use crate::fitscards::{find_card, format_card, read_cards, set_cards, CardValue};
use crate::register::Framing;
use crate::stack::{run_stack, Interp, Overflow, StackConfig, StackProgress, Weighting};

pub const SPEC_VERSION: u32 = 1;

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Spec {
    pub version: u32,
    pub subs: Vec<PathBuf>,
    pub work_dir: PathBuf,
    #[serde(default)]
    pub calibration: Calibration,
    #[serde(default)]
    pub stack: StackSpec,
    #[serde(default)]
    pub bge: BgeSpec,
    #[serde(default)]
    pub color: ColorSpec,
    pub outputs: Outputs,
    /// Cards copied from the first sub's header into every output (darkroom's writers keep only
    /// an allowlist), e.g. TELESCOP, CREATOR, INSTRUME.
    #[serde(default)]
    pub copy_keys: Vec<String>,
    /// Cards set on every output.
    #[serde(default)]
    pub keywords: Vec<Keyword>,
}

/// Master calibration frames (paths), all optional.
#[derive(Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Calibration {
    pub dark: Option<PathBuf>,
    pub flat: Option<PathBuf>,
    pub bias: Option<PathBuf>,
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields, default)]
pub struct StackSpec {
    /// "min" (the largest rectangle 90% of the kept frames cover: no ragged edges or empty
    /// corners), "max" (everything any frame covers), "mosaic" (plate-solve every frame onto one canvas, then crop to the data), or
    /// "auto" (mosaic when the subs' pointings spread over more than a quarter of the field, else min).
    pub framing: String,
    /// Mosaic only: "rotate" (largest rectangle with data, at any angle), "rect" (upright), "none".
    pub mosaic_crop: String,
    pub keep: Keep,
    /// "noise" | "wfwhm" | "nbstars" | "none".
    pub weighting: String,
    /// Edge blend in pixels; None = 64 for mosaics, 0 otherwise.
    pub feather: Option<f32>,
    pub drizzle: usize,
    pub pixfrac: f32,
    pub cpu: bool,
}

impl Default for StackSpec {
    fn default() -> Self {
        Self {
            framing: "min".into(),
            mosaic_crop: "rotate".into(),
            keep: Keep::default(),
            weighting: "noise".into(),
            feather: None,
            drizzle: 1,
            pixfrac: 0.8,
            cpu: false,
        }
    }
}

/// Frame filters: keep the best N% of the frames by each measure (100 = off).
#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields, default)]
pub struct Keep {
    pub fwhm: f64,
    pub round: f64,
    pub bkg: f64,
    pub stars: f64,
}

impl Default for Keep {
    fn default() -> Self {
        Self { fwhm: 100.0, round: 100.0, bkg: 100.0, stars: 100.0 }
    }
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields, default)]
pub struct BgeSpec {
    pub enabled: bool,
    pub smoothing: f64,
}

impl Default for BgeSpec {
    fn default() -> Self {
        Self { enabled: false, smoothing: 0.1 }
    }
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields, default)]
pub struct ColorSpec {
    pub enabled: bool,
    /// SPCC sensor and filter names (Siril's SPCC database). Required when enabled: the binary
    /// never guesses them.
    pub sensor: String,
    pub filter: String,
    pub whiteref: String,
    pub narrowband: Option<String>,
    /// None = FOCALLEN / XPIXSZ of the first sub.
    pub focal_mm: Option<f64>,
    pub pixel_um: Option<f64>,
}

impl Default for ColorSpec {
    fn default() -> Self {
        Self {
            enabled: false,
            sensor: String::new(),
            filter: String::new(),
            whiteref: "Average Spiral Galaxy".into(),
            narrowband: None,
            focal_mm: None,
            pixel_um: None,
        }
    }
}

/// Final paths. `stack` is required; `bge` / `color` when that step is enabled.
#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Outputs {
    pub stack: PathBuf,
    pub bge: Option<PathBuf>,
    pub color: Option<PathBuf>,
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Keyword {
    pub key: String,
    pub value: Value,
    #[serde(default)]
    pub comment: Option<String>,
}

/// Writes events as JSON lines to stdout; shared with the progress thread.
#[derive(Clone)]
pub struct Emitter {
    out: Arc<Mutex<Box<dyn Write + Send>>>,
}

impl Emitter {
    pub fn stdout() -> Self {
        Self::new(Box::new(std::io::stdout()))
    }
    pub fn new(w: Box<dyn Write + Send>) -> Self {
        Self { out: Arc::new(Mutex::new(w)) }
    }
    pub fn emit(&self, ev: Value) {
        if let Ok(mut o) = self.out.lock() {
            let _ = writeln!(o, "{ev}");
            let _ = o.flush();
        }
    }
    fn log(&self, msg: &str) {
        self.emit(json!({"event": "log", "msg": msg}));
    }
    fn step(&self, step: &str, label: &str) {
        self.emit(json!({"event": "step", "step": step, "label": label}));
    }
    fn warning(&self, step: &str, msg: &str) {
        self.emit(json!({"event": "warning", "step": step, "msg": msg}));
    }
}

/// Read, check and run a spec file; returns the exit status.
pub fn run_job_file(path: &Path) -> i32 {
    let em = Emitter::stdout();
    let spec = match std::fs::read(path)
        .map_err(|e| StageError::new(format!("reading {}: {e}", path.display())))
        .and_then(|b| serde_json::from_slice::<Spec>(&b).map_err(|e| StageError::new(format!("job spec: {e}"))))
        .and_then(|s| check_spec(&s).map(|_| s))
    {
        Ok(s) => s,
        Err(e) => {
            em.emit(json!({"event": "error", "step": "spec", "msg": e.to_string()}));
            em.emit(json!({"event": "done", "ok": false, "seconds": 0.0}));
            return 2;
        }
    };
    if run_job(&spec, &em) { 0 } else { 1 }
}

pub fn check_spec(s: &Spec) -> Result<()> {
    if s.version != SPEC_VERSION {
        return Err(StageError::new(format!("job spec version {} (this build reads {SPEC_VERSION})", s.version)));
    }
    if s.subs.len() < 2 {
        return Err(StageError::new("at least 2 subs are needed"));
    }
    if !matches!(s.stack.framing.as_str(), "min" | "max" | "mosaic" | "auto") {
        return Err(StageError::new(format!("stack.framing {:?}: use min, max, mosaic or auto", s.stack.framing)));
    }
    if !matches!(s.stack.mosaic_crop.as_str(), "rotate" | "rect" | "none") {
        return Err(StageError::new(format!("stack.mosaic_crop {:?}: use rotate, rect or none", s.stack.mosaic_crop)));
    }
    if Weighting::parse(&s.stack.weighting).is_none() {
        return Err(StageError::new(format!("stack.weighting {:?}: use noise, wfwhm, nbstars or none", s.stack.weighting)));
    }
    for (name, v) in [("fwhm", s.stack.keep.fwhm), ("round", s.stack.keep.round), ("bkg", s.stack.keep.bkg), ("stars", s.stack.keep.stars)] {
        if !(v > 0.0 && v <= 100.0) {
            return Err(StageError::new(format!("stack.keep.{name} must be in (0, 100], got {v}")));
        }
    }
    if !matches!(s.stack.drizzle, 1 | 2) {
        return Err(StageError::new("stack.drizzle must be 1 or 2"));
    }
    if !(0.1..=1.0).contains(&s.stack.pixfrac) {
        return Err(StageError::new("stack.pixfrac must be in [0.1, 1]"));
    }
    if s.bge.enabled && !(0.0..=1.0).contains(&s.bge.smoothing) {
        return Err(StageError::new("bge.smoothing must be in [0, 1]"));
    }
    if s.bge.enabled && s.outputs.bge.is_none() {
        return Err(StageError::new("outputs.bge is needed when bge is enabled"));
    }
    if s.color.enabled {
        if s.color.sensor.trim().is_empty() || s.color.filter.trim().is_empty() {
            return Err(StageError::new("color.sensor and color.filter are needed when color is enabled"));
        }
        if s.outputs.color.is_none() {
            return Err(StageError::new("outputs.color is needed when color is enabled"));
        }
        if let Some(nb) = &s.color.narrowband {
            crate::config::parse_narrowband(nb)?;
        }
    }
    for k in &s.keywords {
        format_card(&k.key, &card_value(&k.value)?, k.comment.as_deref())?;
    }
    Ok(())
}

fn card_value(v: &Value) -> Result<CardValue> {
    Ok(match v {
        Value::String(s) => CardValue::Str(s.clone()),
        Value::Bool(b) => CardValue::Bool(*b),
        Value::Number(n) if n.is_i64() => CardValue::Int(n.as_i64().unwrap_or_default()),
        Value::Number(n) => CardValue::Float(n.as_f64().unwrap_or(f64::NAN)),
        _ => return Err(StageError::new(format!("keyword value {v}: use a string, number or boolean"))),
    })
}

/// Runs the job; false when the stack could not be made.
pub fn run_job(spec: &Spec, em: &Emitter) -> bool {
    let t0 = Instant::now();
    em.emit(json!({"event": "start", "version": env!("CARGO_PKG_VERSION"), "subs": spec.subs.len()}));
    let ok = match run_steps(spec, em) {
        Ok(()) => true,
        Err((step, e)) => {
            em.emit(json!({"event": "error", "step": step, "msg": e.to_string()}));
            false
        }
    };
    em.emit(json!({"event": "done", "ok": ok, "seconds": (t0.elapsed().as_secs_f64() * 10.0).round() / 10.0}));
    ok
}

type StepResult<T> = std::result::Result<T, (&'static str, StageError)>;

fn at<T>(step: &'static str, r: Result<T>) -> StepResult<T> {
    r.map_err(|e| (step, e))
}

/// Optics for plate solving: the spec's values, else the first sub's FOCALLEN / XPIXSZ.
fn optics(spec: &Spec) -> (Option<f64>, Option<f64>) {
    let hdr = crate::fits::read_header(&spec.subs[0]).ok();
    let focal = spec.color.focal_mm.or_else(|| hdr.as_ref().and_then(|h| h.get_f64("FOCALLEN"))).filter(|v| *v > 0.0);
    let pixel = spec.color.pixel_um.or_else(|| hdr.as_ref().and_then(|h| h.get_f64("XPIXSZ"))).filter(|v| *v > 0.0);
    (focal, pixel)
}

fn run_steps(spec: &Spec, em: &Emitter) -> StepResult<()> {
    at("setup", std::fs::create_dir_all(&spec.work_dir).map_err(StageError::from))?;
    for p in &spec.subs {
        if !p.is_file() {
            return Err(("setup", StageError::new(format!("sub not found: {}", p.display()))));
        }
    }
    let (focal, pixel) = optics(spec);

    // Framing.
    let mut mode = spec.stack.framing.clone();
    if mode == "auto" || mode == "mosaic" {
        let spread = match (focal, pixel) {
            (Some(f), Some(p)) => crate::mosaic::detect(&spec.subs, f, p),
            _ => None,
        };
        let detail = spread.as_ref().map(|s| s.describe()).unwrap_or_else(|| "no pointing or optics in the headers".into());
        if mode == "auto" {
            mode = if spread.as_ref().is_some_and(|s| s.is_mosaic) { "mosaic" } else { "min" }.into();
        }
        if mode == "mosaic" && (focal.is_none() || pixel.is_none()) {
            return Err(("stack", StageError::new("mosaic needs the focal length and pixel size (FOCALLEN / XPIXSZ, or color.focal_mm / pixel_um)")));
        }
        em.emit(json!({"event": "framing", "mode": mode, "detail": detail}));
    } else {
        em.emit(json!({"event": "framing", "mode": mode, "detail": ""}));
    }
    let mosaic = mode == "mosaic";
    let framing = match mode.as_str() {
        "min" => Framing::Min,
        _ => Framing::Max,
    };

    // Cards for every output.
    let mut cards = Vec::new();
    if !spec.copy_keys.is_empty() {
        let (sub_cards, _) = at("setup", read_cards(&spec.subs[0]))?;
        for k in &spec.copy_keys {
            if let Some(c) = find_card(&sub_cards, k) {
                cards.push(format!("{c:<80}"));
            }
        }
    }
    for k in &spec.keywords {
        cards.push(at("setup", card_value(&k.value).and_then(|v| format_card(&k.key, &v, k.comment.as_deref())))?);
    }

    // Stack.
    let progress = Arc::new(StackProgress::default());
    let total = spec.subs.len();
    let stop = Arc::new(AtomicBool::new(false));
    em.emit(json!({"event": "step", "step": "analyze", "label": "Measuring frames", "done": 0, "total": total}));
    let ticker = {
        let (em, progress, stop) = (em.clone(), Arc::clone(&progress), Arc::clone(&stop));
        std::thread::spawn(move || {
            let mut last = 0;
            while !stop.load(Ordering::Relaxed) {
                std::thread::sleep(Duration::from_millis(500));
                let done = progress.pass1_done.load(Ordering::Relaxed);
                if done != last && done <= total && !stop.load(Ordering::Relaxed) {
                    em.emit(json!({"event": "step", "step": "analyze", "label": "Measuring frames", "done": done, "total": total}));
                    last = done;
                }
                if done >= total {
                    break;
                }
            }
        })
    };
    let tmp_stack = spec.work_dir.join("stack.fit");
    let cfg = StackConfig {
        subs: spec.subs.clone(),
        out: tmp_stack.clone(),
        dark: spec.calibration.dark.clone(),
        dark_candidates: Vec::new(),
        bias: spec.calibration.bias.clone(),
        flat: spec.calibration.flat.clone(),
        bayer_override: None,
        framing,
        interp: Interp::Bicubic,
        keep_fwhm: spec.stack.keep.fwhm,
        keep_round: spec.stack.keep.round,
        keep_bkg: spec.stack.keep.bkg,
        keep_stars: spec.stack.keep.stars,
        sigma_low: 3.0,
        sigma_high: 3.0,
        cc_sigma: 3.0,
        force_cpu: spec.stack.cpu,
        ram_budget_bytes: ram_budget(),
        overflow: overflow(),
        mosaic,
        focal: focal.unwrap_or(0.0),
        pixel: pixel.unwrap_or(0.0),
        drizzle: spec.stack.drizzle,
        pixfrac: spec.stack.pixfrac,
        weighting: Weighting::parse(&spec.stack.weighting).unwrap_or(Weighting::Noise),
        feather_px: spec.stack.feather.unwrap_or(if mosaic { 64.0 } else { 0.0 }),
        progress: Some(Arc::clone(&progress)),
    };
    let mut phase = 0;
    let summary = run_stack(&cfg, |m| {
        if m.starts_with("WARNING") {
            em.warning("stack", m.trim_start_matches("WARNING:").trim());
        } else {
            em.log(m);
        }
        // Step changes follow the stack's own log lines.
        if phase == 0 && m.starts_with("pass 1") {
            phase = 1;
            stop.store(true, Ordering::Relaxed);
            em.step("register", if mosaic { "Plate solving frames" } else { "Registering frames" });
        } else if phase <= 1 && m.starts_with("canvas:") {
            phase = 2;
            em.step("stack", "Stacking");
        }
    });
    stop.store(true, Ordering::Relaxed);
    let _ = ticker.join();
    let summary = at("stack", summary)?;
    em.emit(json!({
        "event": "frames",
        "total": summary.total_subs,
        "registered": summary.registered,
        "kept": summary.stacked,
        "backend": summary.backend,
        "frames": summary.frames,
    }));

    if mosaic && spec.stack.mosaic_crop != "none" {
        em.step("crop", "Cropping to the data");
        let full = spec.work_dir.join("stack_full.fit");
        at("crop", crate::mosaic::crop_to_data(&tmp_stack, &full, &spec.stack.mosaic_crop, |m| em.log(m)))?;
        let _ = std::fs::remove_file(&full);
    }
    // LIVETIME: the sum of the kept subs' exposures (the writer multiplies the first sub's
    // exposure by the count, which is wrong when exposures differ).
    let livetime: f64 = summary
        .frames
        .iter()
        .filter(|f| f.kept)
        .filter_map(|f| crate::fits::read_header(&f.file).ok())
        .filter_map(|h| h.get_f64("EXPTIME").or_else(|| h.get_f64("EXPOSURE")))
        .sum();
    if livetime > 0.0 {
        cards.push(at("stack", format_card("LIVETIME", &CardValue::Float(livetime), Some("Total exposure of the stacked subs (s)")))?);
    }
    at("stack", set_cards(&tmp_stack, &cards))?;
    at("stack", publish(&tmp_stack, &spec.outputs.stack))?;
    emit_output(em, "stack", &spec.outputs.stack);
    let mut color_src = spec.outputs.stack.clone();

    // Background extraction.
    if spec.bge.enabled {
        em.step("bge", "Extracting the background");
        let dst = spec.outputs.bge.clone().unwrap_or_default();
        let tmp = spec.work_dir.join("bge.fit");
        let tmp_bg = spec.work_dir.join("bge_background.fit");
        let res = crate::onnx::run_bge(&spec.outputs.stack, &tmp, &tmp_bg, spec.bge.smoothing, |m| em.log(m))
            .and_then(|_| set_cards(&tmp, &cards))
            .and_then(|_| publish(&tmp, &dst));
        let _ = std::fs::remove_file(&tmp_bg);
        match res {
            Ok(()) => {
                emit_output(em, "bge", &dst);
                color_src = dst;
            }
            Err(e) => em.warning("bge", &format!("background extraction failed: {e}")),
        }
    }

    // Colour calibration.
    if spec.color.enabled {
        em.step("color", "Colour calibration (SPCC)");
        let dst = spec.outputs.color.clone().unwrap_or_default();
        let tmp = spec.work_dir.join("spcc.fit");
        let drizzle = spec.stack.drizzle.max(1) as f64;
        let res = match (focal, pixel) {
            (Some(f), Some(p)) => {
                let cp = ColorParams {
                    sensor: spec.color.sensor.clone(),
                    filter: spec.color.filter.clone(),
                    focal: f,
                    pixel: p / drizzle,
                    whiteref: spec.color.whiteref.clone(),
                    narrowband: spec.color.narrowband.clone().unwrap_or_else(|| "none".into()),
                };
                run_color(&color_src, &tmp, &cp, |m| em.log(m))
                    .and_then(|_| set_cards(&tmp, &cards))
                    .and_then(|_| publish(&tmp, &dst))
            }
            _ => Err(StageError::new("no focal length or pixel size (FOCALLEN / XPIXSZ, or color.focal_mm / pixel_um)")),
        };
        match res {
            Ok(()) => emit_output(em, "color", &dst),
            Err(e) => em.warning("color", &format!("colour calibration failed, the uncalibrated result is kept: {e}")),
        }
    }
    Ok(())
}

fn emit_output(em: &Emitter, kind: &str, path: &Path) {
    let hdr = crate::fits::read_header(path).ok();
    em.emit(json!({
        "event": "output",
        "kind": kind,
        "path": path,
        "width": hdr.as_ref().map(|h| h.width),
        "height": hdr.as_ref().map(|h| h.height),
        "stackcnt": hdr.as_ref().and_then(|h| h.get_f64("STACKCNT")).map(|v| v.round() as i64),
    }));
}

/// Move a finished file to its final path (a copy then rename when they are on different disks).
/// An existing file at `dst` is never overwritten.
fn publish(tmp: &Path, dst: &Path) -> Result<()> {
    if dst.exists() {
        return Err(StageError::new(format!("{} already exists", dst.display())));
    }
    if let Some(parent) = dst.parent() {
        std::fs::create_dir_all(parent)?;
    }
    if std::fs::rename(tmp, dst).is_ok() {
        return Ok(());
    }
    let part = crate::paths::temp_beside(dst);
    std::fs::copy(tmp, &part)
        .and_then(|_| std::fs::rename(&part, dst))
        .map_err(|e| {
            let _ = std::fs::remove_file(&part);
            StageError::new(format!("moving the result to {}: {e}", dst.display()))
        })?;
    let _ = std::fs::remove_file(tmp);
    Ok(())
}

/// RAM for the frames in pass 1 (f16 CFA): EIRIN_STACK_RAM_GB, else half the machine's RAM
/// (at most 64 GB, at least 4 GB).
fn ram_budget() -> usize {
    if let Some(g) = std::env::var("EIRIN_STACK_RAM_GB")
        .ok()
        .and_then(|v| v.trim().parse::<f64>().ok())
        .filter(|g| g.is_finite() && *g >= 0.0)
    {
        return (g * 1e9) as usize;
    }
    let total = total_ram_bytes().unwrap_or(32_000_000_000);
    (total / 2).clamp(4_000_000_000, 64_000_000_000)
}

#[cfg(target_os = "linux")]
fn total_ram_bytes() -> Option<usize> {
    let s = std::fs::read_to_string("/proc/meminfo").ok()?;
    let kb: usize = s.lines().find(|l| l.starts_with("MemTotal:"))?.split_whitespace().nth(1)?.parse().ok()?;
    Some(kb * 1024)
}

#[cfg(not(target_os = "linux"))]
fn total_ram_bytes() -> Option<usize> {
    None
}

fn overflow() -> Overflow {
    match std::env::var("EIRIN_STACK_OVERFLOW").ok().as_deref().map(str::trim) {
        Some("tempfile") => Overflow::TempFile,
        Some("subs") => Overflow::ReadSubs,
        _ => Overflow::for_platform(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn spec_json(extra: &str) -> String {
        format!(
            r#"{{"version":1,"subs":["a.fit","b.fit"],"work_dir":"/tmp/w","outputs":{{"stack":"/tmp/s.fit"}}{extra}}}"#
        )
    }

    #[test]
    fn minimal_spec_parses_with_defaults() {
        let s: Spec = serde_json::from_str(&spec_json("")).unwrap();
        check_spec(&s).unwrap();
        assert_eq!(s.stack.framing, "min");
        assert_eq!(s.stack.weighting, "noise");
        assert!(!s.bge.enabled && !s.color.enabled);
    }

    #[test]
    fn rejects_bad_specs() {
        let bad = [
            r#","stack":{"framing":"cog"}"#,
            r#","stack":{"weighting":"loud"}"#,
            r#","stack":{"keep":{"fwhm":0}}"#,
            r#","bge":{"enabled":true}"#,
            r#","color":{"enabled":true,"sensor":"ZWO Seestar S50","filter":"","whiteref":"x"}"#,
            r#","keywords":[{"key":"NAXIS","value":3}]"#,
            r#","keywords":[{"key":"A","value":[1]}]"#,
        ];
        for b in bad {
            let parsed: std::result::Result<Spec, _> = serde_json::from_str(&spec_json(b));
            let ok = parsed.map(|s| check_spec(&s).is_ok()).unwrap_or(false);
            assert!(!ok, "accepted {b}");
        }
        // Unknown fields are refused, so a typo in Eirin's spec is not silently ignored.
        assert!(serde_json::from_str::<Spec>(&spec_json(r#","stak":{}"#)).is_err());
        let mut s: Spec = serde_json::from_str(&spec_json("")).unwrap();
        s.version = 2;
        assert!(check_spec(&s).is_err());
    }

    #[test]
    fn keyword_values_map_to_cards() {
        assert_eq!(card_value(&json!("stack")).unwrap(), CardValue::Str("stack".into()));
        assert_eq!(card_value(&json!(3)).unwrap(), CardValue::Int(3));
        assert_eq!(card_value(&json!(2.5)).unwrap(), CardValue::Float(2.5));
        assert_eq!(card_value(&json!(true)).unwrap(), CardValue::Bool(true));
        assert!(card_value(&json!(null)).is_err());
    }

    #[test]
    fn publish_never_overwrites() {
        let d = std::env::temp_dir().join(format!("eirin_stack_publish_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&d);
        std::fs::create_dir_all(&d).unwrap();
        let (a, b) = (d.join("a"), d.join("out/b"));
        std::fs::write(&a, b"x").unwrap();
        publish(&a, &b).unwrap();
        assert!(!a.exists() && b.exists());
        std::fs::write(&a, b"y").unwrap();
        assert!(publish(&a, &b).is_err());
        assert_eq!(std::fs::read(&b).unwrap(), b"x");
        let _ = std::fs::remove_dir_all(&d);
    }
}
