//! `eirin-stack measure --spec measure.json`: what the frame filters look at, without stacking.
//!
//! Eirin shows these numbers in its stacking form, so the user sees how the subs are spread
//! before choosing how many to keep. They are the ones pass 1 of an uncalibrated stack makes
//! (same code), so a cut read off them is the cut the stack makes. The spec is
//! `{"version":1,"subs":[...]}`; one event per sub comes back, in no particular order:
//!
//! ```text
//! {"event":"start","version":"0.1.0","subs":2}
//! {"event":"frame","file":"a.fit","fwhm":4.1,"roundness":0.86,"background":0.03,"stars":310,"reg_stars":200}
//! {"event":"frame","file":"b.fit","error":"..."}
//! {"event":"done","ok":true,"seconds":0.4}
//! ```
//!
//! `reg_stars` is the star count that weighs the FWHM (wFWHM): it depends on the best frame of
//! the set, so the caller works that out for the set it is looking at (`register::compute_wfwhm`).
//! A sub that can't be read is reported and doesn't stop the others.

use std::path::{Path, PathBuf};
use std::time::Instant;

use rayon::prelude::*;
use serde::Deserialize;
use serde_json::json;

use crate::calib::{BayerPattern, CalibrationContext};
use crate::error::{Result, StageError};
use crate::fits::read_fits_raw;
use crate::job::{Emitter, SPEC_VERSION};
use crate::stack::pass1_blocks;
use crate::stars::{analyze_lum_with_count, FrameMetrics, QUALITY_STAR_LIMIT, REGISTRATION_STAR_LIMIT};

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct MeasureSpec {
    pub version: u32,
    pub subs: Vec<PathBuf>,
}

/// Buffers a worker thread reuses from sub to sub.
#[derive(Default)]
struct Scratch {
    raw: Vec<u8>,
    block: Vec<f32>,
    lum: Vec<f32>,
}

fn measure_sub(path: &Path, s: &mut Scratch) -> Result<FrameMetrics> {
    let hdr = read_fits_raw(path, &mut s.raw)?;
    if hdr.channels != 1 {
        return Err(StageError::new(format!("{}: not a raw one-shot-colour sub ({} channels)", path.display(), hdr.channels)));
    }
    let bayer = hdr
        .get_str("BAYERPAT")
        .and_then(BayerPattern::parse)
        .ok_or_else(|| StageError::new(format!("{}: missing or unsupported BAYERPAT header", path.display())))?;
    let (w, h) = (hdr.width, hdr.height);
    let calib = CalibrationContext::new(w, h, bayer, None, None, None, 3.0)?;
    let (med, mad, _) = pass1_blocks(&s.raw, &hdr, path, &calib, bayer, &mut s.block, &mut s.lum, None)?;
    Ok(analyze_lum_with_count(&s.lum, w / 2, h / 2, med, mad, REGISTRATION_STAR_LIMIT, QUALITY_STAR_LIMIT))
}

/// Measures every sub, reporting each one as it is done.
pub fn measure(subs: &[PathBuf], em: &Emitter) {
    subs.par_iter().for_each_init(Scratch::default, |s, path| {
        em.emit(match measure_sub(path, s) {
            Ok(m) => json!({
                "event": "frame",
                "file": path,
                "fwhm": m.fwhm,
                "roundness": m.roundness,
                "background": m.bkg,
                "stars": m.quality_star_count,
                "reg_stars": m.nbstars,
            }),
            Err(e) => json!({"event": "frame", "file": path, "error": e.to_string()}),
        });
    });
}

/// Read a spec file and measure its subs; returns the exit status (2 = unusable spec).
pub fn run_measure_file(path: &Path) -> i32 {
    let em = Emitter::stdout();
    let spec = std::fs::read(path)
        .map_err(|e| StageError::new(format!("reading {}: {e}", path.display())))
        .and_then(|b| serde_json::from_slice::<MeasureSpec>(&b).map_err(|e| StageError::new(format!("measure spec: {e}"))))
        .and_then(|s| {
            if s.version == SPEC_VERSION {
                Ok(s)
            } else {
                Err(StageError::new(format!("measure spec version {} (this build reads {SPEC_VERSION})", s.version)))
            }
        });
    let spec = match spec {
        Ok(s) => s,
        Err(e) => {
            em.emit(json!({"event": "error", "step": "spec", "msg": e.to_string()}));
            em.emit(json!({"event": "done", "ok": false, "seconds": 0.0}));
            return 2;
        }
    };
    let t0 = Instant::now();
    em.emit(json!({"event": "start", "version": env!("CARGO_PKG_VERSION"), "subs": spec.subs.len()}));
    measure(&spec.subs, &em);
    em.emit(json!({"event": "done", "ok": true, "seconds": (t0.elapsed().as_secs_f64() * 10.0).round() / 10.0}));
    0
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fits::{write_mono_f32_fits, FitsHeader};
    use std::io::Write;
    use std::sync::{Arc, Mutex};

    #[derive(Clone, Default)]
    struct Buf(Arc<Mutex<Vec<u8>>>);
    impl Write for Buf {
        fn write(&mut self, b: &[u8]) -> std::io::Result<usize> {
            self.0.lock().unwrap().extend_from_slice(b);
            Ok(b.len())
        }
        fn flush(&mut self) -> std::io::Result<()> {
            Ok(())
        }
    }

    /// Round stars on a grid, `stretch` times longer in x.
    fn write_sub(path: &Path, background: f32, stretch: f32) {
        let (w, h) = (256usize, 256usize);
        let mut px = vec![0.0f32; w * h];
        for y in 0..h {
            for x in 0..w {
                let mut v = background + 0.0002 * ((x * 7 + y * 13) % 11) as f32;
                let (dx, dy) = ((x % 64) as f32 - 32.0, (y % 64) as f32 - 32.0);
                v += 0.4 * (-(dx * dx / (stretch * stretch) + dy * dy) / 8.0).exp();
                px[y * w + x] = v;
            }
        }
        let mut hdr = FitsHeader::default();
        hdr.set_str("BAYERPAT", "GRBG");
        write_mono_f32_fits(path, w, h, &px, Some(&hdr), None, &[]).unwrap();
    }

    #[test]
    fn measures_each_sub_and_reports_unreadable_ones() {
        let dir = std::env::temp_dir().join(format!("eirin_stack_measure_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let (round, long, bad) = (dir.join("round.fit"), dir.join("long.fit"), dir.join("bad.fit"));
        write_sub(&round, 0.05, 1.0);
        write_sub(&long, 0.10, 1.6);
        std::fs::write(&bad, b"not a FITS file").unwrap();

        let buf = Buf::default();
        measure(&[round.clone(), long.clone(), bad.clone()], &Emitter::new(Box::new(buf.clone())));
        let out = String::from_utf8(buf.0.lock().unwrap().clone()).unwrap();
        let events: Vec<serde_json::Value> = out.lines().map(|l| serde_json::from_str(l).unwrap()).collect();
        let of = |p: &Path| events.iter().find(|e| e["file"] == json!(p)).unwrap();
        assert_eq!(events.len(), 3);
        let (r, l) = (of(&round), of(&long));
        assert_eq!(r["stars"], 16);
        assert!(r["roundness"].as_f64().unwrap() > 0.95 && l["roundness"].as_f64().unwrap() < 0.8, "{r} {l}");
        assert!(l["background"].as_f64().unwrap() > r["background"].as_f64().unwrap());
        assert!(l["fwhm"].as_f64().unwrap() > r["fwhm"].as_f64().unwrap());
        assert!(of(&bad)["error"].is_string());
        let _ = std::fs::remove_dir_all(&dir);
    }
}
