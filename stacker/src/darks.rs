//! Light-frame survey (privacy-safe FITS header allowlist) and automatic master-dark selection.

use std::collections::BTreeSet;
use std::fs;
use std::path::{Path, PathBuf};

use regex::Regex;

use crate::config::CameraMeta;
use crate::error::{Result, StageError};
use crate::fits::{read_header, FitsHeader};

pub const MAX_SAMPLE: usize = 500;
pub const WARN_TEMP_DIFF: f64 = 5.0;
pub const FITS_EXTENSIONS: &[&str] = &[".fit", ".fits", ".fts"];

pub fn is_fits_name(name: &str) -> bool {
    let lower = name.to_ascii_lowercase();
    FITS_EXTENSIONS.iter().any(|ext| lower.ends_with(ext))
}

fn fnmatch_ci(pattern: &str, text: &str) -> bool {
    // Simple glob matching `*` and `?` case-insensitively.
    let p: Vec<char> = pattern.to_ascii_lowercase().chars().collect();
    let t: Vec<char> = text.to_ascii_lowercase().chars().collect();
    let (mut pi, mut ti) = (0usize, 0usize);
    let (mut star_p, mut star_t) = (None, 0usize);
    while ti < t.len() {
        if pi < p.len() && (p[pi] == '?' || p[pi] == t[ti]) {
            pi += 1;
            ti += 1;
        } else if pi < p.len() && p[pi] == '*' {
            star_p = Some(pi);
            star_t = ti;
            pi += 1;
        } else if let Some(sp) = star_p {
            pi = sp + 1;
            star_t += 1;
            ti = star_t;
        } else {
            return false;
        }
    }
    while pi < p.len() && p[pi] == '*' {
        pi += 1;
    }
    pi == p.len()
}

/// Match a file name against a sub glob (e.g. `Light_*.fit`), ignoring case and treating any
/// FITS extension in the glob as matching `.fit`, `.fits`, or `.fts`.
pub fn matches_glob(name: &str, glob: &str) -> bool {
    let lower_glob = glob.to_ascii_lowercase();
    if let Some(ext) = FITS_EXTENSIONS.iter().find(|e| lower_glob.ends_with(**e)) {
        if !is_fits_name(name) {
            return false;
        }
        let g_stem = &glob[..glob.len() - ext.len()];
        let n_stem = Path::new(name)
            .file_stem()
            .map(|s| s.to_string_lossy().into_owned())
            .unwrap_or_default();
        return fnmatch_ci(g_stem, &n_stem);
    }
    fnmatch_ci(glob, name)
}

pub fn list_subs(dir: &Path, glob: &str) -> Vec<PathBuf> {
    let scan_dir = |d: &Path| -> Vec<PathBuf> {
        let Ok(rd) = fs::read_dir(d) else {
            return Vec::new();
        };
        rd.flatten()
            .map(|e| e.path())
            .filter(|p| {
                p.is_file()
                    && p.file_name()
                        .and_then(|n| n.to_str())
                        .map(|n| !n.starts_with('.') && matches_glob(n, glob))
                        .unwrap_or(false)
            })
            .collect()
    };

    let mut out = scan_dir(dir);
    // Multi-night / multi-panel convenience: if the top-level folder holds no matching
    // subs, scan immediate night/panel subdirectories (skipping hidden & calibration dirs).
    if out.is_empty() {
        if let Ok(rd) = fs::read_dir(dir) {
            let mut subdirs: Vec<PathBuf> = rd
                .flatten()
                .map(|e| e.path())
                .filter(|p| {
                    p.is_dir()
                        && p.file_name()
                            .and_then(|n| n.to_str())
                            .map(|n| {
                                let low = n.to_ascii_lowercase();
                                !n.starts_with('.')
                                    && !matches!(
                                        low.as_str(),
                                        "masters" | "darks" | "dark" | "bias" | "flats" | "flat" | "darklibrary"
                                    )
                            })
                            .unwrap_or(false)
                })
                .collect();
            subdirs.sort();
            for sd in subdirs {
                out.extend(scan_dir(&sd));
            }
        }
    }
    out.sort();
    out
}

pub fn exposure_of(h: &FitsHeader) -> Option<f64> {
    h.get_f64("EXPTIME").or_else(|| h.get_f64("EXPOSURE"))
}

fn size_of(h: &FitsHeader) -> Option<(usize, usize)> {
    if h.width > 0 && h.height > 0 {
        Some((h.width, h.height))
    } else {
        None
    }
}

#[derive(Debug, Clone, Default)]
pub struct Survey {
    pub count: usize,
    pub sampled: usize,
    pub object: Option<String>,
    pub exposures: Vec<f64>,
    pub gains: Vec<f64>,
    pub filters: Vec<String>,
    pub temp_median: Option<f64>,
    pub temp_min: Option<f64>,
    pub temp_max: Option<f64>,
    pub focal: Option<f64>,
    pub pixel: Option<f64>,
    pub bayer: Option<String>,
    pub offsets: Vec<f64>,
    pub sizes: Vec<(usize, usize)>,
    pub dates: Vec<String>,
}

impl Survey {
    pub fn exposure(&self) -> Option<f64> {
        if self.exposures.len() == 1 { Some(self.exposures[0]) } else { None }
    }
    pub fn gain(&self) -> Option<f64> {
        if self.gains.len() == 1 { Some(self.gains[0]) } else { None }
    }
    pub fn offset(&self) -> Option<f64> {
        if self.offsets.len() == 1 { Some(self.offsets[0]) } else { None }
    }
    pub fn size(&self) -> Option<(usize, usize)> {
        if self.sizes.len() == 1 { Some(self.sizes[0]) } else { None }
    }
    pub fn total_seconds(&self) -> Option<f64> {
        self.exposure().map(|e| e * self.count as f64)
    }
}

fn dedup_f64(mut v: Vec<f64>) -> Vec<f64> {
    v.sort_by(|a, b| a.total_cmp(b));
    v.dedup_by(|a, b| (*a - *b).abs() < 1e-9);
    v
}

pub fn survey(files: &[PathBuf]) -> Result<Survey> {
    let mut s = Survey {
        count: files.len(),
        ..Default::default()
    };
    if files.is_empty() {
        return Ok(s);
    }
    let sample: Vec<&PathBuf> = if files.len() > MAX_SAMPLE {
        let step = (files.len() - 1) as f64 / (MAX_SAMPLE - 1) as f64;
        (0..MAX_SAMPLE)
            .map(|i| &files[(i as f64 * step).round() as usize])
            .collect()
    } else {
        files.iter().collect()
    };

    let mut exps = Vec::new();
    let mut gains = Vec::new();
    let mut offsets = Vec::new();
    let mut temps = Vec::new();
    let mut filters = BTreeSet::new();
    let mut sizes = BTreeSet::new();
    let mut dates = BTreeSet::new();

    for (idx, p) in sample.iter().enumerate() {
        let h = read_header(p)?;
        if idx == 0 {
            s.object = h.get_str("OBJECT").map(|x| x.trim().to_string()).filter(|x| !x.is_empty());
            s.focal = h.get_f64("FOCALLEN");
            s.pixel = h.get_f64("XPIXSZ");
            s.bayer = h.get_str("BAYERPAT").map(|x| x.trim().to_string()).filter(|x| !x.is_empty());
        }
        if let Some(e) = exposure_of(&h) {
            exps.push(e);
        }
        if let Some(g) = h.get_f64("GAIN") {
            gains.push(g);
        }
        if let Some(o) = h.get_f64("OFFSET") {
            offsets.push(o);
        }
        if let Some(t) = h.get_f64("CCD-TEMP") {
            temps.push(t);
        }
        if let Some(f) = h.get_str("FILTER").map(|x| x.trim()).filter(|x| !x.is_empty()) {
            filters.insert(f.to_string());
        }
        if let Some(sz) = size_of(&h) {
            sizes.insert(sz);
        }
        if let Some(d) = h.get_str("DATE-OBS").map(|x| x.trim()).filter(|x| !x.is_empty()) {
            let day = d.split(['T', ' ']).next().unwrap_or(d);
            if !day.is_empty() {
                dates.insert(day.to_string());
            }
        }
    }

    s.sampled = sample.len();
    s.exposures = dedup_f64(exps);
    s.gains = dedup_f64(gains);
    s.offsets = dedup_f64(offsets);
    s.filters = filters.into_iter().collect();
    s.sizes = sizes.into_iter().collect();
    s.dates = dates.into_iter().collect();
    if !temps.is_empty() {
        temps.sort_by(|a, b| a.total_cmp(b));
        s.temp_min = Some(temps[0]);
        s.temp_max = Some(*temps.last().unwrap());
        let mid = temps.len() / 2;
        s.temp_median = Some(if temps.len() % 2 == 1 {
            temps[mid]
        } else {
            0.5 * (temps[mid - 1] + temps[mid])
        });
    }
    Ok(s)
}

#[derive(Debug, Clone)]
pub struct DarkInfo {
    pub path: PathBuf,
    pub exposure: Option<f64>,
    pub temp: Option<f64>,
    pub gain: Option<f64>,
    pub stamp: String,
    pub size: Option<(usize, usize)>,
    pub bayer: Option<String>,
    pub readable: bool,
}

impl DarkInfo {
    fn stamp_key(&self) -> String {
        self.stamp
            .chars()
            .filter(|c| !matches!(c, '-' | ':' | 'T' | ' '))
            .collect()
    }
}

pub fn read_dark(path: &Path, filename_re: &str) -> Result<DarkInfo> {
    let re = Regex::new(&format!("^(?:{filename_re})$")).map_err(|e| {
        StageError::new(format!(
            "[darks] filename regex invalid ({e}): {filename_re:?}"
        ))
    })?;
    let fname = path
        .file_name()
        .map(|s| s.to_string_lossy().into_owned())
        .unwrap_or_default();
    let caps = re.captures(&fname);
    let cap_f64 = |name: &str| -> Option<f64> {
        caps.as_ref()?
            .name(name)?
            .as_str()
            .parse::<f64>()
            .ok()
            .filter(|v| v.is_finite())
    };
    let cap_str = |name: &str| -> Option<String> {
        Some(caps.as_ref()?.name(name)?.as_str().to_string())
    };

    let (hdr_opt, readable) = match read_header(path) {
        Ok(h) => (Some(h), true),
        Err(_) => (None, false),
    };
    let exposure = hdr_opt
        .as_ref()
        .and_then(exposure_of)
        .or_else(|| cap_f64("exposure"));
    let temp = hdr_opt
        .as_ref()
        .and_then(|h| h.get_f64("CCD-TEMP"))
        .or_else(|| cap_f64("temp"));
    let gain = hdr_opt.as_ref().and_then(|h| h.get_f64("GAIN"));
    let mut stamp = cap_str("date").unwrap_or_default();
    if stamp.is_empty() {
        if let Some(date) = hdr_opt.as_ref().and_then(|h| h.get_str("DATE-OBS")) {
            let cleaned: String = date
                .chars()
                .filter(|c| !matches!(c, '-' | ':' | 'T'))
                .take(14)
                .collect();
            stamp = cleaned;
        }
    }
    let size = hdr_opt.as_ref().and_then(size_of);
    let bayer = hdr_opt
        .as_ref()
        .and_then(|h| h.get_str("BAYERPAT"))
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty());

    Ok(DarkInfo {
        path: path.to_path_buf(),
        exposure,
        temp,
        gain,
        stamp,
        size,
        bayer,
        readable,
    })
}

fn walk_files(root: &Path, out: &mut Vec<PathBuf>) {
    let Ok(rd) = fs::read_dir(root) else {
        return;
    };
    for entry in rd.flatten() {
        let p = entry.path();
        let name = entry.file_name();
        let name_s = name.to_string_lossy();
        if name_s.starts_with('.') {
            continue;
        }
        if p.is_dir() {
            walk_files(&p, out);
        } else if p.is_file() {
            out.push(p);
        }
    }
}

pub fn scan_library(library: &Path, meta: &CameraMeta) -> Result<Vec<DarkInfo>> {
    if !library.is_dir() {
        return Err(StageError::new(format!(
            "dark library not found: {} (is the drive connected?)",
            library.display()
        )));
    }
    let mut all = Vec::new();
    walk_files(library, &mut all);
    all.retain(|p| {
        p.file_name()
            .and_then(|n| n.to_str())
            .map(|n| matches_glob(n, &meta.darks_glob))
            .unwrap_or(false)
    });
    all.sort();
    let mut out = Vec::with_capacity(all.len());
    for p in all {
        out.push(read_dark(&p, &meta.darks_filename)?);
    }
    Ok(out)
}

fn misfit(d: &DarkInfo, lights: &Survey) -> Option<String> {
    if let (Some(ls), Some(ds)) = (lights.size(), d.size) {
        if ls != ds {
            return Some(format!(
                "{}x{} pixels, the lights {}x{} (another camera, binning or region of interest)",
                ds.0, ds.1, ls.0, ls.1
            ));
        }
    }
    if let (Some(lb), Some(db)) = (&lights.bayer, &d.bayer) {
        if !lb.eq_ignore_ascii_case(db) {
            return Some(format!("Bayer pattern {db}, the lights {lb}"));
        }
    }
    None
}

pub fn select_dark<F: FnMut(&str)>(
    library: &Path,
    meta: &CameraMeta,
    exposure: Option<f64>,
    gain: Option<f64>,
    temp: Option<f64>,
    lights: Option<&Survey>,
    mut log: F,
) -> Result<PathBuf> {
    let Some(exposure) = exposure else {
        return Err(StageError::new(
            "cannot pick a dark automatically: the subs do not have one common exposure time (EXPTIME or EXPOSURE)",
        ));
    };
    let mut darks = scan_library(library, meta)?;
    if darks.is_empty() {
        return Err(StageError::new(format!(
            "no master darks matching {} in {}",
            meta.darks_glob,
            library.display()
        )));
    }
    let bad: Vec<&DarkInfo> = darks.iter().filter(|d| !d.readable).collect();
    if !bad.is_empty() {
        log(&format!(
            "dark: skipped {} unreadable FITS file(s) in {} (e.g. {})",
            bad.len(),
            library.display(),
            bad[0].path.file_name().unwrap_or_default().to_string_lossy()
        ));
        darks.retain(|d| d.readable);
        if darks.is_empty() {
            return Err(StageError::new(format!(
                "no readable master darks matching {} in {}",
                meta.darks_glob,
                library.display()
            )));
        }
    }

    let mut same: Vec<DarkInfo> = darks
        .iter()
        .filter(|d| d.exposure.map(|e| (e - exposure).abs() < 0.01).unwrap_or(false))
        .cloned()
        .collect();
    if same.is_empty() {
        let mut have: Vec<f64> = darks.iter().filter_map(|d| d.exposure).collect();
        have = dedup_f64(have);
        let list = if have.is_empty() {
            "none".to_string()
        } else {
            have.iter().map(|e| format!("{e} s")).collect::<Vec<_>>().join(", ")
        };
        return Err(StageError::new(format!(
            "no master dark with the subs' exposure ({exposure} s) in {}; exposures available: {list}",
            library.display()
        )));
    }

    if let Some(ls) = lights {
        let misfits: Vec<(DarkInfo, String)> = same
            .iter()
            .filter_map(|d| misfit(d, ls).map(|w| (d.clone(), w)))
            .collect();
        if !misfits.is_empty() {
            same.retain(|d| misfit(d, ls).is_none());
            let (ref d, ref why) = misfits[0];
            let msg = format!(
                "{} {exposure} s master dark(s) in {} do not fit the lights (e.g. {}: {why})",
                misfits.len(),
                library.display(),
                d.path.file_name().unwrap_or_default().to_string_lossy()
            );
            if same.is_empty() {
                return Err(StageError::new(format!("no usable master dark: {msg}")));
            }
            log(&format!("dark: skipped {msg}"));
        }
    }

    if let Some(g) = gain {
        if same.iter().any(|d| d.gain.is_some()) {
            let ok: Vec<DarkInfo> = same
                .iter()
                .filter(|d| d.gain.map(|dg| (dg - g).abs() < 0.01).unwrap_or(true))
                .cloned()
                .collect();
            if ok.is_empty() {
                let have = dedup_f64(same.iter().filter_map(|d| d.gain).collect());
                let list = have.iter().map(|x| format!("{x}")).collect::<Vec<_>>().join(", ");
                return Err(StageError::new(format!(
                    "no {exposure} s master dark at the subs' gain ({g}) in {}; gains available: {list}",
                    library.display()
                )));
            }
            same = ok;
        }
    } else if same.iter().any(|d| d.gain.is_some()) {
        log("dark: gain not matched: the subs do not record a single GAIN");
    }

    let pick_newest = |list: &[DarkInfo]| -> DarkInfo {
        list.iter()
            .max_by(|a, b| a.stamp_key().cmp(&b.stamp_key()))
            .unwrap()
            .clone()
    };

    let Some(temp) = temp else {
        let best = pick_newest(&same);
        log(&format!(
            "dark: {} (newest of {}; the subs have no CCD-TEMP to match)",
            best.path.display(),
            same.len()
        ));
        return Ok(best.path);
    };
    let with_temp: Vec<DarkInfo> = same.iter().filter(|d| d.temp.is_some()).cloned().collect();
    if with_temp.is_empty() {
        let best = pick_newest(&same);
        log(&format!(
            "dark: {} (newest of {}; none of the darks records a temperature)",
            best.path.display(),
            same.len()
        ));
        return Ok(best.path);
    }
    let closest = with_temp
        .iter()
        .map(|d| (d.temp.unwrap() - temp).abs())
        .fold(f64::INFINITY, f64::min);
    let tied: Vec<DarkInfo> = with_temp
        .into_iter()
        .filter(|d| (d.temp.unwrap() - temp).abs() <= closest + 1e-9)
        .collect();
    let best = pick_newest(&tied);
    let diff = best.temp.unwrap() - temp;
    log(&format!("dark: {}", best.path.display()));
    let gain_str = best
        .gain
        .map(|g| format!(", gain {g}"))
        .unwrap_or_default();
    log(&format!(
        "dark: {} s, {:.1} C{gain_str}; subs median {temp:.1} C, difference {diff:+.1} C; {} candidate(s)",
        best.exposure.unwrap_or(exposure),
        best.temp.unwrap(),
        same.len()
    ));
    if diff.abs() > WARN_TEMP_DIFF {
        log(&format!(
            "WARNING: the nearest master dark is {:.1} C from the subs' median temperature (more than {WARN_TEMP_DIFF} C); dark current and hot pixels may not match",
            diff.abs()
        ));
    }
    Ok(best.path)
}

/// Return all matching master darks in `library` (same exposure, dimensions, Bayer, gain)
/// that carry a `CCD-TEMP` / filename temperature, keeping the newest per distinct temperature
/// and sorted by temperature ascending. Used for per-sub temperature dark matching across
/// multi-night sessions.
pub fn select_dark_candidates(
    library: &Path,
    meta: &CameraMeta,
    exposure: Option<f64>,
    gain: Option<f64>,
    lights: Option<&Survey>,
) -> Result<Vec<DarkInfo>> {
    let Some(exposure) = exposure else {
        return Ok(Vec::new());
    };
    let mut darks = scan_library(library, meta)?;
    darks.retain(|d| {
        d.readable
            && d.temp.is_some()
            && d.exposure.map(|e| (e - exposure).abs() < 0.01).unwrap_or(false)
    });
    if let Some(ls) = lights {
        darks.retain(|d| misfit(d, ls).is_none());
    }
    if let Some(g) = gain {
        if darks.iter().any(|d| d.gain.is_some()) {
            darks.retain(|d| d.gain.map(|dg| (dg - g).abs() < 0.01).unwrap_or(true));
        }
    }
    darks.sort_by(|a, b| {
        a.temp
            .unwrap_or(0.0)
            .total_cmp(&b.temp.unwrap_or(0.0))
            .then_with(|| b.stamp_key().cmp(&a.stamp_key()))
    });
    let mut dedup: Vec<DarkInfo> = Vec::new();
    for d in darks {
        if let Some(last) = dedup.last() {
            if (last.temp.unwrap_or(0.0) - d.temp.unwrap_or(0.0)).abs() < 0.05 {
                continue;
            }
        }
        dedup.push(d);
    }
    Ok(dedup)
}

pub fn format_duration(seconds: f64) -> String {
    let m = (seconds / 60.0).round() as i64;
    if m >= 60 {
        format!("{} h {:02} min", m / 60, m % 60)
    } else {
        format!("{m} min")
    }
}
