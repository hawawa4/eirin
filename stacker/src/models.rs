//! Direct HTTPS model & SPCC database fetching with exact byte-size and SHA-256 verification.
//! Eliminates GraXpert CLI and Siril installation requirements while never bundling third-party
//! CC BY-NC-SA 4.0 model weights in the repository.

use std::fs::{self, File};
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use flate2::read::GzDecoder;
use sha2::{Digest, Sha256};
use tar::Archive;

use crate::error::{Result, StageError};
use crate::paths::{bge_model_path, spcc_db_dir, temp_beside};

pub const BGE_VERSION: &str = "1.0.1";
pub const BGE_BYTES: u64 = 217_663_463;
pub const BGE_SHA256: &str = "4ed3ef68c9f44e821ea4e47572770bb9d4d5df447feae3e758d4c0480fca1f03";

const HF_BASE: &str = "https://huggingface.co/jromanghf/graxpert-models/resolve/main";
/// Siril's SPCC database, pinned to one commit. The archive bytes are not guaranteed stable,
/// so what is checked is a digest of its JSON entries (see [`spcc_entries_digest`]).
pub const SPCC_DB_COMMIT: &str = "304efb29396e0aaf7a38adb10ef01fc8b236e70d";
pub const SPCC_DB_TARBALL_URL: &str = "https://gitlab.com/free-astro/siril-spcc-database/-/archive/304efb29396e0aaf7a38adb10ef01fc8b236e70d/siril-spcc-database-304efb29396e0aaf7a38adb10ef01fc8b236e70d.tar.gz";
pub const SPCC_DB_DIGEST: &str = "4e35c575c001160bec5a28ce9358ba94fee354c7841186e7b6160a8a1221084e";

/// SHA-256 over `lowercase(relative path) NUL sha256(content) LF` of every `.json` entry, sorted
/// by lowercase path. Paths that differ only by case are left out: upstream has one such pair,
/// and on a case-insensitive disk one file of it overwrites the other.
pub fn spcc_entries_digest(entries: &[(String, String)]) -> String {
    let mut count: std::collections::HashMap<String, usize> = std::collections::HashMap::new();
    for (rel, _) in entries {
        *count.entry(rel.to_lowercase()).or_default() += 1;
    }
    let mut keep: Vec<(String, &str)> = entries
        .iter()
        .filter(|(rel, _)| count[&rel.to_lowercase()] == 1)
        .map(|(rel, h)| (rel.to_lowercase(), h.as_str()))
        .collect();
    keep.sort();
    let mut h = Sha256::new();
    for (rel, d) in keep {
        h.update(format!("{rel}\0{d}\n").as_bytes());
    }
    hex::encode(h.finalize())
}

#[derive(Debug, Clone, Copy)]
pub struct ModelSpec {
    pub name: &'static str,
    pub version: &'static str,
    pub bytes: u64,
    pub sha256: &'static str,
    pub hf_file: &'static str,
    pub license_file: &'static str,
    pub env_var: &'static str,
}

pub const SPEC_BGE: ModelSpec = ModelSpec {
    name: "background-extraction",
    version: BGE_VERSION,
    bytes: BGE_BYTES,
    sha256: BGE_SHA256,
    hf_file: "graxpert-background-1.0.1.onnx",
    license_file: "licenses/BGE-Model-LICENSE.html",
    env_var: "EIRIN_STACK_BGE_MODEL",
};

pub fn sha256_file(path: &Path) -> Result<String> {
    let mut f = File::open(path)?;
    let mut h = Sha256::new();
    let mut buf = vec![0u8; 1 << 20];
    loop {
        let n = f.read(&mut buf)?;
        if n == 0 {
            break;
        }
        h.update(&buf[..n]);
    }
    Ok(hex::encode(h.finalize()))
}

pub fn model_problem(path: &Path, spec: &ModelSpec, check_hash: bool) -> Option<String> {
    if !path.is_file() {
        return Some(format!("not found: {}", path.display()));
    }
    let size = match fs::metadata(path) {
        Ok(m) => m.len(),
        Err(e) => return Some(format!("cannot stat {}: {e}", path.display())),
    };
    if size != spec.bytes {
        return Some(format!(
            "{} is {size} bytes, not the {} of {} model {}",
            path.display(),
            spec.bytes,
            spec.name,
            spec.version
        ));
    }
    if check_hash {
        match sha256_file(path) {
            Ok(d) if d == spec.sha256 => {}
            Ok(d) => {
                return Some(format!(
                    "{} has the right size but SHA-256 {d} != expected {}",
                    path.display(),
                    spec.sha256
                ));
            }
            Err(e) => return Some(format!("cannot hash {}: {e}", path.display())),
        }
    }
    None
}

pub fn verify_model(path: &Path, spec: &ModelSpec) -> Result<PathBuf> {
    if let Some(prob) = model_problem(path, spec, true) {
        return Err(StageError::new(format!(
            "{} model: {prob}. Delete the file and run `eirin-stack fetch`, or set {}",
            spec.name, spec.env_var
        )));
    }
    Ok(path.to_path_buf())
}

fn http_agent() -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout_connect(Duration::from_secs(30))
        .timeout_read(Duration::from_secs(120))
        .user_agent(concat!("eirin-stack/", env!("CARGO_PKG_VERSION")))
        .build()
}

fn download_verified<F: FnMut(&str)>(
    url: &str,
    dst: &Path,
    expected_bytes: u64,
    expected_sha256: &str,
    mut log: F,
) -> Result<()> {
    if let Some(parent) = dst.parent() {
        fs::create_dir_all(parent)?;
    }
    let tmp = temp_beside(dst);
    let agent = http_agent();
    log(&format!(
        "downloading {url} ({:.1} MB)...",
        expected_bytes as f64 / 1e6
    ));
    let resp = agent
        .get(url)
        .call()
        .map_err(|e| StageError::new(format!("download failed for {url}: {e}")))?;
    let mut reader = resp.into_reader();
    let res = (|| -> Result<String> {
        let mut out = File::create(&tmp)?;
        let mut hasher = Sha256::new();
        let mut buf = vec![0u8; 1 << 20];
        let mut total = 0u64;
        let mut last_pct = 0u64;
        let t0 = Instant::now();
        loop {
            let n = reader.read(&mut buf)?;
            if n == 0 {
                break;
            }
            total += n as u64;
            if total > expected_bytes {
                return Err(StageError::new(format!(
                    "download exceeded expected {expected_bytes} bytes; aborted"
                )));
            }
            out.write_all(&buf[..n])?;
            hasher.update(&buf[..n]);
            let pct = (total * 100) / expected_bytes.max(1);
            if pct >= last_pct + 10 {
                last_pct = pct;
                log(&format!(
                    "  {:.1}/{:.1} MB ({pct}%)  {:.0}s",
                    total as f64 / 1e6,
                    expected_bytes as f64 / 1e6,
                    t0.elapsed().as_secs_f64()
                ));
            }
        }
        out.flush()?;
        if total != expected_bytes {
            return Err(StageError::new(format!(
                "download incomplete: got {total} of {expected_bytes} bytes"
            )));
        }
        Ok(hex::encode(hasher.finalize()))
    })();

    let digest = match res {
        Ok(d) => d,
        Err(e) => {
            let _ = fs::remove_file(&tmp);
            return Err(e);
        }
    };
    if digest != expected_sha256 {
        let _ = fs::remove_file(&tmp);
        return Err(StageError::new(format!(
            "SHA-256 mismatch for {}: got {digest}, expected {expected_sha256}",
            dst.display()
        )));
    }
    fs::rename(&tmp, dst)?;
    Ok(())
}

pub fn ensure_model<F: FnMut(&str)>(path: &Path, spec: &ModelSpec, mut log: F) -> Result<PathBuf> {
    if path.is_file() {
        verify_model(path, spec)?;
        log(&format!(
            "{} model {} already present: {}",
            spec.name,
            spec.version,
            path.display()
        ));
        return Ok(path.to_path_buf());
    }
    let url = format!("{HF_BASE}/{}", spec.hf_file);
    download_verified(&url, path, spec.bytes, spec.sha256, &mut log)?;
    // Also fetch the CC BY-NC-SA 4.0 license file alongside model.onnx (best-effort)
    if let Some(parent) = path.parent() {
        let lic_url = format!("{HF_BASE}/{}", spec.license_file);
        if let Ok(resp) = http_agent().get(&lic_url).call() {
            let mut bytes = Vec::new();
            if resp.into_reader().take(1_000_000).read_to_end(&mut bytes).is_ok() {
                let _ = crate::paths::write_bytes_atomic(&parent.join("LICENSE.html"), &bytes);
            }
        }
    }
    log(&format!(
        "verified {} model {} (SHA-256 ok): {}",
        spec.name,
        spec.version,
        path.display()
    ));
    Ok(path.to_path_buf())
}

pub fn fetch_bge_model<F: FnMut(&str)>(log: F) -> Result<PathBuf> {
    ensure_model(&bge_model_path(), &SPEC_BGE, log)
}

/// Ensure Siril's open SPCC JSON database (`osc_sensors.json`, `osc_filters.json`, `wb_refs.json`)
/// is available locally, downloading the tarball from GitLab if needed.
pub fn ensure_spcc_db<F: FnMut(&str)>(mut log: F) -> Result<PathBuf> {
    let dir = spcc_db_dir();
    if dir.join("osc_sensors").is_dir() && dir.join("wb_refs").is_dir() {
        return Ok(dir);
    }
    log(&format!(
        "downloading SPCC sensor/filter database from {SPCC_DB_TARBALL_URL}..."
    ));
    let resp = http_agent()
        .get(SPCC_DB_TARBALL_URL)
        .call()
        .map_err(|e| StageError::new(format!("cannot download SPCC database: {e}")))?;
    let mut gz_bytes = Vec::new();
    resp.into_reader()
        .take(50_000_000)
        .read_to_end(&mut gz_bytes)?;

    let parent = dir.parent().unwrap_or_else(|| Path::new("."));
    fs::create_dir_all(parent)?;
    let tmp_dir = parent.join(format!(".spcc-db-tmp-{}", std::process::id()));
    let _ = fs::remove_dir_all(&tmp_dir);
    fs::create_dir_all(&tmp_dir)?;

    let mut json_entries: Vec<(String, String)> = Vec::new();
    let unpack_res = (|| -> Result<()> {
        let dec = GzDecoder::new(&gz_bytes[..]);
        let mut archive = Archive::new(dec);
        for entry in archive.entries()? {
            let mut entry = entry?;
            let path = entry.path()?.into_owned();
            // Strip leading `siril-spcc-database-main/` component
            let rel: PathBuf = path.components().skip(1).collect();
            if rel.as_os_str().is_empty() {
                continue;
            }
            // Only extract safe relative paths (no `..`)
            if rel
                .components()
                .any(|c| matches!(c, std::path::Component::ParentDir | std::path::Component::RootDir))
            {
                continue;
            }
            let out_path = tmp_dir.join(&rel);
            if entry.header().entry_type().is_dir() {
                fs::create_dir_all(&out_path)?;
            } else if entry.header().entry_type().is_file() {
                if let Some(p) = out_path.parent() {
                    fs::create_dir_all(p)?;
                }
                let mut buf = Vec::new();
                entry.read_to_end(&mut buf)?;
                if rel.extension().and_then(|e| e.to_str()) == Some("json") {
                    let rel_s = rel.components().map(|c| c.as_os_str().to_string_lossy()).collect::<Vec<_>>().join("/");
                    json_entries.push((rel_s, hex::encode(Sha256::digest(&buf))));
                }
                fs::write(&out_path, &buf)?;
            }
        }
        Ok(())
    })();

    if let Err(e) = unpack_res {
        let _ = fs::remove_dir_all(&tmp_dir);
        return Err(e);
    }
    let digest = spcc_entries_digest(&json_entries);
    if digest != SPCC_DB_DIGEST {
        let _ = fs::remove_dir_all(&tmp_dir);
        return Err(StageError::new(format!(
            "the SPCC database download does not match the pinned revision {} (digest {digest}); nothing was installed",
            &SPCC_DB_COMMIT[..8]
        )));
    }
    fs::write(tmp_dir.join(".darkroom-pin"), format!("{SPCC_DB_COMMIT}\n"))?;
    if !tmp_dir.join("osc_sensors").is_dir() || !tmp_dir.join("wb_refs").is_dir() {
        let _ = fs::remove_dir_all(&tmp_dir);
        return Err(StageError::new(
            "downloaded SPCC database archive did not contain osc_sensors/ and wb_refs/",
        ));
    }
    if dir.exists() {
        let _ = fs::remove_dir_all(&dir);
    }
    fs::rename(&tmp_dir, &dir)?;
    log(&format!("SPCC database installed in {}", dir.display()));
    Ok(dir)
}
